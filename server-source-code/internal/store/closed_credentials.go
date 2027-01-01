package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// AuditEventCredentialJobCancelled is a waiting run or reboot that did not start because its API credential may not start it any more.
const AuditEventCredentialJobCancelled = "api_credential_job_cancelled"

type scopeNeed struct{ resource, action string }

// CancelWithoutCredential cancels a waiting run that its API credential may not start any more, and reports whether it did.
func (s *PatchRunsStore) CancelWithoutCredential(ctx context.Context, runID string) (bool, error) {
	d := s.db.DB(ctx)
	run, err := d.Queries.GetWaitingRunOfCredential(ctx, runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	needs := []scopeNeed{{"patching", "run"}}
	if run.DryRun {
		needs[0].action = "dry_run"
	} else if run.RebootPolicy != RebootPolicyNever {
		needs = append(needs, scopeNeed{"reboot", "run"})
	}
	job := credentialJob{kind: "patch_run_id", id: runID, hostID: run.HostID, credentialID: *run.ApiCredentialID, credentialName: deref(run.ApiCredentialName), end: ", so this run did not start"}
	return job.cancelUnlessAllowed(ctx, d, needs, func(q *db.Queries, reason string) (int64, error) {
		return q.CancelWaitingRunOfCredential(ctx, db.CancelWaitingRunOfCredentialParams{ID: runID, Reason: reason})
	})
}

// CancelWithoutCredential cancels a waiting reboot that its API credential may not start any more, and reports whether it did.
func (s *HostRebootsStore) CancelWithoutCredential(ctx context.Context, rebootID string) (bool, error) {
	d := s.db.DB(ctx)
	r, err := d.Queries.GetWaitingRebootOfCredential(ctx, rebootID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	job := credentialJob{kind: "reboot_id", id: rebootID, hostID: r.HostID, credentialID: *r.ApiCredentialID, credentialName: deref(r.ApiCredentialName), end: ", so the host was not rebooted"}
	return job.cancelUnlessAllowed(ctx, d, []scopeNeed{{"reboot", "run"}}, func(q *db.Queries, reason string) (int64, error) {
		return q.CancelWaitingRebootOfCredential(ctx, db.CancelWaitingRebootOfCredentialParams{ID: rebootID, Reason: reason})
	})
}

type credentialJob struct{ kind, id, hostID, credentialID, credentialName, end string }

func (j credentialJob) cancelUnlessAllowed(ctx context.Context, d *database.DB, needs []scopeNeed, cancel func(*db.Queries, string) (int64, error)) (bool, error) {
	why, err := j.refusal(ctx, d, needs)
	if err != nil || why == "" {
		return false, err
	}
	reason := `The API key "` + j.credentialName + `" ` + why + j.end
	tx, err := d.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	n, err := cancel(q, reason)
	if err != nil || n == 0 {
		return false, err
	}
	if err := insertAuditLog(ctx, q, AuditEntry{Event: AuditEventCredentialJobCancelled, Success: true, Metadata: map[string]any{
		j.kind: j.id, "host_id": j.hostID, "credential_id": j.credentialID, "credential_name": j.credentialName, "reason": reason}}); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// refusal says why the credential could not ask for the job now, or "". It looks at what a new request is checked for.
func (j credentialJob) refusal(ctx context.Context, d *database.DB, needs []scopeNeed) (string, error) {
	c, err := d.Queries.GetCredentialStanding(ctx, db.GetCredentialStandingParams{ID: j.credentialID, HostID: j.hostID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "was deleted", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case !c.IsActive:
		return "was disabled", nil
	case c.ExpiresAt.Valid && c.ExpiresAt.Time.Before(time.Now()):
		return "has expired", nil
	case c.OwnerID == nil:
		return "has no owner any more", nil
	case c.OwnerActive == nil || !*c.OwnerActive:
		return "has an owner whose account is disabled", nil
	}
	client := deref(c.OwnerRole) == models.RoleMSPClient
	if hook := clientscope.Installed(); !client && hook != nil {
		if client, err = hook.BelongsToClient(ctx, d.RawQueryRow, *c.OwnerID); err != nil {
			return "", err
		}
	}
	if client {
		return "has an owner who is a client user", nil
	}
	scopes, err := apiscope.Parse(c.Scopes)
	if err != nil {
		return "has permissions that cannot be read", nil
	}
	var permissions map[string]any
	if len(c.OwnerPermissions) > 0 {
		if err := json.Unmarshal(c.OwnerPermissions, &permissions); err != nil {
			return "", err
		}
	}
	for _, n := range needs {
		if !apiscope.Has(scopes, n.resource, n.action) {
			return "no longer has the scope " + n.resource + ":" + n.action, nil
		}
		scope, _ := apiscope.Find(n.resource, n.action)
		for _, p := range scope.Permissions {
			if permissions[p] != true {
				return "has an owner whose role no longer has the permission " + apiscope.PermissionNames(p), nil
			}
		}
	}
	if !c.ReachesHost {
		return "is limited to host groups that this host is not in", nil
	}
	return "", nil
}
