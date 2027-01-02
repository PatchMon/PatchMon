-- patch_runs
-- name: CreatePatchRun :exec
INSERT INTO patch_runs (id, host_id, job_id, patch_type, package_name, package_names, status, shell_output, triggered_by_user_id, dry_run, scheduled_at, policy_id, policy_name, policy_snapshot, validation_run_id, approved_by_user_id, windows_include_updates, windows_include_apps, macos_scope, reboot_policy, batch_id, dispatch_deadline, run_options, package_versions, approval_required_by_policy, requested_by_user_id_snapshot, requested_by_username_snapshot, actions, api_credential_id, api_credential_name, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, (SELECT username FROM users WHERE id = $26), $27, $28, $29, NOW(), NOW());

-- name: UpdatePatchRunValidated :execrows
-- Agent streams progress chunks during the run, then sends the final authoritative
-- output on the terminal stage; REPLACE (not append) so the final record is never
-- a duplicate of the streamed progress. Only an open dry run can become validated.
UPDATE patch_runs SET status = 'validated', shell_output = sqlc.arg('shell_output'), packages_affected = sqlc.arg('packages_affected'), error_message = COALESCE(sqlc.narg('error_message')::text, CASE WHEN status IN ('agent_disconnected','timed_out') THEN NULL ELSE error_message END), completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id') AND dry_run
  AND status IN ('pending_validation','running','agent_disconnected','timed_out');

-- name: MarkValidationApproved :execrows
-- Declared :execrows, not :exec, because the status guard IS the concurrency
-- control. Two approvals racing both pass the handler's Go-side status check;
-- only one of them updates a row here, and the loser must be told so rather
-- than going on to create a second patch run and enqueue a second task.
UPDATE patch_runs SET status = 'approved', approved_by_user_id = $2, updated_at = NOW() WHERE id = $1 AND status IN ('validated', 'pending_validation', 'pending_approval');

-- name: UseValidatedDryRun :execrows
-- A dry run that a host policy or rollout made belongs to that policy's own run.
UPDATE patch_runs SET status = 'approved', policy_snapshot = COALESCE(policy_snapshot, '{}'::jsonb) || '{"used_without_approval": true}', updated_at = NOW()
WHERE id = sqlc.arg('id') AND host_id = sqlc.arg('host_id') AND dry_run AND status = 'validated'
  AND (policy_snapshot ->> 'source') IS DISTINCT FROM 'policy';

-- name: GiveBackDryRun :exec
UPDATE patch_runs SET status = 'validated', policy_snapshot = policy_snapshot - 'used_without_approval', updated_at = NOW()
WHERE id = $1 AND dry_run AND status = 'approved' AND policy_snapshot ? 'used_without_approval';

-- name: ListApprovedDryRuns :many
SELECT d.id, COALESCE(d.policy_snapshot ? 'used_without_approval', FALSE)::boolean AS without_approval,
    COALESCE((SELECT r.id FROM patch_runs r WHERE r.validation_run_id = d.id ORDER BY r.created_at DESC, r.id DESC LIMIT 1), '')::text AS used_by_run_id
FROM patch_runs d
WHERE d.id = ANY(sqlc.arg('ids')::text[]) AND d.dry_run AND d.status = 'approved';

-- name: GetWaitingRunOfCredential :one
-- A run that somebody approved is that person's. One with phase 'pre' has not been sent to the host yet.
SELECT host_id, api_credential_id, api_credential_name, dry_run, reboot_policy FROM patch_runs
WHERE id = $1 AND api_credential_id IS NOT NULL AND approved_by_user_id IS NULL
  AND (status IN ('queued', 'scheduled', 'pending_validation') OR (status = 'running' AND phase = 'pre'));

-- name: CancelWaitingRunOfCredential :execrows
UPDATE patch_runs SET status = 'cancelled', error_message = sqlc.arg('reason')::text, completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id') AND approved_by_user_id IS NULL
  AND (status IN ('queued', 'scheduled', 'pending_validation') OR (status = 'running' AND phase = 'pre'));

-- name: GetCredentialStanding :one
SELECT t.is_active, t.expires_at, t.scopes,
    u.id AS owner_id, u.is_active AS owner_active, u.role AS owner_role, to_jsonb(p) AS owner_permissions,
    (t.allowed_host_group_ids IS NULL OR EXISTS (SELECT 1 FROM host_group_memberships m
        WHERE m.host_id = sqlc.arg('host_id') AND m.host_group_id = ANY(t.allowed_host_group_ids)))::boolean AS reaches_host
