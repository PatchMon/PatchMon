-- name: CreateHostReboot :one
INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, requested_by_user_id, delay_seconds, scheduled_at, boot_time_before, error_message, reason, completed_at, api_credential_id, api_credential_name, created_at, updated_at)
VALUES (
    sqlc.arg('id'), sqlc.arg('host_id'), sqlc.arg('status'), sqlc.arg('source'), sqlc.narg('patch_run_id'),
    sqlc.narg('requested_by_user_id'), sqlc.arg('delay_seconds'), sqlc.narg('scheduled_at'), sqlc.narg('boot_time_before'),
    sqlc.narg('error_message'), sqlc.narg('reason'), CASE WHEN sqlc.arg('status')::text IN ('queued', 'sent', 'rebooting') THEN NULL ELSE NOW() END,
    COALESCE(sqlc.narg('api_credential_id')::text, (SELECT p.api_credential_id FROM patch_runs p WHERE p.id = sqlc.narg('patch_run_id'))),
    COALESCE(sqlc.narg('api_credential_name')::text, (SELECT p.api_credential_name FROM patch_runs p WHERE p.id = sqlc.narg('patch_run_id'))),
    NOW(), NOW()
)
RETURNING *;

-- name: GetHostReboot :one
SELECT * FROM host_reboots WHERE id = $1;

-- name: ListHostReboots :many
SELECT r.*, u.username AS requested_by_username
FROM host_reboots r
LEFT JOIN users u ON u.id = r.requested_by_user_id
WHERE r.host_id = $1
ORDER BY r.created_at DESC
LIMIT $2;

-- name: HostHasActiveReboot :one
SELECT EXISTS(SELECT 1 FROM host_reboots WHERE host_id = $1 AND status IN ('queued', 'sent', 'rebooting'));

-- name: GetQueuedHostRebootID :one
SELECT id FROM host_reboots WHERE host_id = $1 AND status = 'queued' AND (scheduled_at IS NULL OR scheduled_at <= NOW());

-- name: MarkHostRebootSent :execrows
UPDATE host_reboots
SET status = 'sent', sent_at = NOW(), boot_time_before = COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time_before), updated_at = NOW()
WHERE id = sqlc.arg('id') AND status = 'queued';

-- name: UndoHostRebootSent :execrows
UPDATE host_reboots
SET status = 'queued', sent_at = NULL, updated_at = NOW()
WHERE id = $1 AND status = 'sent';

-- name: MarkHostRebootRebooting :execrows
UPDATE host_reboots
SET status = 'rebooting', rebooting_at = NOW(), boot_time_before = COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time_before), updated_at = NOW()
WHERE id = sqlc.arg('id') AND host_id = sqlc.arg('host_id') AND status IN ('queued', 'sent');

-- name: EndHostReboot :execrows
UPDATE host_reboots
SET status = sqlc.arg('status'), error_message = sqlc.narg('error_message'), completed_at = NOW(), updated_at = NOW()
WHERE id = sqlc.arg('id') AND host_id = sqlc.arg('host_id') AND status IN ('queued', 'sent', 'rebooting');

-- name: CancelHostReboot :execrows
UPDATE host_reboots
SET status = 'cancelled', completed_at = NOW(), updated_at = NOW()
WHERE id = $1 AND status = 'queued';

-- name: CancelRebootOfClosedCredential :one
-- A reboot after a patch run follows that run.
WITH closed AS (
    SELECT r.id, CASE WHEN t.id IS NULL THEN 'deleted' ELSE 'disabled' END AS what
    FROM host_reboots r LEFT JOIN auto_enrollment_tokens t ON t.id = r.api_credential_id
    WHERE r.id = sqlc.arg('id') AND r.api_credential_id IS NOT NULL AND r.source = 'manual' AND r.status = 'queued' AND t.is_active IS NOT TRUE
    FOR UPDATE OF r
)
UPDATE host_reboots r SET status = 'cancelled', completed_at = NOW(), updated_at = NOW(),
    error_message = 'The API key "' || COALESCE(r.api_credential_name, '') || '" was ' || closed.what || ' before this reboot, so the host was not rebooted'
