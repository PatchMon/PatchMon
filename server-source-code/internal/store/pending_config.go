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
	DockerEnabled          bool `json:"docker_enabled"`
	ComplianceEnabled      bool `json:"compliance_enabled"`
	ComplianceOnDemandOnly bool `json:"compliance_on_demand_only"`
	OpenscapEnabled        bool `json:"compliance_openscap_enabled"`
	DockerBenchEnabled     bool `json:"compliance_docker_bench_enabled"`
}

// Delivery is a pending config Deliver applied: the settings sent, the host's settings before, and when
// its apply was requested (nil when it was applied at once).
type Delivery struct {
	Applied, Before AppliedIntegrations
	RequestedAt     *time.Time
	// Repair marks a resend of the host's settings after an earlier delivery was lost.
	Repair bool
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

// Deliver locks the host row then the pending row (a policy write's order) and works out what to send: with
// onlyRequested the snapshot an earlier Apply took, otherwise what is pending now, and in either case the
// host's own settings when an earlier delivery was lost. It drops anything policy.yaml forbids, writes the result to the host and
// commits; send runs after, and a failed send queues it again. nil means there was nothing to deliver.
func (s *PendingConfigStore) Deliver(ctx context.Context, hostID string, onlyRequested bool, send func(Delivery) error) (*Delivery, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	host, err := q.LockHostForDelivery(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	lock, err := q.LockPendingConfig(ctx, hostID)
	hasPending := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	deliveryLocked()
	rows, err := q.ListHostIntegrationStates(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	st := rows[0]
	out := Delivery{Before: AppliedIntegrations{DockerEnabled: st.DockerEnabled, ComplianceEnabled: st.ComplianceEnabled, ComplianceOnDemandOnly: st.ComplianceOnDemandOnly,
		OpenscapEnabled: st.ComplianceOpenscapEnabled, DockerBenchEnabled: st.ComplianceDockerBenchEnabled}}
	a := out.Before
	snapshot := false
	requested := hasPending && lock.ApplyRequestedAt.Valid
	if requested && len(lock.ApplySnapshot) > 0 && json.Unmarshal(lock.ApplySnapshot, &a) != nil {
		a = out.Before
		lock.ApplySnapshot = nil
	}
	mergePending := hasPending && (!onlyRequested || (requested && len(lock.ApplySnapshot) == 0))
	switch {
	case onlyRequested && requested && len(lock.ApplySnapshot) > 0:
		snapshot = true
		t := lock.ApplyRequestedAt.Time
		out.RequestedAt = &t
	case mergePending:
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
	case host.IntegrationsReapplyAt.Valid:
		out.Repair = true
	default:
		return nil, nil
	}
	dockerOff, complianceOff := locksOff(host.AgentPermissions)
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
	switch {
	case snapshot:
		if err := q.SettleDeliveredSnapshot(ctx, db.SettleDeliveredSnapshotParams{HostID: hostID, DockerEnabled: a.DockerEnabled, ComplianceEnabled: a.ComplianceEnabled,
			ComplianceOnDemandOnly: a.ComplianceOnDemandOnly, ComplianceOpenscapEnabled: a.OpenscapEnabled, ComplianceDockerBenchEnabled: a.DockerBenchEnabled,
			DockerLocked: dockerOff, ComplianceLocked: complianceOff}); err != nil {
			return nil, err
		}
		if err := q.DeleteEmptyPendingConfig(ctx, hostID); err != nil {
			return nil, err
		}
	case mergePending:
		if err := q.DeletePendingConfig(ctx, hostID); err != nil {
			return nil, err
		}
	}
	if err := q.ClearIntegrationsReapply(ctx, hostID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	if err := send(out); err != nil {
		requestedAt := pgtype.Timestamptz{}
		if out.RequestedAt != nil {
			requestedAt = pgtype.Timestamptz{Time: *out.RequestedAt, Valid: true}
		}
		snap, _ := json.Marshal(a)
		bg := context.WithoutCancel(ctx)
		if rerr := d.Queries.RequeuePendingConfig(bg, db.RequeuePendingConfigParams{HostID: hostID, ApplyRequestedAt: requestedAt, ApplySnapshot: snap,
			DeliveryStartedAt: host.LockedAt}); rerr != nil {
			if merr := d.Queries.MarkIntegrationsReapply(bg, hostID); merr != nil {
				return nil, errors.Join(err, rerr, merr)
			}
			return nil, errors.Join(err, rerr)
		}
		return nil, err
	}
	return &out, nil
}

// AnyNeedsDelivery reports whether any host has a requested Apply or a lost delivery waiting for its agent.
func (s *PendingConfigStore) AnyNeedsDelivery(ctx context.Context) (bool, error) {
	return s.db.DB(ctx).Queries.AnyHostNeedsDelivery(ctx)
}

// NeedsDelivery reports whether the host has a requested Apply or a lost delivery waiting for its agent.
func (s *PendingConfigStore) NeedsDelivery(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.HostNeedsDelivery(ctx, hostID)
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

// ReapplyNeeded reports when a delivery to the host was lost and could not be queued again, or nil.
func (s *PendingConfigStore) ReapplyNeeded(ctx context.Context, hostID string) (*time.Time, error) {
	at, err := s.db.DB(ctx).Queries.GetIntegrationsReapply(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !at.Valid {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t := at.Time
	return &t, nil
}