FROM auto_enrollment_tokens t
LEFT JOIN users u ON u.id = t.created_by_user_id
LEFT JOIN role_permissions p ON p.role = u.role
WHERE t.id = sqlc.arg('id');

-- name: SetPatchRunPolicySnapshot :exec
UPDATE patch_runs SET policy_id = $2, policy_name = $3, policy_snapshot = $4, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunScheduledAt :exec
UPDATE patch_runs SET scheduled_at = $2, updated_at = NOW() WHERE id = $1;

-- name: SetPatchRunRebootRequired :exec
UPDATE patch_runs SET reboot_required = $2, updated_at = NOW() WHERE id = $1;

-- name: ResolvePatchRunPendingReboot :execrows
UPDATE patch_runs SET reboot_required = sqlc.arg('reboot_required'), updated_at = NOW()
WHERE id = sqlc.arg('id') AND host_id = sqlc.arg('host_id') AND status = 'completed' AND NOT dry_run
  AND reboot_policy = 'if_required' AND reboot_required IS NULL
  AND completed_at > NOW() - INTERVAL '10 minutes'
  AND completed_at <= NOW() - make_interval(secs => sqlc.arg('report_age_seconds')::float8);

-- name: ExpirePatchRunPendingReboots :many
UPDATE patch_runs SET reboot_required = false, updated_at = NOW()
WHERE status = 'completed' AND NOT dry_run AND reboot_policy = 'if_required' AND reboot_required IS NULL
  AND completed_at <= NOW() - INTERVAL '10 minutes'
RETURNING id, host_id;

-- name: UpdatePatchRunPackagesAffected :exec
UPDATE patch_runs SET packages_affected = $2, updated_at = NOW() WHERE id = $1;

-- name: LockDeletablePatchRun :one
SELECT id FROM patch_runs
WHERE id = $1 AND status IN ('queued', 'pending_validation', 'pending_approval', 'validated', 'approved', 'scheduled')
FOR UPDATE;

-- name: DeletePatchRun :exec
DELETE FROM patch_runs WHERE id = $1;

-- name: GetPatchRunByID :one
SELECT pr.*, h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, h.package_manager AS host_package_manager, u.username AS triggered_by_username, au.username AS approved_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users au ON pr.approved_by_user_id = au.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE pr.id = $1;

-- name: GetPatchRunOutputSize :one
SELECT octet_length(shell_output)::bigint FROM patch_runs WHERE id = $1;

-- name: GetPatchRunWithoutOutput :one
-- For everything that does not show the output, which can have 2 MB. Same columns as GetPatchRunByID.
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, ''::text AS shell_output, pr.error_message,
    pr.started_at, pr.completed_at, pr.scheduled_at, pr.triggered_by_user_id, pr.approved_by_user_id, pr.dry_run, pr.packages_affected, pr.policy_id,
    pr.policy_name, pr.policy_snapshot, pr.validation_run_id, pr.created_at, pr.updated_at, pr.reboot_required, pr.windows_include_updates,
    pr.windows_include_apps, pr.macos_scope, pr.reboot_policy, pr.batch_id, pr.dispatch_deadline, pr.run_options, pr.package_versions,
    pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.requested_by_username_snapshot, pr.failure_cause, pr.failure_evidence,
    pr.declined_by_user_id, pr.declined_at, pr.decline_reason, pr.retried_as_run_id, pr.agent_end_pending, pr.actions, pr.phase,
    pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, h.package_manager AS host_package_manager, u.username AS triggered_by_username, au.username AS approved_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users au ON pr.approved_by_user_id = au.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE pr.id = $1;

-- name: GetPatchRunByIDSimple :one
SELECT * FROM patch_runs WHERE id = $1;

-- name: UpdatePatchRunStarted :one
-- Clear dry-run output fields so real-run output starts fresh.
-- Allow-list, not deny-list: agent credentials must not be able to start a
-- scheduled, pending_approval or approved run. agent_disconnected lets a recovering agent unwedge the row.
WITH prev AS (SELECT p.started_at AS prev_started_at FROM patch_runs p WHERE p.id = $1 FOR UPDATE)
UPDATE patch_runs SET status = 'running', started_at = NOW(), completed_at = NULL,
    shell_output = '', packages_affected = NULL, error_message = NULL, updated_at = NOW()
