package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// PendingConfigStore provides access to host pending configuration.
type PendingConfigStore struct {
	db database.DBProvider
}

// NewPendingConfigStore creates a new pending config store.
func NewPendingConfigStore(db database.DBProvider) *PendingConfigStore {
	return &PendingConfigStore{db: db}
}

// PendingConfigFields holds optional fields to merge into pending config.
type PendingConfigFields struct {
	DockerEnabled                *bool
	ComplianceEnabled            *bool
	ComplianceOnDemandOnly       *bool
	ComplianceOpenscapEnabled    *bool
	ComplianceDockerBenchEnabled *bool
}

// GetPendingConfig returns the pending config for a host, or nil if none exists.
func (s *PendingConfigStore) GetPendingConfig(ctx context.Context, hostID string) (*db.HostPendingConfig, error) {
	d := s.db.DB(ctx)
	pc, err := d.Queries.GetPendingConfig(ctx, hostID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &pc, nil
}

// SetPendingConfig merges the given fields into the pending config for the host.
// Only non-nil fields are updated.
func (s *PendingConfigStore) SetPendingConfig(ctx context.Context, hostID string, fields PendingConfigFields) error {
	d := s.db.DB(ctx)
	return d.Queries.UpsertPendingConfig(ctx, db.UpsertPendingConfigParams{
		HostID:                       hostID,
		DockerEnabled:                fields.DockerEnabled,
		ComplianceEnabled:            fields.ComplianceEnabled,
		ComplianceOnDemandOnly:       fields.ComplianceOnDemandOnly,
		ComplianceOpenscapEnabled:    fields.ComplianceOpenscapEnabled,
		ComplianceDockerBenchEnabled: fields.ComplianceDockerBenchEnabled,
	})
}

// ClearPendingConfig removes the pending config for a host.
func (s *PendingConfigStore) ClearPendingConfig(ctx context.Context, hostID string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeletePendingConfig(ctx, hostID)
}

// AppliedIntegrations is a host's integration settings with its pending config merged in.
type AppliedIntegrations struct {
	DockerEnabled, ComplianceEnabled, ComplianceOnDemandOnly, OpenscapEnabled, DockerBenchEnabled bool
}

// Delivery is a pending config Deliver applied: the settings sent, the host's settings before, and when
// its apply was requested (nil when it was applied at once).
type Delivery struct {
	Applied, Before AppliedIntegrations
	RequestedAt     *time.Time
}

// deliveryLocked runs once Deliver holds its row locks; tests use it to interleave another writer.
var deliveryLocked = func() {}

// locksOff reports which integrations the host's policy.yaml forbids.
func locksOff(perms []byte) (docker, compliance bool) {
	var m map[string]any
	if len(perms) == 0 || json.Unmarshal(perms, &m) != nil {
		return false, false
	}
	off := func(key string) bool {
		v, ok := m[key].(bool)
		return ok && !v
	}
	return off("allow_docker_socket"), off("allow_compliance")
}

// Deliver locks the host row then the pending row (a policy write's order), writes the pending config,
// minus anything policy.yaml forbids, to the host and commits; send runs after, and a failed send queues it
// again. With onlyRequested only a requested apply is delivered; nil means there was nothing to deliver.
func (s *PendingConfigStore) Deliver(ctx context.Context, hostID string, onlyRequested bool, send func(Delivery) error) (*Delivery, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	perms, err := q.LockHostForDelivery(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lock, err := q.LockPendingConfig(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if onlyRequested && !lock.ApplyRequestedAt.Valid {
		return nil, nil
	}
	deliveryLocked()
	rows, err := q.ListHostIntegrationStates(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	st := rows[0]
	out := Delivery{Before: AppliedIntegrations{DockerEnabled: st.DockerEnabled, ComplianceEnabled: st.ComplianceEnabled, ComplianceOnDemandOnly: st.ComplianceOnDemandOnly,
		OpenscapEnabled: st.ComplianceOpenscapEnabled, DockerBenchEnabled: st.ComplianceDockerBenchEnabled}}
	if lock.ApplyRequestedAt.Valid {
		t := lock.ApplyRequestedAt.Time
		out.RequestedAt = &t
	}
	a := out.Before
	pick := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	pick(&a.DockerEnabled, st.PendingDockerEnabled)
	pick(&a.ComplianceEnabled, st.PendingComplianceEnabled)
	pick(&a.ComplianceOnDemandOnly, st.PendingComplianceOnDemandOnly)
	pick(&a.OpenscapEnabled, st.PendingComplianceOpenscapEnabled)
	pick(&a.DockerBenchEnabled, st.PendingComplianceDockerBenchEnabled)
	dockerOff, complianceOff := locksOff(perms)
	if dockerOff {
		a.DockerEnabled = false
	}
	if complianceOff {
		a.ComplianceEnabled, a.OpenscapEnabled, a.DockerBenchEnabled = false, false, false
	}
	out.Applied = a
	if err := q.ApplyHostIntegrations(ctx, db.ApplyHostIntegrationsParams{ID: hostID, DockerEnabled: a.DockerEnabled, ComplianceEnabled: a.ComplianceEnabled,
		ComplianceOnDemandOnly: a.ComplianceOnDemandOnly, ComplianceOpenscapEnabled: a.OpenscapEnabled, ComplianceDockerBenchEnabled: a.DockerBenchEnabled}); err != nil {
		return nil, err
	}
	if err := q.DeletePendingConfig(ctx, hostID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if err := send(out); err != nil {
		requested := pgtype.Timestamptz{}
		if out.RequestedAt != nil {
			requested = pgtype.Timestamptz{Time: *out.RequestedAt, Valid: true}
		}
		if rerr := d.Queries.RequeuePendingConfig(context.WithoutCancel(ctx), db.RequeuePendingConfigParams{HostID: hostID,
			DockerEnabled: &a.DockerEnabled, ComplianceEnabled: &a.ComplianceEnabled, ComplianceOnDemandOnly: &a.ComplianceOnDemandOnly,
			ComplianceOpenscapEnabled: &a.OpenscapEnabled, ComplianceDockerBenchEnabled: &a.DockerBenchEnabled, ApplyRequestedAt: requested}); rerr != nil {
			return nil, errors.Join(err, rerr)
		}
		return nil, err
	}
	return &out, nil
}

// RequestApply marks the host's pending config to be delivered when its agent next connects; false means
// the host has no pending config.
func (s *PendingConfigStore) RequestApply(ctx context.Context, hostID string) (bool, error) {
	n, err := s.db.DB(ctx).Queries.RequestPendingApply(ctx, hostID)
	return n > 0, err
}

// HostIDsWithPending lists every host with pending config.
func (s *PendingConfigStore) HostIDsWithPending(ctx context.Context) ([]string, error) {
	return s.db.DB(ctx).Queries.ListPendingConfigHostIDs(ctx)
}
