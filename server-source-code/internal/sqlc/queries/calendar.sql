-- name: LockCalendarFeedsForUser :exec
SELECT pg_advisory_xact_lock(hashtextextended('patchmon.calendar-feeds:' || @user_id::text, 0));

-- name: LockCalendarFeedAccess :one
SELECT u.id FROM users u JOIN role_permissions p ON p.role = u.role
WHERE u.id = @user_id AND u.is_active AND p.can_view_calendar AND p.can_subscribe_calendar
FOR SHARE OF u, p;

-- name: LockUserForRevocation :exec
SELECT id FROM users WHERE id = @user_id FOR NO KEY UPDATE;

-- name: LockCalendarFeedSession :one
SELECT id FROM user_sessions
WHERE id = @session_id AND user_id = @user_id AND NOT is_revoked AND expires_at > now()
FOR SHARE;

-- name: CreateCalendarFeed :one
INSERT INTO calendar_feeds (id, user_id, name, secret_hash, filter, detail_level)
SELECT @id::TEXT, @user_id::TEXT, @name::TEXT, @secret_hash::BYTEA, @filter::JSONB, @detail_level::TEXT
WHERE (SELECT COUNT(*) FROM calendar_feeds cf WHERE cf.user_id = @user_id::TEXT) < @max_feeds::INT
RETURNING id, user_id, name, filter, detail_level, created_at, updated_at, last_fetched_at, fetch_count, last_user_agent;

-- name: ListCalendarFeedsByUser :many
SELECT id, user_id, name, filter, detail_level, created_at, updated_at, last_fetched_at, fetch_count, last_user_agent
FROM calendar_feeds
WHERE user_id = $1
ORDER BY created_at, id;

-- name: ListAllCalendarFeeds :many
SELECT f.id, f.user_id, u.username, u.role, f.name, f.filter, f.detail_level, f.created_at, f.updated_at, f.last_fetched_at, f.fetch_count, f.last_user_agent
FROM calendar_feeds f
JOIN users u ON u.id = f.user_id
ORDER BY u.username, f.created_at, f.id;

-- name: GetCalendarFeedForAuth :one
SELECT id, user_id, name, secret_hash, filter, detail_level
FROM calendar_feeds
WHERE id = $1;

-- name: GetCalendarFeedOwned :one
SELECT id, user_id, name, filter, detail_level, created_at, updated_at, last_fetched_at, fetch_count, last_user_agent
FROM calendar_feeds
WHERE id = @id AND user_id = @user_id;

-- name: UpdateCalendarFeed :one
UPDATE calendar_feeds
SET name = @name, filter = @filter, detail_level = @detail_level, updated_at = CURRENT_TIMESTAMP
WHERE id = @id AND user_id = @user_id
RETURNING id, user_id, name, filter, detail_level, created_at, updated_at, last_fetched_at, fetch_count, last_user_agent;

-- name: RegenerateCalendarFeedSecret :execrows
UPDATE calendar_feeds
SET secret_hash = @secret_hash, updated_at = CURRENT_TIMESTAMP
WHERE id = @id AND user_id = @user_id;

-- name: RevokeCalendarFeedsForUser :execrows
WITH gone AS (
    DELETE FROM calendar_feeds WHERE user_id = @user_id::TEXT RETURNING id, user_id
)
INSERT INTO audit_logs (event, user_id, target_user_id, ip_address, details, success)
SELECT 'calendar_feed_deleted', NULLIF(@actor_id::TEXT, ''), gone.user_id, NULLIF(@ip_address::TEXT, ''),
       json_build_object('feed_id', gone.id, 'reason', 'access_revoked', 'op', @op::TEXT)::TEXT, true
FROM gone;

-- name: DeleteCalendarFeedOwned :execrows
DELETE FROM calendar_feeds WHERE id = @id AND user_id = @user_id;

-- name: LockCalendarFeedOwner :one
SELECT f.user_id, u.role FROM calendar_feeds f JOIN users u ON u.id = f.user_id WHERE f.id = $1 FOR SHARE OF u;

-- name: LockCalendarFeedOwnerRole :many
SELECT role FROM role_permissions WHERE role = $1 FOR SHARE;

-- name: TouchCalendarFeed :exec
UPDATE calendar_feeds
SET last_fetched_at = CURRENT_TIMESTAMP, fetch_count = fetch_count + 1, last_user_agent = @user_agent
WHERE id = @id;

