-- name: GetAlertByID :one
SELECT
    a.id,
    a.type,
    a.severity,
    a.title,
    a.message,
    a.metadata,
    a.is_active,
    a.assigned_to_user_id,
    a.resolved_at,
    a.resolved_by_user_id,
    a.created_at,
    a.updated_at,
    u.id AS assigned_user_id,
    u.username AS assigned_username,
    u.email AS assigned_email,
    u.first_name AS assigned_first_name,
    u.last_name AS assigned_last_name
FROM alerts a
LEFT JOIN users u ON a.assigned_to_user_id = u.id
WHERE a.id = $1;

-- name: CreateAlert :one
INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, COALESCE($6::jsonb, '{}'::jsonb), COALESCE($7, true), NOW(), NOW())
RETURNING *;

-- name: UpdateAlertResolved :exec
UPDATE alerts
SET is_active = $2, resolved_at = $3, resolved_by_user_id = $4, updated_at = NOW()
WHERE id = $1;

-- name: UpdateAlertUnresolve :exec
UPDATE alerts
SET is_active = true, resolved_at = NULL, resolved_by_user_id = NULL, updated_at = NOW()
WHERE id = $1;

-- name: UpdateAlertAssignment :exec
UPDATE alerts
SET assigned_to_user_id = $2, is_active = true, resolved_at = NULL, resolved_by_user_id = NULL, updated_at = NOW()
WHERE id = $1;

-- name: UpdateAlertUnassign :exec
UPDATE alerts
SET assigned_to_user_id = NULL, updated_at = NOW()
WHERE id = $1;

-- name: UpdateAlert :exec
UPDATE alerts
SET updated_at = NOW()
WHERE id = $1;

-- name: DeleteAlert :exec
DELETE FROM alerts WHERE id = $1;

-- name: DeleteAlertsByIDs :exec
DELETE FROM alerts WHERE id = ANY($1::text[]);

-- name: GetAlertStatsBySeverity :many
SELECT severity, COUNT(*)::int AS count
FROM alerts
WHERE is_active = true AND resolved_at IS NULL
GROUP BY severity;

-- name: GetAlertsForCleanup :many
SELECT id, type, created_at
FROM alerts
WHERE type = $1
  AND created_at < $2
  AND is_active = false
  AND (NOT $3 OR resolved_at IS NOT NULL);

-- name: ListActiveAlertsByType :many
SELECT id, type, metadata, created_at FROM alerts WHERE type = $1 AND is_active = true;

-- name: GetAlertsToAutoResolve :many
SELECT id, type, created_at FROM alerts
WHERE type = $1 AND is_active = true AND created_at < $2;

-- name: ListAlertDays :many
-- New and resolved alerts for each of the last 30 days in a time zone.
WITH days AS (
    SELECT (NOW() AT TIME ZONE sqlc.arg('tz')::text)::date - n AS day FROM generate_series(0, 29) n
), created AS (
    SELECT ((created_at AT TIME ZONE 'UTC') AT TIME ZONE sqlc.arg('tz')::text)::date AS day, COUNT(*) AS total, COUNT(*) FILTER (WHERE severity = 'critical') AS critical,
        COUNT(*) FILTER (WHERE severity = 'error') AS error, COUNT(*) FILTER (WHERE severity = 'warning') AS warning, COUNT(*) FILTER (WHERE severity = 'informational') AS informational
    FROM alerts WHERE created_at >= (NOW() AT TIME ZONE 'UTC') - INTERVAL '32 days' GROUP BY 1
), resolved AS (
    SELECT ((resolved_at AT TIME ZONE 'UTC') AT TIME ZONE sqlc.arg('tz')::text)::date AS day, COUNT(*) AS total
    FROM alerts WHERE resolved_at >= (NOW() AT TIME ZONE 'UTC') - INTERVAL '32 days' GROUP BY 1
)
SELECT to_char(days.day, 'YYYY-MM-DD')::text AS day, COALESCE(created.total, 0)::int AS created, COALESCE(resolved.total, 0)::int AS resolved,
    COALESCE(created.critical, 0)::int AS critical, COALESCE(created.error, 0)::int AS error, COALESCE(created.warning, 0)::int AS warning,
    COALESCE(created.informational, 0)::int AS informational
FROM days LEFT JOIN created ON created.day = days.day LEFT JOIN resolved ON resolved.day = days.day
ORDER BY days.day;

-- name: CountAlertsByType :many
SELECT COALESCE(NULLIF(type, ''), 'unknown')::text AS type, COUNT(*)::int AS count FROM alerts GROUP BY 1 ORDER BY 2 DESC, 1;

-- name: CountOpenAlertsByAssignee :many
-- Open like the status filter of the list: no action, or one that does not end the alert. '' stands for nobody.
SELECT COALESCE(a.assigned_to_user_id, '')::text AS user_id, COUNT(*)::int AS count
FROM alerts a
LEFT JOIN LATERAL (SELECT ah.action FROM alert_history ah WHERE ah.alert_id = a.id ORDER BY ah.created_at DESC, ah.id DESC LIMIT 1) h ON TRUE
WHERE h.action IS NULL OR LOWER(h.action) NOT IN ('done', 'resolved')
GROUP BY 1 ORDER BY 2 DESC, 1;