FROM prev
WHERE patch_runs.id = $1
  AND patch_runs.status IN ('queued','pending_validation','running','agent_disconnected') AND patch_runs.phase IS DISTINCT FROM 'pre'
RETURNING (prev.prev_started_at IS NULL)::boolean AS first_start;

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
WHERE id = $1 AND status IN ('queued', 'pending_validation')
  AND (dispatch_deadline IS NULL OR dispatch_deadline >= (clock_timestamp() AT TIME ZONE 'UTC'));

-- name: ClearScheduledAt :exec
UPDATE patch_runs SET scheduled_at = NULL, updated_at = NOW() WHERE id = $1;

-- name: UpdatePatchRunProgress :exec
-- 2097152 is store.MaxStoredOutput. The final result replaces this output.
-- Also takes the output of a stopped or stalled run until its agent has reported the end, for as long as
-- GetHoldingPatchRun waits for that at most. Keep the condition in step with TouchPatchRunProgress.
UPDATE patch_runs SET updated_at = NOW(), shell_output = CASE
    WHEN octet_length(shell_output) >= 2097152 THEN shell_output
    WHEN octet_length(shell_output) + octet_length(sqlc.arg('output')::text) < 2097152 THEN shell_output || sqlc.arg('output')::text
    ELSE shell_output || sqlc.arg('output')::text || E'\n[PatchMon keeps 2 MB of a run''s live output. The rest is left out until the run ends.]\n'
  END
WHERE id = $1
  AND (status IN ('queued','running','pending_validation')
    OR (agent_end_pending AND status IN ('cancelled','timed_out') AND COALESCE(started_at, completed_at) > NOW() - INTERVAL '6 hours'));

-- name: TouchPatchRunProgress :exec
-- An empty progress report is the agent's heartbeat while the package manager is silent.
UPDATE patch_runs SET updated_at = NOW() WHERE id = $1
  AND (status IN ('queued','running','pending_validation')
    OR (agent_end_pending AND status IN ('cancelled','timed_out') AND COALESCE(started_at, completed_at) > NOW() - INTERVAL '6 hours'));

-- name: UpdatePatchRunCompleted :execrows
-- REPLACE (not append) - agent streams progress chunks then sends final full output.
-- agent_disconnected and timed_out are intentionally NOT in the guard: both are
-- server-side "we gave up waiting" markers, so a recovering agent posting a late
-- genuine "completed" must be able to unwedge the row and deliver the real output.
UPDATE patch_runs SET status = 'completed', shell_output = sqlc.arg('shell_output'), error_message = COALESCE(sqlc.narg('error_message')::text, CASE WHEN status IN ('agent_disconnected','timed_out') THEN NULL ELSE error_message END), completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id') AND NOT dry_run AND phase IS DISTINCT FROM 'pre'
  AND status IN ('queued','running','agent_disconnected','timed_out');

-- name: UpdatePatchRunFailed :execrows
-- REPLACE (not append) - agent streams progress chunks then sends final full output.
-- agent_disconnected and timed_out are intentionally NOT in the guard so a
-- recovering agent that posts a late "failed" can still unwedge the row.
UPDATE patch_runs SET status = 'failed', shell_output = $2, error_message = $3, failure_cause = $4, failure_evidence = $5, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status NOT IN ('cancelled','completed','failed','validated','dry_run_completed','skipped','approved','declined');

-- name: UpdatePatchRunFailedByAgent :execrows
-- The agent's own failed report; server-side failures use UpdatePatchRunFailed.
UPDATE patch_runs SET status = 'failed', shell_output = $2, error_message = $3, failure_cause = $4, failure_evidence = $5, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status IN ('queued','running','pending_validation','agent_disconnected','timed_out') AND phase IS DISTINCT FROM 'pre';

-- name: UpdatePatchRunCutOff :execrows
-- The agent found after a start that the run had been cut off, and never got its result. The output streamed so far
-- stays. A queued run is not cut off: it will be sent again.
UPDATE patch_runs SET status = 'failed', error_message = $2, failure_cause = $3, failure_evidence = $4,
    completed_at = COALESCE(completed_at, NOW()), updated_at = NOW()