FROM closed
WHERE r.id = closed.id
RETURNING r.host_id, r.api_credential_id, r.api_credential_name, r.error_message;

-- name: CancelQueuedRebootsAskedForBy :exec
UPDATE host_reboots
SET status = 'cancelled', error_message = sqlc.arg('reason')::text, completed_at = NOW(), updated_at = NOW()
WHERE requested_by_user_id = sqlc.arg('user_id')::text AND source = 'manual' AND status = 'queued';

-- name: CompleteHostRebootsAfterBoot :many
-- Never cancelled rows: the agent reports cancelled only once the helper confirms the restart was stopped.
WITH target AS (
    SELECT r.id FROM host_reboots r
    WHERE r.host_id = sqlc.arg('host_id')
      AND r.boot_time_before IS NOT NULL
      AND sqlc.arg('boot_time')::timestamptz - r.boot_time_before > INTERVAL '60 seconds'
      AND (r.status IN ('sent', 'rebooting')
           OR (r.status = 'failed' AND r.rebooting_at IS NOT NULL
               AND sqlc.arg('boot_time')::timestamptz > r.rebooting_at - INTERVAL '2 minutes'
               AND sqlc.arg('boot_time')::timestamptz < r.rebooting_at + make_interval(secs => r.delay_seconds) + INTERVAL '5 minutes'
               AND NOT EXISTS (SELECT 1 FROM host_reboots o
                   WHERE o.host_id = r.host_id AND o.id <> r.id
                     AND (o.status IN ('sent', 'rebooting')
                          OR (o.status = 'completed' AND o.boot_time_after IS NOT NULL
                              AND ABS(EXTRACT(EPOCH FROM (o.boot_time_after - sqlc.arg('boot_time')::timestamptz))) < 60)))))
    ORDER BY (r.status IN ('sent', 'rebooting')) DESC, COALESCE(r.rebooting_at, r.sent_at, r.created_at) DESC
    LIMIT 1
    FOR UPDATE
)
UPDATE host_reboots
SET status = 'completed', boot_time_after = sqlc.arg('boot_time')::timestamptz, error_message = NULL, completed_at = NOW(), updated_at = NOW()
FROM target
WHERE host_reboots.id = target.id
RETURNING host_reboots.id, host_reboots.source, host_reboots.patch_run_id;

-- name: MarkHostRebootsTimedOut :many
UPDATE host_reboots
SET status = 'timed_out',
    error_message = CASE WHEN status = 'rebooting' THEN sqlc.arg('no_boot_message')::text ELSE sqlc.arg('not_received_message')::text END,
    completed_at = NOW(), updated_at = NOW()
WHERE (status IN ('sent', 'rebooting') AND sent_at + make_interval(secs => delay_seconds) < sqlc.arg('sent_before')::timestamp)
   OR (status = 'queued' AND COALESCE(scheduled_at, created_at) < sqlc.arg('due_before')::timestamp)
RETURNING id, host_id, error_message;

-- name: HostRebootInProgress :one
SELECT EXISTS(SELECT 1 FROM host_reboots WHERE host_id = $1 AND status IN ('sent', 'rebooting'));

-- name: HostRebootUnderWay :one
-- HostRebootInProgress, or a queued reboot that is due or follows a patch run and is about to be sent.
SELECT EXISTS(SELECT 1 FROM host_reboots WHERE host_id = $1 AND (status IN ('sent', 'rebooting')
    OR (status = 'queued' AND (source = 'patch_run' OR scheduled_at IS NULL OR scheduled_at <= NOW()))));

-- name: LockHostForDisruption :exec
SELECT pg_advisory_xact_lock(hashtextextended('patchmon.disrupt:' || sqlc.arg('host_id')::text, 0));

-- name: MarkHostRebootCancelRequested :exec
UPDATE host_reboots SET cancel_requested_at = clock_timestamp(), updated_at = NOW()
WHERE id = @id AND status IN ('sent', 'rebooting');
