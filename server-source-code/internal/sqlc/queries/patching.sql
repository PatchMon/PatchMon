-- patch_runs
-- name: CreatePatchRun :exec
INSERT INTO patch_runs (id, host_id, job_id, patch_type, package_name, package_names, status, shell_output, triggered_by_user_id, dry_run, scheduled_at, policy_id, policy_name, policy_snapshot, validation_run_id, approved_by_user_id, windows_include_updates, windows_include_apps, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, NOW(), NOW());

-- name: UpdatePatchRunValidated :exec
-- Agent streams progress chunks during the run, then sends the final authoritative
-- output on the terminal stage; REPLACE (not append) so the final record is never
-- a duplicate of the streamed progress.
UPDATE patch_runs SET status = 'validated', shell_output = sqlc.arg('shell_output'), packages_affected = sqlc.arg('packages_affected'), error_message = COALESCE(sqlc.narg('error_message')::text, error_message), completed_at = NOW(), updated_at = NOW() WHERE id = sqlc.arg('id');

-- name: MarkValidationApproved :execrows
-- Declared :execrows, not :exec, because the status guard IS the concurrency
-- control. Two approvals racing both pass the handler's Go-side status check;
-- only one of them updates a row here, and the loser must be told so rather
-- than going on to create a second patch run and enqueue a second task.
UPDATE patch_runs SET status = 'approved', approved_by_user_id = $2, updated_at = NOW() WHERE id = $1 AND status IN ('validated', 'pending_validation', 'pending_approval');

-- name: SetPatchRunPolicySnapshot :exec
UPDATE patch_runs SET policy_id = $2, policy_name = $3, policy_snapshot = $4, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunScheduledAt :exec
UPDATE patch_runs SET scheduled_at = $2, updated_at = NOW() WHERE id = $1;

-- name: SetPatchRunRebootRequired :exec
UPDATE patch_runs SET reboot_required = $2, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunPackagesAffected :exec
UPDATE patch_runs SET packages_affected = $2, updated_at = NOW() WHERE id = $1;

-- name: DeletePatchRun :exec
DELETE FROM patch_runs WHERE id = $1;

-- name: GetPatchRunByID :one
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, h.package_manager AS host_package_manager, u.username AS triggered_by_username, au.username AS approved_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users au ON pr.approved_by_user_id = au.id
WHERE pr.id = $1;

-- name: GetPatchRunByIDSimple :one
SELECT * FROM patch_runs WHERE id = $1;

-- name: UpdatePatchRunStarted :exec
-- Clear dry-run output fields so real-run output starts fresh.
-- Allow-list, not deny-list: agent credentials must not be able to start a
-- scheduled, pending_approval or approved run. agent_disconnected lets a recovering agent unwedge the row.
UPDATE patch_runs SET status = 'running', started_at = NOW(), completed_at = NULL,
    shell_output = '', packages_affected = NULL, error_message = NULL, updated_at = NOW()
WHERE id = $1
  AND status IN ('queued','pending_validation','running','agent_disconnected');

-- name: ActivateScheduledPatchRun :execrows
UPDATE patch_runs SET status = 'queued', updated_at = NOW()
WHERE id = $1 AND status = 'scheduled';

-- name: SkipScheduledPatchRun :execrows
UPDATE patch_runs SET status = 'cancelled', error_message = $2, completed_at = NOW(), updated_at = NOW()
WHERE id = $1 AND status = 'scheduled';

-- name: RequeuePatchRun :execrows
UPDATE patch_runs SET status = $2, updated_at = NOW()
WHERE id = $1 AND status IN ('queued', 'pending_validation');

-- name: MarkPatchRunDispatched :execrows
UPDATE patch_runs SET status = 'running', updated_at = NOW()
WHERE id = $1 AND status IN ('queued', 'pending_validation');

-- name: ClearScheduledAt :exec
UPDATE patch_runs SET scheduled_at = NULL, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunProgress :exec
UPDATE patch_runs SET shell_output = shell_output || $2, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunCompleted :execrows
-- REPLACE (not append) - agent streams progress chunks then sends final full output.
-- agent_disconnected and timed_out are intentionally NOT in the guard: both are
-- server-side "we gave up waiting" markers, so a recovering agent posting a late
-- genuine "completed" must be able to unwedge the row and deliver the real output.
UPDATE patch_runs SET status = 'completed', shell_output = sqlc.arg('shell_output'), error_message = COALESCE(sqlc.narg('error_message')::text, error_message), completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id')
  AND status NOT IN ('cancelled','completed','failed','validated','dry_run_completed');