WHERE id = $1
  AND status IN ('running','agent_disconnected','timed_out') AND phase IS DISTINCT FROM 'pre';

-- name: UpdatePatchRunCancelled :execrows
-- Terminal cancelled state set by the agent's late "cancelled" stage report.
-- Replaces shell_output with the full captured output so rollback/cleanup text is preserved.
-- :execrows so the handler can detect concurrent termination (rows=0) cleanly.
-- agent_disconnected and timed_out are intentionally NOT in the guard so a
-- recovering agent that posts a late "cancelled" can still unwedge the row.
-- 'cancelled' STAYS in the guard: a DB-first user cancel already owns the row,
-- and the fields-only UpdatePatchRunCancelledOutput below is the path that
-- lets the agent's authoritative output land on it without a status change.
UPDATE patch_runs SET status = 'cancelled', shell_output = $2, error_message = $3, failure_cause = $4, failure_evidence = $5, completed_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status IN ('queued','running','pending_validation','agent_disconnected','timed_out') AND phase IS DISTINCT FROM 'pre';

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
UPDATE patch_runs SET status = 'cancelled', error_message = $2, completed_at = NOW(), updated_at = NOW(),
    agent_end_pending = (status IN ('running', 'agent_disconnected') AND phase IS DISTINCT FROM 'pre')
WHERE id = $1
  AND status NOT IN ('cancelled','timed_out','completed','failed','validated','dry_run_completed','declined','approved');

-- name: ListUnclassifiedFailedPatchRuns :many
SELECT id, octet_length(shell_output)::bigint AS output_bytes FROM patch_runs
WHERE status = 'failed' AND failure_cause IS NULL
LIMIT sqlc.arg('row_limit');

-- name: GetUnclassifiedFailedPatchRun :one
SELECT error_message, shell_output FROM patch_runs WHERE id = $1 AND status = 'failed' AND failure_cause IS NULL;

-- name: SetPatchRunFailureCause :execrows
UPDATE patch_runs SET failure_cause = sqlc.arg('failure_cause'), failure_evidence = sqlc.narg('failure_evidence')
WHERE id = sqlc.arg('id') AND status = 'failed' AND failure_cause IS NULL;

-- name: ListPatchRuns :many
-- The 'status' filter is a comma-separated list of statuses. The pseudo-value
-- 'active' matches the in-flight runs that block a host: queued, pending_validation, running.
-- No list of runs reads shell_output: one run can have 2 MB. GetPatchRunByID does.
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCreatedAtAsc :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.created_at ASC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStartedAt :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.started_at, pr.created_at) DESC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStartedAtAsc :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.started_at, pr.created_at) ASC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCompletedAt :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.completed_at, pr.created_at) DESC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByCompletedAtAsc :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY COALESCE(pr.completed_at, pr.created_at) ASC NULLS LAST, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStatus :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.status ASC, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: ListPatchRunsOrderByStatusDesc :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.reboot_policy, pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username, du.username AS declined_by_username
FROM patch_runs pr
LEFT JOIN hosts h ON pr.host_id = h.id
LEFT JOIN users u ON pr.triggered_by_user_id = u.id
LEFT JOIN users du ON pr.declined_by_user_id = du.id
WHERE (sqlc.arg('host_id')::text = '' OR pr.host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR pr.status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND pr.status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR pr.patch_type = sqlc.arg('patch_type'))
ORDER BY pr.status DESC, pr.created_at DESC
LIMIT sqlc.arg('limit_arg') OFFSET sqlc.arg('offset_arg');

-- name: CountPatchRuns :one
SELECT COUNT(*) FROM patch_runs
WHERE (sqlc.arg('host_id')::text = '' OR host_id = sqlc.arg('host_id'))
  AND (
    sqlc.arg('status')::text = ''
    OR status = ANY(string_to_array(sqlc.arg('status')::text, ','))
    OR ('active' = ANY(string_to_array(sqlc.arg('status')::text, ',')) AND status IN ('queued', 'pending_validation', 'running'))
  )
  AND (sqlc.arg('patch_type')::text = '' OR patch_type = sqlc.arg('patch_type'));

