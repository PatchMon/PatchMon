-- name: ListAlertHistoryByAlertID :many
-- Metadata over 1 KB is left out but for the reason, which the pages show.
SELECT
    ah.id,
    ah.alert_id,
    ah.user_id,
    ah.action,
    (CASE WHEN ah.metadata IS NULL OR octet_length(ah.metadata::text) <= 1024 THEN ah.metadata ELSE jsonb_strip_nulls(jsonb_build_object('cut', true,
        'reason', left(ah.metadata->>'reason', 200), 'resolved_reason', left(ah.metadata->>'resolved_reason', 200))) END)::jsonb AS metadata,
    ah.created_at,
    u.id AS user_id_val,
    u.username,
    u.email,
    u.first_name,
    u.last_name
FROM alert_history ah
LEFT JOIN users u ON ah.user_id = u.id
WHERE ah.alert_id = $1
ORDER BY ah.created_at DESC, ah.id DESC
LIMIT sqlc.arg(row_limit) OFFSET sqlc.arg(row_offset);

-- name: CountAlertHistory :one
SELECT COUNT(*)::int FROM alert_history WHERE alert_id = $1;

-- name: InsertAlertHistory :one
INSERT INTO alert_history (id, alert_id, user_id, action, metadata, created_at)
VALUES ($1, $2, $3, $4, COALESCE($5, '{}'::jsonb), NOW())
RETURNING *;
