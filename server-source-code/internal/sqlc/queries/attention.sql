-- name: CountAttentionHosts :one
WITH security AS (
    SELECT hp.host_id, COUNT(*)::int AS updates
    FROM host_packages hp
    WHERE hp.needs_update = true AND hp.is_security_update = true
      AND (sqlc.arg('group_id')::text = '' OR hp.host_id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
    GROUP BY hp.host_id
),
down AS (
    SELECT DISTINCT a.metadata ->> 'host_id' AS host_id
    FROM alerts a
    WHERE sqlc.arg('include_alerts')::boolean
      AND a.type = 'host_down'
      AND a.is_active = true
      AND a.resolved_at IS NULL
      AND a.metadata ->> 'host_id' IS NOT NULL
      AND NOT EXISTS (
          SELECT 1 FROM alert_history ah
          WHERE ah.alert_id = a.id
            AND ah.user_id IS NOT NULL
            AND LOWER(ah.action) IN ('acknowledged', 'investigating', 'escalated', 'silenced', 'done', 'resolved')
      )
)
SELECT
    (SELECT COUNT(*) FROM hosts h WHERE (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text)))::int AS total_hosts,
    (SELECT COUNT(*) FROM hosts h
        WHERE h.status = 'active'
          AND (h.last_update < sqlc.arg('stale_before')::timestamp OR h.id IN (SELECT host_id FROM down))
          AND NOT (h.api_id = ANY(sqlc.arg('connected_api_ids')::text[]))
          AND (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
    )::int AS offline_hosts,
    (SELECT COUNT(*) FROM hosts h WHERE h.needs_reboot = true AND (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text)))::int AS reboot_hosts,
    (SELECT COUNT(*) FROM hosts h WHERE (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text)) AND EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = h.id AND hp.needs_update = true
    ))::int AS hosts_needing_updates,
    (SELECT COUNT(*) FROM hosts h WHERE (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text)) AND NOT EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = h.id
    ))::int AS hosts_awaiting_data,
    (SELECT COUNT(*) FROM security)::int AS security_hosts,
    (SELECT COALESCE(SUM(updates), 0) FROM security)::int AS security_updates;

-- name: ListAttentionOfflineHosts :many
WITH down AS (
    SELECT DISTINCT a.metadata ->> 'host_id' AS host_id
    FROM alerts a
    WHERE sqlc.arg('include_alerts')::boolean
      AND a.type = 'host_down'
      AND a.is_active = true
      AND a.resolved_at IS NULL
      AND a.metadata ->> 'host_id' IS NOT NULL
      AND NOT EXISTS (
          SELECT 1 FROM alert_history ah
          WHERE ah.alert_id = a.id
            AND ah.user_id IS NOT NULL
            AND LOWER(ah.action) IN ('acknowledged', 'investigating', 'escalated', 'silenced', 'done', 'resolved')
      )
)
SELECT h.id, h.friendly_name, h.hostname, h.last_update,
       (d.host_id IS NOT NULL)::boolean AS down_alert