-- name: HostHasActivePatchRun :one
SELECT EXISTS(SELECT 1 FROM patch_runs WHERE host_id = $1 AND status IN ('queued', 'pending_validation', 'running'));

-- name: GetHoldingPatchRun :one
-- The patch run that keeps reboots and settings back: an active one, or a cancelled, disconnected or stalled one whose
-- end the agent has not reported. That one counts for 6 hours, until the host restarts or until a later run completes.
SELECT pr.id, pr.status, pr.started_at,
    (CASE WHEN pr.status IN ('queued', 'pending_validation', 'running') THEN NULL
        ELSE COALESCE(pr.started_at, pr.completed_at) + INTERVAL '6 hours' END)::timestamp AS hold_until
FROM patch_runs pr JOIN hosts h ON h.id = pr.host_id
WHERE pr.host_id = sqlc.arg('host_id')
  AND (pr.status IN ('queued', 'pending_validation', 'running')
    OR (pr.agent_end_pending AND NOT pr.dry_run AND pr.status IN ('cancelled', 'agent_disconnected', 'timed_out')
      AND COALESCE(pr.started_at, pr.completed_at) > NOW() - INTERVAL '6 hours'
      AND (h.boot_time IS NULL OR h.boot_time <= COALESCE(pr.started_at, pr.completed_at))
      AND NOT EXISTS (SELECT 1 FROM patch_runs later WHERE later.host_id = pr.host_id AND later.status = 'completed'
          AND later.started_at > COALESCE(pr.started_at, pr.completed_at))))
ORDER BY (pr.status IN ('queued', 'pending_validation', 'running')) DESC, pr.created_at DESC
LIMIT 1;

-- name: MarkPatchRunStopping :exec
-- The agent has reached a limit of its own and waits for the package manager.
UPDATE patch_runs SET agent_end_pending = true, updated_at = NOW() WHERE id = $1 AND status = 'running';

-- name: MarkPatchRunEndedByAgent :exec
UPDATE patch_runs SET agent_end_pending = false WHERE id = $1 AND agent_end_pending;

-- name: ExpirePatchRunAgentEnds :execrows
-- Keep the limit in step with GetHoldingPatchRun.
UPDATE patch_runs SET agent_end_pending = false
WHERE agent_end_pending AND COALESCE(started_at, completed_at, created_at) <= NOW() - INTERVAL '6 hours';

-- name: ListActivePatchRuns :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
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

-- Keep the approval statuses in step with awaitingApprovalStatuses and the failed ones with runStatusGroups["failed"].
-- name: CountRunsThatNeedYou :one
SELECT
    COUNT(*) FILTER (
        WHERE status IN ('pending_approval', 'validated', 'pending_validation')
          AND (dispatch_deadline IS NULL OR dispatch_deadline >= sqlc.arg('now')::timestamp)
          AND COALESCE(NULLIF(triggered_by_user_id, ''), NULLIF(requested_by_user_id_snapshot, '')) IS DISTINCT FROM sqlc.arg('user_id')::text
    )::int AS awaiting_from_others,
    COUNT(*) FILTER (
        WHERE status IN ('failed', 'timed_out', 'agent_disconnected')
          AND COALESCE(completed_at, updated_at) >= sqlc.arg('failed_since')::timestamp
    )::int AS failed_recent
FROM patch_runs
WHERE status IN ('pending_approval', 'validated', 'pending_validation', 'failed', 'timed_out', 'agent_disconnected');

-- name: ListOwnRunsAwaitingApproval :many
SELECT host_id FROM patch_runs
WHERE status IN ('pending_approval', 'validated', 'pending_validation')
  AND (dispatch_deadline IS NULL OR dispatch_deadline >= sqlc.arg('now')::timestamp)
  AND COALESCE(NULLIF(triggered_by_user_id, ''), NULLIF(requested_by_user_id_snapshot, '')) = sqlc.arg('user_id')::text
  AND approval_required_by_policy IS NOT TRUE;

-- Who else could approve a run: an active user whose role can view hosts and manage patching, and for a run
-- that may reboot its host also reboot hosts, as ApproveRun requires.
-- name: OtherPatchRunApprovers :one
SELECT
    EXISTS (SELECT 1 FROM users u JOIN role_permissions rp ON rp.role = u.role
            WHERE u.is_active AND u.id <> sqlc.arg('user_id')::text AND rp.can_view_hosts AND rp.can_manage_patching)::boolean AS without_reboot,
    EXISTS (SELECT 1 FROM users u JOIN role_permissions rp ON rp.role = u.role
            WHERE u.is_active AND u.id <> sqlc.arg('user_id')::text AND rp.can_view_hosts AND rp.can_manage_patching
              AND rp.can_reboot_hosts)::boolean AS with_reboot;