-- name: UpdatePatchRunFailed :execrows
-- REPLACE (not append) - agent streams progress chunks then sends final full output.
-- agent_disconnected and timed_out are intentionally NOT in the guard so a
-- recovering agent that posts a late "failed" can still unwedge the row.
UPDATE patch_runs SET status = 'failed', shell_output = $2, error_message = $3, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status NOT IN ('cancelled','completed','failed','validated','dry_run_completed');

-- name: UpdatePatchRunCancelled :execrows
-- Terminal cancelled state set by the agent's late "cancelled" stage report.
-- Replaces shell_output with the full captured output so rollback/cleanup text is preserved.
-- :execrows so the handler can detect concurrent termination (rows=0) cleanly.
-- agent_disconnected and timed_out are intentionally NOT in the guard so a
-- recovering agent that posts a late "cancelled" can still unwedge the row.
-- 'cancelled' STAYS in the guard: a DB-first user cancel already owns the row,
-- and the fields-only UpdatePatchRunCancelledOutput below is the path that
-- lets the agent's authoritative output land on it without a status change.
UPDATE patch_runs SET status = 'cancelled', shell_output = $2, error_message = $3, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status NOT IN ('cancelled','completed','failed','validated','dry_run_completed');

-- name: UpdatePatchRunCancelledOutput :execrows
-- Fields-only follow-up for the DB-first user-cancel path
-- (MarkPatchRunCancelledByUser sets status='cancelled' immediately, so the
-- agent's subsequent "cancelled" stage report is blocked by the status guard
-- on UpdatePatchRunCancelled). This id-scoped update writes ONLY the agent's
-- authoritative captured output; it never changes status, so a 'completed'
-- report can still not overwrite a cancelled run. error_message is preserved
-- when already set (the user-initiated reason is the more informative one)
-- and filled in from the agent only when the column is still NULL.
UPDATE patch_runs
SET shell_output = $2,
    error_message = COALESCE(error_message, $3),
    updated_at = NOW()
WHERE id = $1
  AND status = 'cancelled';

-- name: MarkPatchRunCancelledByUser :execrows
-- User-initiated cancel from StopRun. Deliberately does NOT touch shell_output
-- so progress chunks the agent appended between our read and write are preserved.
-- Same status guard as UpdatePatchRunCancelled.
UPDATE patch_runs SET status = 'cancelled', error_message = $2, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status NOT IN ('cancelled','timed_out','completed','failed','validated','dry_run_completed');