FROM hosts h
LEFT JOIN down d ON d.host_id = h.id
WHERE h.status = 'active'
  AND (h.last_update < sqlc.arg('stale_before')::timestamp OR d.host_id IS NOT NULL)
  AND NOT (h.api_id = ANY(sqlc.arg('connected_api_ids')::text[]))
  AND (sqlc.arg('group_id')::text = '' OR h.id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
ORDER BY (d.host_id IS NOT NULL) DESC, h.last_update DESC, h.id
LIMIT sqlc.arg('row_limit');

-- name: ListAttentionSecurityHosts :many
SELECT h.id, h.friendly_name, h.hostname, s.security_count
FROM (
    SELECT hp.host_id, COUNT(*)::int AS security_count
    FROM host_packages hp
    WHERE hp.needs_update = true AND hp.is_security_update = true
      AND (sqlc.arg('group_id')::text = '' OR hp.host_id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
    GROUP BY hp.host_id
    ORDER BY security_count DESC, hp.host_id
    LIMIT sqlc.arg('row_limit')
) s
JOIN hosts h ON h.id = s.host_id
ORDER BY s.security_count DESC, h.id;

-- name: ListAttentionRebootHosts :many
SELECT id, friendly_name, hostname, reboot_reason
FROM hosts
WHERE needs_reboot = true
  AND (sqlc.arg('group_id')::text = '' OR id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
ORDER BY last_update DESC, id
LIMIT sqlc.arg('row_limit');

-- name: CountAttentionRuns :one
SELECT
    COUNT(*) FILTER (
        WHERE r.status = 'pending_approval'
          AND (r.dispatch_deadline IS NULL OR r.dispatch_deadline > sqlc.arg('now')::timestamp)
    )::int AS pending_approval,
    COUNT(*) FILTER (
        WHERE r.status IN ('failed', 'timed_out', 'agent_disconnected')
          AND COALESCE(r.completed_at, r.updated_at) >= sqlc.arg('failed_since')::timestamp
          AND NOT EXISTS (
              SELECT 1 FROM patch_runs later
              WHERE later.host_id = r.host_id AND later.status = 'completed' AND NOT later.dry_run
                AND later.created_at > r.created_at
          )
    )::int AS failed_recent
FROM patch_runs r
WHERE r.status IN ('pending_approval', 'failed', 'timed_out', 'agent_disconnected')
  AND (sqlc.arg('group_id')::text = '' OR r.host_id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text));

-- name: ListAttentionPendingApprovalRuns :many
SELECT r.id, r.host_id, h.friendly_name, h.hostname, r.created_at,
       r.triggered_by_user_id, r.requested_by_user_id_snapshot,
       COALESCE(u.username, r.requested_by_username_snapshot, '')::text AS requested_by_username,
       r.approval_required_by_policy
FROM patch_runs r
JOIN hosts h ON h.id = r.host_id
LEFT JOIN users u ON u.id = r.triggered_by_user_id
WHERE r.status = 'pending_approval'
  AND (r.dispatch_deadline IS NULL OR r.dispatch_deadline > sqlc.arg('now')::timestamp)
  AND (sqlc.arg('group_id')::text = '' OR r.host_id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
ORDER BY r.created_at DESC, r.id
LIMIT sqlc.arg('row_limit');

-- name: ListAttentionFailedRuns :many
SELECT r.id, r.host_id, h.friendly_name, h.hostname, r.status, r.dry_run,
       COALESCE(r.completed_at, r.updated_at)::timestamp AS finished_at
FROM patch_runs r
JOIN hosts h ON h.id = r.host_id
WHERE r.status IN ('failed', 'timed_out', 'agent_disconnected')
  AND COALESCE(r.completed_at, r.updated_at) >= sqlc.arg('failed_since')::timestamp
  AND NOT EXISTS (
      SELECT 1 FROM patch_runs later
      WHERE later.host_id = r.host_id AND later.status = 'completed' AND NOT later.dry_run
        AND later.created_at > r.created_at
  )
  AND (sqlc.arg('group_id')::text = '' OR r.host_id IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
ORDER BY COALESCE(r.completed_at, r.updated_at) DESC, r.id
LIMIT sqlc.arg('row_limit');

-- name: CountUnacknowledgedAlerts :one
SELECT
    COUNT(*)::int AS unacknowledged,
    COUNT(*) FILTER (WHERE LOWER(a.severity) = 'critical')::int AS critical,
    COUNT(*) FILTER (WHERE LOWER(a.severity) = 'error')::int AS error
FROM alerts a
WHERE a.is_active = true
  AND a.resolved_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM alert_history ah
      WHERE ah.alert_id = a.id
        AND ah.user_id IS NOT NULL
        AND LOWER(ah.action) IN ('acknowledged', 'investigating', 'escalated', 'silenced', 'done', 'resolved')
  )
  AND (sqlc.arg('group_id')::text = '' OR (a.metadata ->> 'host_id') IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text));

-- name: ListAttentionUnacknowledgedAlerts :many
SELECT a.id, a.type, LOWER(a.severity)::text AS severity, a.title, a.created_at,
       COALESCE(a.metadata ->> 'host_id', '')::text AS host_id
FROM alerts a
WHERE a.is_active = true
  AND a.resolved_at IS NULL
  AND LOWER(a.severity) IN ('critical', 'error')
  AND NOT EXISTS (
      SELECT 1 FROM alert_history ah
      WHERE ah.alert_id = a.id
        AND ah.user_id IS NOT NULL
        AND LOWER(ah.action) IN ('acknowledged', 'investigating', 'escalated', 'silenced', 'done', 'resolved')
  )
  AND (sqlc.arg('group_id')::text = '' OR (a.metadata ->> 'host_id') IN (SELECT g.host_id FROM host_group_memberships g WHERE g.host_group_id = sqlc.arg('group_id')::text))
ORDER BY CASE LOWER(a.severity) WHEN 'critical' THEN 2 ELSE 1 END DESC, a.created_at DESC, a.id
LIMIT sqlc.arg('row_limit');