-- name: CalendarPatchRunGroups :many
WITH runs AS (
    SELECT pr.id, pr.host_id, pr.batch_id, pr.status, pr.completed_at, pr.updated_at, pr.error_message,
           COALESCE(pr.started_at, pr.scheduled_at, pr.created_at) AS start_at,
           COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id, '') AS run_policy_id,
           COALESCE(NULLIF(pr.policy_name, ''), pr.policy_snapshot ->> 'name', '') AS run_policy_name,
           COALESCE(pr.policy_snapshot ->> 'rollout_id', '') AS run_rollout_id
    FROM patch_runs pr
    WHERE NOT pr.dry_run
      AND pr.created_at >= @lookback_at
      AND COALESCE(pr.started_at, pr.scheduled_at, pr.created_at) < @to_at
      AND COALESCE(pr.completed_at, pr.started_at, pr.scheduled_at, pr.created_at) >= @from_at
      AND (sqlc.narg(policy_ids)::TEXT[] IS NULL
           OR COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id) = ANY(sqlc.narg(policy_ids)::TEXT[]))
      AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
           SELECT 1 FROM host_group_memberships m
           WHERE m.host_id = pr.host_id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])))
)
SELECT COALESCE(r.batch_id, r.id)::TEXT AS group_id,
       MIN(r.id)::TEXT AS first_run_id,
       COUNT(*)::INT AS host_count,
       COUNT(*) FILTER (WHERE r.completed_at IS NULL)::INT AS open_count,
       MIN(r.start_at)::TIMESTAMP AS start_at,
       MAX(r.completed_at)::TIMESTAMP AS completed_at,
       MAX(r.updated_at)::TIMESTAMP AS updated_at,
       array_agg(DISTINCT r.status)::TEXT[] AS statuses,
       MAX(r.run_policy_id)::TEXT AS policy_id,
       MAX(r.run_policy_name)::TEXT AS policy_name,
       MAX(r.run_rollout_id)::TEXT AS rollout_id,
       COALESCE(MAX(r.error_message), '')::TEXT AS error_message,
       (array_agg(r.host_id ORDER BY r.host_id))[1:50]::TEXT[] AS host_ids,
       (array_agg(COALESCE(NULLIF(h.friendly_name, ''), h.hostname, r.host_id) ORDER BY r.host_id))[1:50]::TEXT[] AS host_names,
       COALESCE((SELECT array_agg(DISTINCT m.host_group_id) FROM host_group_memberships m
                 WHERE m.host_id = ANY(array_agg(r.host_id))), '{}')::TEXT[] AS group_ids
FROM runs r
JOIN hosts h ON h.id = r.host_id
GROUP BY COALESCE(r.batch_id, r.id)
ORDER BY (MIN(r.start_at) < @now_at::TIMESTAMP), CASE WHEN MIN(r.start_at) >= @now_at::TIMESTAMP THEN MIN(r.start_at) END, MIN(r.start_at) DESC
LIMIT @max_rows::INT;

-- name: CalendarApprovalDeadlineGroups :many
WITH runs AS (
    SELECT pr.id, pr.host_id, pr.batch_id, pr.status, pr.dispatch_deadline, pr.updated_at,
           COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id, '') AS run_policy_id,
           COALESCE(NULLIF(pr.policy_name, ''), pr.policy_snapshot ->> 'name', '') AS run_policy_name
    FROM patch_runs pr
    WHERE NOT pr.dry_run
      AND pr.dispatch_deadline IS NOT NULL
      AND pr.dispatch_deadline >= @from_at AND pr.dispatch_deadline < @to_at
      AND pr.status IN ('pending_validation', 'validated', 'pending_approval')
      AND (sqlc.narg(policy_ids)::TEXT[] IS NULL
           OR COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id) = ANY(sqlc.narg(policy_ids)::TEXT[]))
      AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
           SELECT 1 FROM host_group_memberships m
           WHERE m.host_id = pr.host_id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])))
)
SELECT COALESCE(r.batch_id, r.id)::TEXT AS group_id,
       MIN(r.id)::TEXT AS first_run_id,
       COUNT(*)::INT AS host_count,
       MIN(r.dispatch_deadline)::TIMESTAMP AS deadline_at,
       MAX(r.updated_at)::TIMESTAMP AS updated_at,
       MAX(r.run_policy_id)::TEXT AS policy_id,
       MAX(r.run_policy_name)::TEXT AS policy_name,
       (array_agg(r.host_id ORDER BY r.host_id))[1:50]::TEXT[] AS host_ids,
       (array_agg(COALESCE(NULLIF(h.friendly_name, ''), h.hostname, r.host_id) ORDER BY r.host_id))[1:50]::TEXT[] AS host_names,
       COALESCE((SELECT array_agg(DISTINCT m.host_group_id) FROM host_group_memberships m
                 WHERE m.host_id = ANY(array_agg(r.host_id))), '{}')::TEXT[] AS group_ids
