-- name: CountFleetHostsPerClient :many
-- Every client, also without hosts. A host in the groups of two clients counts for neither. The 30-day rule is the one of CountLicenseSeats.
WITH owner AS (
    SELECT m.host_id, MIN(g.client_id) AS client_id
    FROM msp_client_groups g JOIN host_group_memberships m ON m.host_group_id = g.host_group_id
    GROUP BY m.host_id HAVING COUNT(DISTINCT g.client_id) = 1
), counted AS (
    SELECT o.client_id, COUNT(*) AS hosts,
        COUNT(*) FILTER (WHERE (h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
            OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
            OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days') AS active_30d,
        COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update)) AS outdated,
        COUNT(*) FILTER (WHERE EXISTS (SELECT 1 FROM host_packages p WHERE p.host_id = h.id AND p.needs_update AND p.is_security_update)) AS security
    FROM owner o JOIN hosts h ON h.id = o.host_id
    GROUP BY o.client_id
)
SELECT c.id, c.name, COALESCE(n.hosts, 0)::int AS hosts, COALESCE(n.active_30d, 0)::int AS active_30d, COALESCE(n.outdated, 0)::int AS outdated, COALESCE(n.security, 0)::int AS security
FROM msp_clients c LEFT JOIN counted n ON n.client_id = c.id
ORDER BY LOWER(c.name), c.id
LIMIT sqlc.arg(most)::bigint;

-- name: CountFleetClients :one
SELECT COUNT(*)::int FROM msp_clients;

-- name: ListFleetClientRows :many
-- One row per client of every server. The home itself has no server_id, hosts of no single client have no name, and a server without rows is one row with its own name. A number of an own workspace that was never counted is -1.
WITH server AS (
    SELECT c.id AS server_id, c.name AS server, m.licence_owner AS licence, m.hosts_total AS hosts, m.hosts_active_30d AS active_30d, m.hosts_outdated AS outdated, m.hosts_security AS security, m.labels
    FROM msp_fleet_members m JOIN msp_fleet_clients c ON c.id = m.client_id
    WHERE m.ended_at IS NULL AND m.confirmed_at IS NOT NULL AND c.removed_at IS NULL
    UNION ALL
    SELECT NULL, sqlc.arg(own_name)::text, sqlc.arg(own_licence)::text, 0, 0, 0, 0, sqlc.arg(own_rows)::jsonb
), row_of AS (
    SELECT s.server_id, s.server, s.licence, item->>'label' AS name, (item->>'hosts')::int AS hosts, (item->>'active_30d')::int AS active_30d, (item->>'outdated')::int AS outdated, (item->>'security')::int AS security
    FROM server s CROSS JOIN LATERAL jsonb_array_elements(s.labels) AS item
    WHERE s.labels IS NOT NULL
    UNION ALL
    SELECT s.server_id, s.server, s.licence, s.server, s.hosts, s.active_30d, s.outdated, s.security FROM server s WHERE s.labels IS NULL
), every AS (
    SELECT false AS workspace, r.* FROM row_of r
    UNION ALL
    SELECT true, NULL, item->>'address', sqlc.arg(own_licence)::text, item->>'label', (item->>'hosts')::int, (item->>'active_30d')::int, (item->>'outdated')::int, (item->>'security')::int
    FROM jsonb_array_elements(sqlc.arg(workspaces)::jsonb) AS item
)
SELECT r.workspace, COALESCE(r.server_id, '')::text AS server_id, r.server::text AS server, r.licence::text AS licence, COALESCE(r.name, '')::text AS name, COALESCE(r.hosts, -1)::int AS hosts, COALESCE(r.active_30d, -1)::int AS active_30d, COALESCE(r.outdated, -1)::int AS outdated, COALESCE(r.security, -1)::int AS security,
    (COUNT(*) OVER ())::int AS total
FROM every r
WHERE sqlc.arg(search)::text = '' OR POSITION(LOWER(sqlc.arg(search)) IN LOWER(r.name)) > 0 OR POSITION(LOWER(sqlc.arg(search)) IN LOWER(r.server)) > 0
ORDER BY r.hosts DESC NULLS LAST, NULLIF(LOWER(r.name), '') NULLS LAST, LOWER(r.server), r.server_id
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_start);

-- name: ListFleetServersForCSV :many
SELECT m.id AS membership_id, c.name AS server, m.licence_owner, m.hosts_total, m.hosts_active_30d, m.hosts_outdated, m.hosts_security, m.last_report_at, m.labels
FROM msp_fleet_members m JOIN msp_fleet_clients c ON c.id = m.client_id
WHERE m.ended_at IS NULL AND m.confirmed_at IS NOT NULL AND c.removed_at IS NULL
ORDER BY LOWER(c.name), c.id;

-- name: GetFleetMemberRows :one
SELECT labels FROM msp_fleet_members WHERE id = $1 AND ended_at IS NULL AND confirmed_at IS NOT NULL;

-- name: ShareFleetClients :exec
UPDATE msp_fleet_homes SET share_clients = $2, next_at = $3 WHERE id = $1 AND state = 'joined';