-- name: ListPatchRuns :many
-- The 'status' filter accepts an exact status value. The pseudo-value
-- 'active' matches the in-flight runs that block a host: queued, pending_validation, running.
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCreatedAtAsc :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.created_at ASC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStartedAt :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.started_at, pr.created_at) DESC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStartedAtAsc :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.started_at, pr.created_at) ASC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCompletedAt :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.completed_at, pr.created_at) DESC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCompletedAtAsc :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.completed_at, pr.created_at) ASC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStatus :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.status ASC, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStatusDesc :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND pr.status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND pr.status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.status DESC, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: CountPatchRuns :one
SELECT COUNT(*) FROM patch_runs
WHERE (sqlc.arg('host_id')::text = '' OR host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR (sqlc.arg('status')::text = 'active' AND status IN ('queued', 'pending_validation', 'running'))
    OR (sqlc.arg('status')::text <> 'active' AND status = sqlc.arg('status'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR patch_type = sqlc.arg('patch_type'));

-- name: HostHasActivePatchRun :one
SELECT EXISTS(SELECT 1 FROM patch_runs WHERE host_id = $1 AND status IN ('queued', 'pending_validation', 'running'));

-- name: ListActivePatchRuns :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE pr.status IN ('scheduled', 'queued', 'running', 'pending_validation', 'pending_approval', 'validated') AND (pr.dry_run = false OR pr.dry_run IS NULL OR pr.status IN ('pending_validation', 'pending_approval', 'validated'))
ORDER BY pr.created_at ASC;

-- name: CountPatchRunsTotal :one
SELECT COUNT(*) FROM patch_runs
WHERE (dry_run = false OR dry_run IS NULL)
  AND (sqlc.narg('host_ids')::text[] IS NULL OR host_id = ANY(sqlc.narg('host_ids')::text[]));

-- name: ListPatchRunsByStatus :many
SELECT status, COUNT(*)::int AS count FROM patch_runs
WHERE ((dry_run = false OR dry_run IS NULL) OR status IN ('pending_validation', 'pending_approval', 'validated'))
  AND (sqlc.narg('host_ids')::text[] IS NULL OR host_id = ANY(sqlc.narg('host_ids')::text[]))
GROUP BY status;

-- name: ListRecentPatchRuns :many
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
WHERE (pr.dry_run = false OR pr.dry_run IS NULL)
  AND (
    sqlc.narg('host_ids')::text[] IS NULL
    OR pr.host_id = ANY(sqlc.narg('host_ids')::text[])
  )
ORDER BY pr.created_at DESC
LIMIT sqlc.arg('row_limit');

-- name: ListPatchRunsByPackage :many
SELECT pr.id, pr.host_id, pr.completed_at, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
WHERE pr.status = 'completed'
  AND (pr.dry_run = false OR pr.dry_run IS NULL)
  AND (
    pr.package_name = sqlc.arg('package_name')
    OR (pr.package_names IS NOT NULL AND pr.package_names @> jsonb_build_array(sqlc.arg('package_name')::text))
    OR (pr.packages_affected IS NOT NULL AND pr.packages_affected @> jsonb_build_array(sqlc.arg('package_name')::text))
  )
ORDER BY pr.completed_at DESC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- patch_policies
-- name: ListPatchPolicies :many
SELECT * FROM patch_policies ORDER BY name ASC;

-- name: GetPatchPolicyByID :one
SELECT * FROM patch_policies WHERE id = $1;

-- name: CreatePatchPolicy :exec
INSERT INTO patch_policies (id, name, description, patch_delay_type, delay_minutes, fixed_time_utc, timezone, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW());

-- name: UpdatePatchPolicy :exec
UPDATE patch_policies
SET name = $2, description = $3, patch_delay_type = $4, delay_minutes = $5, fixed_time_utc = $6, timezone = $7, updated_at = NOW()
WHERE id = $1;

-- name: DeletePatchPolicy :exec
DELETE FROM patch_policies WHERE id = $1;

-- name: GetPatchPolicyForUpdate :one
SELECT * FROM patch_policies WHERE id = $1 FOR UPDATE;

-- name: UpdatePatchPolicyAutoPatch :exec
UPDATE patch_policies
SET auto_patch_enabled = $2, auto_patch_days = $3, auto_patch_time = $4,
    auto_patch_stagger_minutes = $5, auto_reboot = $6, auto_patch_last_slot = $7
WHERE id = $1;

-- name: ListAutoPatchPolicies :many
SELECT * FROM patch_policies WHERE auto_patch_enabled = true ORDER BY name ASC, id ASC;

-- name: ClaimAutoPatchSlot :execrows
-- Matches only while the schedule is the one the slot was computed from.
UPDATE patch_policies SET auto_patch_last_slot = sqlc.arg('slot')
WHERE id = sqlc.arg('id') AND auto_patch_enabled = true
  AND auto_patch_days = sqlc.narg('days') AND auto_patch_time = sqlc.narg('time_of_day')
  AND (auto_patch_last_slot IS NULL OR auto_patch_last_slot < sqlc.arg('slot'));

-- name: ListAutoPatchTargets :many
SELECT h.id, h.api_id, h.friendly_name, h.hostname, h.os_type, (aph.host_id IS NOT NULL)::boolean AS allowed,
  EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.patch_policy_id = $1 AND e.host_id = h.id) AS excluded
FROM hosts h
LEFT JOIN auto_patch_hosts aph ON aph.host_id = h.id
WHERE EXISTS (SELECT 1 FROM patch_policy_assignments a
              WHERE a.patch_policy_id = $1 AND a.target_type = 'host' AND a.target_id = h.id)
   OR EXISTS (SELECT 1 FROM patch_policy_assignments a
              JOIN host_group_memberships m ON m.host_group_id = a.target_id
              WHERE a.patch_policy_id = $1 AND a.target_type = 'host_group' AND m.host_id = h.id)
ORDER BY h.friendly_name ASC, h.id ASC;

-- name: AllowAutoPatchHost :execrows
INSERT INTO auto_patch_hosts (host_id, enabled_by_user_id, created_at) VALUES ($1, $2, $3)
ON CONFLICT (host_id) DO NOTHING;

-- name: DisallowAutoPatchHost :execrows
DELETE FROM auto_patch_hosts WHERE host_id = $1;

-- name: IsAutoPatchHostAllowed :one
SELECT EXISTS(SELECT 1 FROM auto_patch_hosts WHERE host_id = $1);

-- name: ListHostIDsWithPendingAutoPatchRuns :many
SELECT DISTINCT host_id FROM patch_runs
WHERE status IN ('scheduled', 'queued') AND policy_snapshot->>'auto_patch' = 'true';

-- name: CancelUndispatchedPatchRun :execrows
UPDATE patch_runs SET status = 'cancelled', error_message = $2, completed_at = NOW(), updated_at = NOW()
WHERE id = $1 AND status IN ('scheduled', 'queued');

-- patch_policy_assignments
-- name: GetDirectPatchPolicyAssignment :one
SELECT pp.* FROM patch_policy_assignments ppa
JOIN patch_policies pp ON ppa.patch_policy_id = pp.id
WHERE ppa.target_type = 'host' AND ppa.target_id = $1
ORDER BY ppa.created_at ASC
LIMIT 1;

-- name: GetHostGroupMemberships :many
SELECT host_group_id FROM host_group_memberships WHERE host_id = $1 ORDER BY host_group_id;

-- name: GetPatchPolicyByGroupAssignment :one
SELECT pp.* FROM patch_policy_assignments ppa
JOIN patch_policies pp ON ppa.patch_policy_id = pp.id
WHERE ppa.target_type = 'host_group' AND ppa.target_id = $1
ORDER BY ppa.created_at ASC
LIMIT 1;

-- name: ExistsPatchPolicyExclusion :one
SELECT EXISTS(SELECT 1 FROM patch_policy_exclusions WHERE patch_policy_id = $1 AND host_id = $2);

-- name: ListPatchPolicyAssignments :many
SELECT * FROM patch_policy_assignments WHERE patch_policy_id = $1 AND target_type = $2 AND target_id = $3;

-- name: ListPatchPolicyAssignmentsByPolicy :many
SELECT * FROM patch_policy_assignments WHERE patch_policy_id = $1 ORDER BY created_at ASC;

-- name: CreatePatchPolicyAssignment :exec
INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, created_at, updated_at)
VALUES ($1, $2, $3, $4, NOW(), NOW());

