package store

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/jackc/pgx/v5"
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

// Deliver applies the host's pending config under a lock on its row: send gets the host's settings with
// the pending config merged in and the settings before it, and on success the host takes them and the
// pending row is deleted. With onlyRequested it delivers only a pending config whose apply was requested.
// It returns false when there was nothing to deliver, so two callers never deliver the same change twice.
func (s *PendingConfigStore) Deliver(ctx context.Context, hostID string, onlyRequested bool, send func(applied, before AppliedIntegrations) error) (bool, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	lock, err := q.LockPendingConfig(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if onlyRequested && !lock.ApplyRequestedAt.Valid {
		return false, nil
	}
	rows, err := q.ListHostIntegrationStates(ctx, []string{hostID})
	if err != nil || len(rows) == 0 {
		return false, err
	}
	st := rows[0]
	before := AppliedIntegrations{DockerEnabled: st.DockerEnabled, ComplianceEnabled: st.ComplianceEnabled, ComplianceOnDemandOnly: st.ComplianceOnDemandOnly,
		OpenscapEnabled: st.ComplianceOpenscapEnabled, DockerBenchEnabled: st.ComplianceDockerBenchEnabled}
	applied := before
	pick := func(dst *bool, v *bool) {
		if v != nil {
			*dst = *v
		}
	}
	pick(&applied.DockerEnabled, st.PendingDockerEnabled)
	pick(&applied.ComplianceEnabled, st.PendingComplianceEnabled)
	pick(&applied.ComplianceOnDemandOnly, st.PendingComplianceOnDemandOnly)
	pick(&applied.OpenscapEnabled, st.PendingComplianceOpenscapEnabled)
	pick(&applied.DockerBenchEnabled, st.PendingComplianceDockerBenchEnabled)
	if err := send(applied, before); err != nil {
		return false, err
	}
	if err := q.ApplyHostIntegrations(ctx, db.ApplyHostIntegrationsParams{ID: hostID, DockerEnabled: applied.DockerEnabled, ComplianceEnabled: applied.ComplianceEnabled,
		ComplianceOnDemandOnly: applied.ComplianceOnDemandOnly, ComplianceOpenscapEnabled: applied.OpenscapEnabled, ComplianceDockerBenchEnabled: applied.DockerBenchEnabled}); err != nil {
		return false, err
	}
	if err := q.DeletePendingConfig(ctx, hostID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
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