-- name: CountAllPatchRunsByStatus :many
SELECT status, COUNT(*)::int AS count FROM patch_runs GROUP BY status;

-- name: ListRecentPatchRuns :many
SELECT pr.id, pr.host_id, pr.job_id, pr.patch_type, pr.package_name, pr.package_names, pr.status, COALESCE(left(pr.error_message, 1024), '')::text AS error_message, pr.started_at, pr.completed_at,
    pr.scheduled_at, pr.triggered_by_user_id, pr.dry_run,
    (CASE WHEN octet_length(pr.packages_affected::text) <= 32768 THEN pr.packages_affected
        WHEN octet_length(jsonb_path_query_array(pr.packages_affected, '$[0 to 99]')::text) <= 32768 THEN jsonb_path_query_array(pr.packages_affected, '$[0 to 99]') END)::jsonb AS packages_affected,
    (CASE WHEN jsonb_typeof(pr.packages_affected) = 'array' THEN jsonb_array_length(pr.packages_affected) ELSE 0 END)::int AS packages_affected_count,
    pr.validation_run_id, pr.created_at, pr.updated_at, pr.windows_include_updates, pr.windows_include_apps, pr.macos_scope, pr.dispatch_deadline,
    pr.approval_required_by_policy, pr.requested_by_user_id_snapshot, pr.failure_cause, pr.failure_evidence, pr.declined_at, pr.decline_reason,
    pr.agent_end_pending, pr.api_credential_id, pr.api_credential_name,
    h.friendly_name AS host_friendly_name, h.hostname AS host_hostname, h.os_type AS host_os_type, u.username AS triggered_by_username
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

-- patch_policy_assignments
-- name: GetDirectPatchPolicyAssignment :one
SELECT pp.* FROM patch_policy_assignments ppa
JOIN patch_policies pp ON ppa.patch_policy_id = pp.id
WHERE ppa.target_type = 'host' AND ppa.target_id = $1
ORDER BY ppa.created_at ASC
LIMIT 1;

-- name: GetHostGroupMemberships :many
SELECT host_group_id FROM host_group_memberships WHERE host_id = $1;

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
-- A batch run held by max_concurrent is not stalled while a sibling is under way or finished recently,
-- but only until it is older than batch_due_before, so a run for a host that never comes back still ends.
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.narg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE patch_runs.status IN ('scheduled', 'queued', 'pending_validation')
  AND COALESCE(patch_runs.scheduled_at, patch_runs.created_at) < sqlc.arg('due_before')
  AND (COALESCE(patch_runs.scheduled_at, patch_runs.created_at) < sqlc.arg('batch_due_before') OR NOT EXISTS (
      SELECT 1 FROM patch_runs sib
      WHERE patch_runs.batch_id IS NOT NULL AND sib.batch_id = patch_runs.batch_id AND sib.id <> patch_runs.id
        AND ((sib.started_at IS NOT NULL AND sib.completed_at IS NULL) OR sib.completed_at >= sqlc.arg('due_before'))))
