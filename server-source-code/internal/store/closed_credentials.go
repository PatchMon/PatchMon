package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

// AuditEventCredentialJobCancelled is a waiting run or reboot that did not start because its API credential was disabled or deleted.
const AuditEventCredentialJobCancelled = "api_credential_job_cancelled"

// CancelOfClosedCredential cancels a waiting run whose API credential was disabled or deleted, and reports whether it did.
func (s *PatchRunsStore) CancelOfClosedCredential(ctx context.Context, runID string) (bool, error) {
	return cancelOfClosedCredential(ctx, s.db.DB(ctx), "patch_run_id", runID, func(q *db.Queries) (db.CancelPatchRunOfClosedCredentialRow, error) {
		return q.CancelPatchRunOfClosedCredential(ctx, runID)
	})
}

// CancelOfClosedCredential cancels a waiting reboot whose API credential was disabled or deleted, and reports whether it did.
func (s *HostRebootsStore) CancelOfClosedCredential(ctx context.Context, rebootID string) (bool, error) {
	return cancelOfClosedCredential(ctx, s.db.DB(ctx), "reboot_id", rebootID, func(q *db.Queries) (db.CancelPatchRunOfClosedCredentialRow, error) {
		row, err := q.CancelRebootOfClosedCredential(ctx, rebootID)
		return db.CancelPatchRunOfClosedCredentialRow(row), err
	})
}

func cancelOfClosedCredential(ctx context.Context, d *database.DB, kind, id string, cancel func(*db.Queries) (db.CancelPatchRunOfClosedCredentialRow, error)) (bool, error) {
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	row, err := cancel(q)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := insertAuditLog(ctx, q, AuditEntry{Event: AuditEventCredentialJobCancelled, Success: true, Metadata: map[string]any{
		kind: id, "host_id": row.HostID, "credential_id": row.ApiCredentialID, "credential_name": row.ApiCredentialName, "reason": row.ErrorMessage}}); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