FROM runs r
JOIN hosts h ON h.id = r.host_id
GROUP BY COALESCE(r.batch_id, r.id)
ORDER BY (MIN(r.dispatch_deadline) < @now_at::TIMESTAMP), CASE WHEN MIN(r.dispatch_deadline) >= @now_at::TIMESTAMP THEN MIN(r.dispatch_deadline) END, MIN(r.dispatch_deadline) DESC
LIMIT @max_rows::INT;

-- name: CalendarRebootGroups :many
WITH reboots AS (
    SELECT hr.id, hr.host_id, hr.status, hr.completed_at, hr.updated_at, hr.error_message,
           COALESCE(hr.scheduled_at, hr.sent_at, hr.created_at) AS start_at,
           COALESCE(pr.batch_id, hr.id) AS grp,
           COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id, '') AS run_policy_id,
           COALESCE(NULLIF(pr.policy_name, ''), pr.policy_snapshot ->> 'name', '') AS run_policy_name,
           COALESCE(hr.patch_run_id, '') AS patch_run_id
    FROM host_reboots hr
    LEFT JOIN patch_runs pr ON pr.id = hr.patch_run_id
    WHERE hr.created_at >= @lookback_at
      AND COALESCE(hr.scheduled_at, hr.sent_at, hr.created_at) < @to_at
      AND COALESCE(hr.completed_at, hr.scheduled_at, hr.sent_at, hr.created_at) >= @from_at
      AND (sqlc.narg(policy_ids)::TEXT[] IS NULL
           OR COALESCE(pr.policy_snapshot ->> 'policy_id', pr.policy_id) = ANY(sqlc.narg(policy_ids)::TEXT[]))
      AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
           SELECT 1 FROM host_group_memberships m
           WHERE m.host_id = hr.host_id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])))
)
SELECT r.grp::TEXT AS group_id,
       MIN(r.id)::TEXT AS first_reboot_id,
       MIN(r.patch_run_id)::TEXT AS patch_run_id,
       COUNT(*)::INT AS host_count,
       COUNT(*) FILTER (WHERE r.status IN ('queued', 'sent', 'rebooting'))::INT AS open_count,
       MIN(r.start_at)::TIMESTAMP AS start_at,
       MAX(r.completed_at)::TIMESTAMP AS completed_at,
       MAX(r.updated_at)::TIMESTAMP AS updated_at,
       array_agg(DISTINCT r.status)::TEXT[] AS statuses,
       MAX(r.run_policy_id)::TEXT AS policy_id,
       MAX(r.run_policy_name)::TEXT AS policy_name,
       COALESCE(MAX(r.error_message), '')::TEXT AS error_message,
       (array_agg(r.host_id ORDER BY r.host_id))[1:50]::TEXT[] AS host_ids,
       (array_agg(COALESCE(NULLIF(h.friendly_name, ''), h.hostname, r.host_id) ORDER BY r.host_id))[1:50]::TEXT[] AS host_names,
       COALESCE((SELECT array_agg(DISTINCT m.host_group_id) FROM host_group_memberships m
                 WHERE m.host_id = ANY(array_agg(r.host_id))), '{}')::TEXT[] AS group_ids
FROM reboots r
JOIN hosts h ON h.id = r.host_id
GROUP BY r.grp
ORDER BY (MIN(r.start_at) < @now_at::TIMESTAMP), CASE WHEN MIN(r.start_at) >= @now_at::TIMESTAMP THEN MIN(r.start_at) END, MIN(r.start_at) DESC
LIMIT @max_rows::INT;

-- name: CalendarRolloutRings :many
SELECT r.id AS rollout_id,
       rh.ring_ordinal,
       COALESCE(r.policy_id, '')::TEXT AS policy_id,
       r.policy_name,
       r.status AS rollout_status,
       r.current_ring,
       r.created_at,
       r.updated_at,
       r.completed_at,
       r.ring_started_at,
       r.soak_until,
       COUNT(*)::INT AS host_count,
       COUNT(*) FILTER (WHERE rh.status = 'failed')::INT AS failed_count,
       COUNT(*) FILTER (WHERE rh.status IN ('pending', 'running'))::INT AS open_count,
       (SELECT MIN(e.created_at) FROM rollout_events e
        WHERE e.rollout_id = r.id AND e.event = 'ring_started' AND e.detail ->> 'ring' = rh.ring_ordinal::TEXT)::TIMESTAMP AS ring_started_event_at,
       (SELECT MAX(e.created_at) FROM rollout_events e
        WHERE e.rollout_id = r.id AND e.event = 'ring_passed' AND e.detail ->> 'ring' = rh.ring_ordinal::TEXT)::TIMESTAMP AS ring_passed_at,
       (array_agg(rh.host_id ORDER BY rh.host_id))[1:50]::TEXT[] AS host_ids,
       (array_agg(COALESCE(NULLIF(h.friendly_name, ''), h.hostname, rh.host_id) ORDER BY rh.host_id))[1:50]::TEXT[] AS host_names,
       COALESCE((SELECT array_agg(DISTINCT m.host_group_id) FROM host_group_memberships m
                 WHERE m.host_id = ANY(array_agg(rh.host_id))), '{}')::TEXT[] AS group_ids
