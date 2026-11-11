-- name: CreateHostReboot :one
INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, requested_by_user_id, delay_seconds, scheduled_at, boot_time_before, error_message, completed_at, created_at, updated_at)
VALUES (
    sqlc.arg('id'), sqlc.arg('host_id'), sqlc.arg('status'), sqlc.arg('source'), sqlc.narg('patch_run_id'),
    sqlc.narg('requested_by_user_id'), sqlc.arg('delay_seconds'), sqlc.narg('scheduled_at'), sqlc.narg('boot_time_before'),
    sqlc.narg('error_message'), CASE WHEN sqlc.arg('status')::text IN ('queued', 'sent', 'rebooting') THEN NULL ELSE NOW() END,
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

-- name: MarkHostRebootSent :execrows
UPDATE host_reboots
SET status = 'sent', sent_at = NOW(), boot_time_before = COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time_before), updated_at = NOW()
WHERE id = sqlc.arg('id') AND status = 'queued';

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

-- name: CompleteHostRebootsAfterBoot :many
-- 60s absorbs boot time jitter. A failure or cancel reported after rebooting, then a boot soon after, means the restart happened.
UPDATE host_reboots
SET status = 'completed', boot_time_after = sqlc.arg('boot_time')::timestamptz, error_message = NULL, completed_at = NOW(), updated_at = NOW()
WHERE host_id = sqlc.arg('host_id')
  AND (status IN ('sent', 'rebooting')
       OR (status IN ('failed', 'cancelled') AND rebooting_at IS NOT NULL
           AND sqlc.arg('boot_time')::timestamptz > rebooting_at - INTERVAL '2 minutes'
           AND sqlc.arg('boot_time')::timestamptz < completed_at + make_interval(secs => delay_seconds) + INTERVAL '5 minutes'))
  AND boot_time_before IS NOT NULL
  AND sqlc.arg('boot_time')::timestamptz - boot_time_before > INTERVAL '60 seconds'
RETURNING id, source, patch_run_id;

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

-- name: LockHostForDisruption :exec
SELECT pg_advisory_xact_lock(hashtextextended('patchmon.disrupt:' || sqlc.arg('host_id')::text, 0));