-- name: DeletePatchPolicyAssignment :exec
DELETE FROM patch_policy_assignments WHERE id = $1;

-- name: GetPatchPolicyAssignmentByID :one
SELECT * FROM patch_policy_assignments WHERE id = $1;

-- patch_policy_exclusions
-- name: ListPatchPolicyExclusions :many
SELECT ppe.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname
FROM patch_policy_exclusions ppe
LEFT JOIN hosts h ON ppe.host_id = h.id
WHERE ppe.patch_policy_id = $1;

-- name: CreatePatchPolicyExclusion :exec
INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, created_at, updated_at)
VALUES ($1, $2, $3, NOW(), NOW());

-- name: DeletePatchPolicyExclusion :exec
DELETE FROM patch_policy_exclusions WHERE patch_policy_id = $1 AND host_id = $2;

-- name: MarkUndispatchedPatchRunsTimedOut :many
-- Keyed on when the run became due, not updated_at: the offline-agent retry bumps updated_at every 5 minutes.
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.narg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE status IN ('scheduled', 'queued', 'pending_validation')
  AND COALESCE(scheduled_at, created_at) < sqlc.arg('due_before')
RETURNING id, host_id, (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- name: MarkPatchRunsTimedOut :many
-- Stall sweep. The predicate is deliberately "no activity since", NOT "started
-- before": every progress chunk the agent streams bumps updated_at (see
-- UpdatePatchRunProgress), so a long-but-healthy run (dist-upgrade on slow
-- disk routinely exceeds 30 minutes) keeps refreshing its own liveness while a
-- genuinely wedged run does not. Using elapsed-since-start here would mark
-- every long run timed_out while it was still working and discard the real
-- outcome the agent later reports.
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.narg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE patch_runs.status = 'running'
  AND patch_runs.updated_at < sqlc.arg('stale_before')
RETURNING id, host_id, (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- name: MarkPatchRunsAgentDisconnected :execrows
UPDATE patch_runs
SET status = 'agent_disconnected', error_message = $1, completed_at = NOW(), updated_at = NOW()
WHERE host_id = $2 AND status = 'running';