FROM rollout_ring_hosts rh
JOIN rollouts r ON r.id = rh.rollout_id
JOIN hosts h ON h.id = rh.host_id
WHERE r.created_at < @to_at
  AND (r.completed_at IS NULL OR r.completed_at >= @from_at)
  AND (sqlc.narg(policy_ids)::TEXT[] IS NULL OR r.policy_id = ANY(sqlc.narg(policy_ids)::TEXT[]))
  AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
       SELECT 1 FROM host_group_memberships m
       WHERE m.host_id = rh.host_id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])))
GROUP BY r.id, rh.ring_ordinal
ORDER BY (r.created_at < @now_at::TIMESTAMP), CASE WHEN r.created_at >= @now_at::TIMESTAMP THEN r.created_at END, r.created_at DESC, r.id, rh.ring_ordinal
LIMIT @max_rows::INT;

-- name: CalendarScheduledReports :many
SELECT id, name, cron_expr, enabled, timezone, next_run_at, last_run_at, updated_at
FROM scheduled_reports
WHERE (enabled AND next_run_at IS NOT NULL AND next_run_at < @to_at)
   OR (last_run_at IS NOT NULL AND last_run_at >= @from_at AND last_run_at < @to_at)
ORDER BY name, id
LIMIT @max_rows::INT;

-- name: CalendarJobHistoryGroups :many
SELECT jh.queue_name,
       jh.job_name,
       date_trunc('hour', jh.created_at)::TIMESTAMP AS hour_at,
       COUNT(*)::INT AS job_count,
       COUNT(DISTINCT jh.host_id)::INT AS host_count,
       COUNT(*) FILTER (WHERE jh.status = 'failed')::INT AS failed_count,
       COUNT(*) FILTER (WHERE jh.completed_at IS NULL AND jh.status <> 'failed')::INT AS open_count,
       MIN(jh.created_at)::TIMESTAMP AS start_at,
       MAX(COALESCE(jh.completed_at, jh.updated_at))::TIMESTAMP AS end_at,
       (array_agg(DISTINCT jh.host_id) FILTER (WHERE jh.host_id IS NOT NULL))[1:50]::TEXT[] AS host_ids
FROM job_history jh
WHERE jh.created_at >= @from_at AND jh.created_at < @to_at
  AND (sqlc.narg(group_ids)::TEXT[] IS NULL OR EXISTS (
       SELECT 1 FROM host_group_memberships m
       WHERE m.host_id = jh.host_id AND m.host_group_id = ANY(sqlc.narg(group_ids)::TEXT[])))
GROUP BY jh.queue_name, jh.job_name, date_trunc('hour', jh.created_at)
ORDER BY (date_trunc('hour', jh.created_at) < @now_at::TIMESTAMP), CASE WHEN date_trunc('hour', jh.created_at) >= @now_at::TIMESTAMP THEN date_trunc('hour', jh.created_at) END, date_trunc('hour', jh.created_at) DESC, jh.job_name
LIMIT @max_rows::INT;

-- name: CalendarAlerts :many
SELECT id, type, severity, title, is_active, created_at, resolved_at, updated_at
FROM alerts
WHERE created_at >= @from_at AND created_at < @to_at
ORDER BY (created_at < @now_at::TIMESTAMP), CASE WHEN created_at >= @now_at::TIMESTAMP THEN created_at END, created_at DESC, id
LIMIT @max_rows::INT;

-- name: CalendarHostGroupMemberships :many
SELECT host_id, host_group_id FROM host_group_memberships;

-- name: CalendarHostNames :many
SELECT id, COALESCE(NULLIF(friendly_name, ''), hostname, id)::TEXT AS name
FROM hosts
WHERE id = ANY(@ids::TEXT[]);

-- name: CountCalendarFeedsForRole :one
SELECT COUNT(*)::INT AS feeds, COUNT(DISTINCT f.user_id)::INT AS users
FROM calendar_feeds f JOIN users u ON u.id = f.user_id WHERE u.role = $1;

-- name: CountCalendarFeedsForUser :one
SELECT COUNT(*)::INT FROM calendar_feeds WHERE user_id = $1;
