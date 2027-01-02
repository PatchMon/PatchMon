-- name: ListMSPClients :many
WITH hosts_of AS (
    SELECT p.client_id, COUNT(*) OVER (PARTITION BY p.host_id) AS clients
    FROM (SELECT DISTINCT g.client_id, m.host_id FROM msp_client_groups g JOIN host_group_memberships m ON m.host_group_id = g.host_group_id) p
), counted AS (
    SELECT client_id, COUNT(*) FILTER (WHERE clients = 1) AS own, COUNT(*) FILTER (WHERE clients > 1) AS shared
    FROM hosts_of GROUP BY client_id
)
SELECT c.id, c.name, c.act_outside_window, COALESCE(n.own, 0)::int AS host_count, COALESCE(n.shared, 0)::int AS conflict_count,
    (SELECT COUNT(*) FROM msp_client_users u WHERE u.client_id = c.id)::int AS user_count
FROM msp_clients c LEFT JOIN counted n ON n.client_id = c.id
WHERE sqlc.narg(only_id)::text IS NULL OR c.id = sqlc.narg(only_id)
ORDER BY LOWER(c.name), c.id;

-- name: ListMSPClientGroups :many
SELECT g.client_id, hg.id, hg.name
FROM msp_client_groups g JOIN host_groups hg ON hg.id = g.host_group_id
WHERE sqlc.narg(only_id)::text IS NULL OR g.client_id = sqlc.narg(only_id)
ORDER BY LOWER(hg.name), hg.id;

-- name: ListMSPGroupConflicts :many
SELECT h.id, h.friendly_name, x.clients
FROM (
    SELECT m.host_id, array_agg(DISTINCT c.name ORDER BY c.name)::text[] AS clients
    FROM msp_client_groups g
    JOIN msp_clients c ON c.id = g.client_id
    JOIN host_group_memberships m ON m.host_group_id = g.host_group_id
    GROUP BY m.host_id
    HAVING COUNT(DISTINCT g.client_id) > 1
) x JOIN hosts h ON h.id = x.host_id
ORDER BY h.friendly_name, h.id;

-- name: CreateMSPClient :exec
INSERT INTO msp_clients (id, name, act_outside_window) VALUES (sqlc.arg(id), sqlc.arg(name), COALESCE(sqlc.narg(act_outside_window)::boolean, false));

-- name: UpdateMSPClient :exec
UPDATE msp_clients SET name = sqlc.arg(name), act_outside_window = COALESCE(sqlc.narg(act_outside_window)::boolean, act_outside_window), updated_at = NOW() WHERE id = sqlc.arg(id);

-- name: GetMSPClientForUpdate :one
SELECT id, name FROM msp_clients WHERE id = $1 FOR UPDATE;

-- name: GetMSPClientForShare :one
SELECT id, name FROM msp_clients WHERE id = $1 FOR SHARE;

-- name: DeleteMSPClient :exec
DELETE FROM msp_clients WHERE id = $1;

-- name: RemoveMSPClientGroupsExcept :exec
DELETE FROM msp_client_groups WHERE client_id = sqlc.arg(client_id) AND NOT (host_group_id = ANY(sqlc.arg(keep)::text[]));

-- name: AddMSPClientGroups :exec
-- A group that already has a client is left as it is; ListGroupsOfOtherMSPClients then finds it.
INSERT INTO msp_client_groups (host_group_id, client_id)
SELECT DISTINCT unnest(sqlc.arg(group_ids)::text[]), sqlc.arg(client_id)::text
ON CONFLICT (host_group_id) DO NOTHING;

-- name: ListGroupsOfOtherMSPClients :many
SELECT host_group_id FROM msp_client_groups
WHERE host_group_id = ANY(sqlc.arg(group_ids)::text[]) AND client_id <> sqlc.arg(client_id)
ORDER BY host_group_id;

-- name: ListMSPClientUsers :many
SELECT a.id AS user_id, u.client_id, c.name AS client_name, u.role, COALESCE(u.may_act, false)::boolean AS may_act
FROM users a LEFT JOIN msp_client_users u ON u.user_id = a.id LEFT JOIN msp_clients c ON c.id = u.client_id
WHERE a.role = 'patchmon_msp_client'
ORDER BY LOWER(c.name) NULLS FIRST, a.id;

-- name: GetMSPClientUser :one
SELECT u.user_id, u.client_id, c.name AS client_name, u.role, u.may_act
FROM msp_client_users u JOIN msp_clients c ON c.id = u.client_id
WHERE u.user_id = $1;

-- name: SaveMSPClientUser :exec
INSERT INTO msp_client_users (user_id, client_id, role, may_act) VALUES (sqlc.arg(user_id), sqlc.arg(client_id), sqlc.arg(role), COALESCE(sqlc.narg(may_act)::boolean, false))
ON CONFLICT (user_id) DO UPDATE SET client_id = EXCLUDED.client_id, role = EXCLUDED.role, may_act = COALESCE(sqlc.narg(may_act)::boolean, msp_client_users.may_act), updated_at = NOW();

-- name: DeleteMSPClientUser :exec
DELETE FROM msp_client_users WHERE user_id = $1;