RETURNING id, host_id, (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- name: MarkRunOptionsIgnored :exec
UPDATE patch_runs
SET policy_snapshot = COALESCE(policy_snapshot, '{}'::jsonb) || jsonb_build_object('run_options_ignored', sqlc.arg('reason')::text), updated_at = NOW()
WHERE id = sqlc.arg('id');

-- name: ClearRunOptionsIgnored :exec
UPDATE patch_runs SET policy_snapshot = policy_snapshot - 'run_options_ignored'
WHERE id = sqlc.arg('id') AND policy_snapshot ? 'run_options_ignored';

-- name: CloseWindowForPatchRun :one
-- Ends a run whose dispatch deadline has passed before it started; a run that has started is never touched.
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.arg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE patch_runs.id = sqlc.arg('id') AND patch_runs.status IN ('queued', 'scheduled', 'pending_validation', 'pending_approval')
  AND patch_runs.dispatch_deadline IS NOT NULL AND patch_runs.dispatch_deadline < LOCALTIMESTAMP
RETURNING id, host_id, COALESCE(policy_name, '')::text AS policy_name,
          (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- Keep the conditions in step with CancelUnapprovedPolicyRun.
-- name: IsUnapprovedPolicyRun :one
SELECT EXISTS (SELECT 1 FROM patch_runs
    WHERE id = $1 AND status IN ('queued', 'scheduled') AND NOT dry_run
      AND policy_snapshot ->> 'source' = 'policy' AND validation_run_id IS NULL AND approved_by_user_id IS NULL)::BOOLEAN;

-- name: CancelUnapprovedPolicyRun :execrows
UPDATE patch_runs SET status = 'cancelled', error_message = @error_message, completed_at = NOW(), updated_at = NOW()
WHERE id = @id AND status IN ('queued', 'scheduled') AND NOT dry_run
  AND policy_snapshot ->> 'source' = 'policy' AND validation_run_id IS NULL AND approved_by_user_id IS NULL;

-- name: CloseWindowForPatchRuns :many
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.arg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE patch_runs.status IN ('queued', 'scheduled', 'pending_validation', 'pending_approval')
  AND patch_runs.dispatch_deadline IS NOT NULL AND patch_runs.dispatch_deadline < LOCALTIMESTAMP
RETURNING id, host_id, COALESCE(policy_name, '')::text AS policy_name,
          (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- name: MarkPatchRunsTimedOut :many
-- Stall sweep. The predicate is deliberately "no activity since", NOT "started
-- before": every progress chunk the agent streams bumps updated_at (see
-- UpdatePatchRunProgress), so a long-but-healthy run (dist-upgrade on slow
-- disk routinely exceeds 30 minutes) keeps refreshing its own liveness while a
-- genuinely wedged run does not. Using elapsed-since-start here would mark
-- every long run timed_out while it was still working and discard the real
-- outcome the agent later reports.
UPDATE patch_runs
SET status = 'timed_out', error_message = sqlc.narg('error_message'), completed_at = NOW(), updated_at = NOW(), agent_end_pending = true
WHERE patch_runs.status = 'running' AND patch_runs.phase IS DISTINCT FROM 'pre'
  AND patch_runs.updated_at < sqlc.arg('stale_before')
RETURNING id, host_id, (SELECT COALESCE(NULLIF(h.friendly_name, ''), h.hostname, '') FROM hosts h WHERE h.id = patch_runs.host_id)::text AS host_name;

-- name: MarkPatchRunsAgentDisconnected :execrows
UPDATE patch_runs
SET status = 'agent_disconnected', error_message = $1, completed_at = NOW(), updated_at = NOW(), agent_end_pending = true
WHERE host_id = $2 AND status = 'running' AND phase IS DISTINCT FROM 'pre';

-- name: CreatePatchBatch :exec
INSERT INTO patch_batches (id, created_by_user_id, max_concurrent, stagger_seconds, reserved_slots, created_at)
VALUES ($1, $2, $3, $4, $5, NOW());

-- name: ReservePatchBatchSlots :one
-- One statement, so parallel appends get distinct stagger offsets; returns the first reserved offset.
UPDATE patch_batches SET reserved_slots = reserved_slots + sqlc.arg('count')::int
WHERE id = sqlc.arg('id')
RETURNING (reserved_slots - sqlc.arg('count')::int)::int AS first_slot;

-- name: PatchBatchHasOpenWork :one
SELECT NOT EXISTS (SELECT 1 FROM patch_runs a WHERE a.batch_id = sqlc.arg('batch_id'))
    OR EXISTS (SELECT 1 FROM patch_runs o WHERE o.batch_id = sqlc.arg('batch_id')
        AND o.status IN ('scheduled', 'queued', 'pending_validation', 'running', 'pending_approval', 'validated', 'approved'))
    OR EXISTS (SELECT 1 FROM host_reboots r JOIN patch_runs pr ON pr.id = r.patch_run_id
        WHERE pr.batch_id = sqlc.arg('batch_id') AND r.status IN ('queued', 'sent', 'rebooting'))
    OR EXISTS (SELECT 1 FROM patch_runs v WHERE v.batch_id = sqlc.arg('batch_id') AND v.status = 'completed'
        AND NOT v.dry_run AND v.reboot_policy = 'if_required' AND v.reboot_required IS NULL);

-- name: LockPatchBatch :one
SELECT max_concurrent FROM patch_batches WHERE id = $1 FOR UPDATE;

-- name: CountBatchDisruptions :one
-- Running runs, batch hosts restarting from a post-patch reboot, and runs that just completed and whose
-- reboot row is not written yet, so a sibling cannot take the slot in between.
SELECT ((SELECT COUNT(*) FROM patch_runs pr WHERE pr.batch_id = sqlc.arg('batch_id') AND pr.status = 'running')
     + (SELECT COUNT(DISTINCT r.host_id) FROM host_reboots r JOIN patch_runs pr ON pr.id = r.patch_run_id
        WHERE pr.batch_id = sqlc.arg('batch_id') AND r.status IN ('queued', 'sent', 'rebooting'))
     + (SELECT COUNT(*) FROM patch_runs pr
        WHERE pr.batch_id = sqlc.arg('batch_id') AND pr.status = 'completed' AND NOT pr.dry_run
          AND (pr.reboot_policy = 'always' OR (pr.reboot_policy = 'if_required' AND pr.reboot_required IS NOT FALSE))
          AND pr.completed_at > NOW() - INTERVAL '10 minutes'
          AND NOT EXISTS (SELECT 1 FROM host_reboots r WHERE r.patch_run_id = pr.id)))::int AS disruptions;

-- name: UndoPatchRunDispatch :execrows
UPDATE patch_runs SET status = $2, updated_at = NOW()
WHERE id = $1 AND status = 'running' AND started_at IS NULL;

-- name: GetPatchBatch :one
SELECT * FROM patch_batches WHERE id = $1;

-- name: GetApprovedExecutionRunID :one
SELECT id FROM patch_runs WHERE validation_run_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: DeclinePatchRun :one
-- The status guard is the concurrency control: an approval or a second decline racing this one updates no row.
WITH prev AS (SELECT p.status AS previous_status FROM patch_runs p WHERE p.id = sqlc.arg('id') FOR UPDATE)
UPDATE patch_runs SET status = 'declined', declined_by_user_id = sqlc.narg('declined_by_user_id'), declined_at = NOW(),
    decline_reason = sqlc.arg('decline_reason'), completed_at = NOW(), updated_at = NOW()
FROM prev
WHERE patch_runs.id = sqlc.arg('id') AND patch_runs.status IN ('pending_approval', 'validated', 'pending_validation')
RETURNING prev.previous_status::text AS previous_status,
    COALESCE((SELECT u.username FROM users u WHERE u.id = patch_runs.declined_by_user_id), '')::text AS declined_by_username;

-- name: GetActivePatchRunForHost :one
SELECT id, status FROM patch_runs
WHERE host_id = $1 AND status IN ('queued', 'pending_validation', 'running')
ORDER BY created_at DESC
LIMIT 1;

-- Run writes lock the host before any run row, the order a host delete and its cascade lock them in.
-- name: LockHostForPatchRunWrite :one
SELECT id FROM hosts WHERE id = $1 FOR KEY SHARE;

-- name: LockPatchRunForRetry :one
SELECT retried_as_run_id, status FROM patch_runs WHERE id = $1 FOR NO KEY UPDATE;

-- name: ReleasePatchRunRetry :execrows
UPDATE patch_runs SET retried_as_run_id = NULL, updated_at = NOW()
WHERE id = sqlc.arg('id') AND retried_as_run_id = sqlc.arg('retried_as_run_id');

-- Keep the status list in step with store.IsRetryableRunStatus.
-- name: ClaimPatchRunRetry :execrows
UPDATE patch_runs SET retried_as_run_id = sqlc.arg('retried_as_run_id'), updated_at = NOW()
WHERE id = sqlc.arg('id') AND retried_as_run_id IS NULL
  AND status IN ('failed', 'timed_out', 'agent_disconnected', 'cancelled');

-- name: ListUpcomingRunsForHost :many
SELECT id, status, scheduled_at, dispatch_deadline FROM patch_runs
WHERE host_id = @host_id AND status IN ('pending_approval', 'validated', 'pending_validation', 'queued', 'scheduled')
ORDER BY scheduled_at NULLS FIRST, created_at, id LIMIT 100;
