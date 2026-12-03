-- name: CountAttentionHosts :one
SELECT
    COUNT(*)::int AS total_hosts,
    COUNT(*) FILTER (
        WHERE status = 'active'
          AND last_update < sqlc.arg('stale_before')::timestamp
          AND NOT (api_id = ANY(sqlc.arg('connected_api_ids')::text[]))
    )::int AS offline_hosts,
    COUNT(*) FILTER (WHERE needs_reboot = true)::int AS reboot_hosts,
    COUNT(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id AND hp.needs_update = true
    ))::int AS hosts_needing_updates,
    COUNT(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id AND hp.needs_update = true AND hp.is_security_update = true
    ))::int AS security_hosts,
    COUNT(*) FILTER (WHERE NOT EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id
    ))::int AS hosts_awaiting_data
FROM hosts;

-- name: CountAttentionSecurityUpdates :one
SELECT COUNT(*)::int FROM host_packages WHERE needs_update = true AND is_security_update = true;

-- name: ListAttentionOfflineHosts :many
SELECT id, friendly_name, hostname, last_update
FROM hosts
WHERE status = 'active'
  AND (
      last_update < sqlc.arg('stale_before')::timestamp
      OR id = ANY(sqlc.arg('down_host_ids')::text[])
  )
  AND NOT (api_id = ANY(sqlc.arg('connected_api_ids')::text[]))
ORDER BY last_update ASC, id
LIMIT sqlc.arg('row_limit');

-- name: ListAttentionSecurityHosts :many
SELECT h.id, h.friendly_name, h.hostname, s.security_count
FROM (
    SELECT hp.host_id, COUNT(*)::int AS security_count
    FROM host_packages hp
    WHERE hp.needs_update = true AND hp.is_security_update = true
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
ORDER BY last_update DESC, id
LIMIT sqlc.arg('row_limit');

-- name: CountAttentionRuns :one
SELECT
    COUNT(*) FILTER (WHERE r.status = 'pending_approval')::int AS pending_approval,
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
WHERE r.status IN ('pending_approval', 'failed', 'timed_out', 'agent_disconnected');

-- name: ListAttentionPendingApprovalRuns :many
SELECT r.id, r.host_id, h.friendly_name, h.hostname, r.created_at,
       r.triggered_by_user_id, r.requested_by_user_id_snapshot,
       COALESCE(u.username, r.requested_by_username_snapshot, '')::text AS requested_by_username,
       r.approval_required_by_policy
FROM patch_runs r
JOIN hosts h ON h.id = r.host_id
LEFT JOIN users u ON u.id = r.triggered_by_user_id
WHERE r.status = 'pending_approval'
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
ORDER BY COALESCE(r.completed_at, r.updated_at) DESC, r.id
LIMIT sqlc.arg('row_limit');

-- name: CountUnacknowledgedAlerts :one
SELECT
    COUNT(*)::int AS unacknowledged,
    COUNT(*) FILTER (WHERE LOWER(a.severity) = 'critical')::int AS critical,
    COUNT(*) FILTER (WHERE LOWER(a.severity) = 'error')::int AS error
FROM alerts a
LEFT JOIN LATERAL (
    SELECT ah.action
    FROM alert_history ah
    WHERE ah.alert_id = a.id
    ORDER BY ah.created_at DESC
    LIMIT 1
) h ON TRUE
WHERE a.is_active = true
  AND a.resolved_at IS NULL
  AND (h.action IS NULL OR LOWER(h.action) IN ('created', 'updated'));

-- name: ListAttentionUnacknowledgedAlerts :many
SELECT a.id, a.type, LOWER(a.severity)::text AS severity, a.title, a.created_at,
       COALESCE(a.metadata ->> 'host_id', '')::text AS host_id
FROM alerts a
LEFT JOIN LATERAL (
    SELECT ah.action
    FROM alert_history ah
    WHERE ah.alert_id = a.id
    ORDER BY ah.created_at DESC
    LIMIT 1
) h ON TRUE
WHERE a.is_active = true
  AND a.resolved_at IS NULL
  AND LOWER(a.severity) IN ('critical', 'error')
  AND (h.action IS NULL OR LOWER(h.action) IN ('created', 'updated'))
ORDER BY CASE LOWER(a.severity) WHEN 'critical' THEN 2 ELSE 1 END DESC, a.created_at DESC, a.id
LIMIT sqlc.arg('row_limit');
