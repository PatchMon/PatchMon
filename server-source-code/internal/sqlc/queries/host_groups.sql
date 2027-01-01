-- name: ListHostGroups :many
SELECT id, name, description, color, created_at, updated_at FROM host_groups ORDER BY name;

-- name: ListHostGroupsWithHostCount :many
SELECT hg.id, hg.name, hg.description, hg.color, hg.created_at, hg.updated_at,
       COUNT(hgm.host_id)::int AS host_count
FROM host_groups hg
LEFT JOIN host_group_memberships hgm ON hgm.host_group_id = hg.id
GROUP BY hg.id, hg.name, hg.description, hg.color, hg.created_at, hg.updated_at
ORDER BY hg.name;

-- name: GetHostGroupByID :one
SELECT * FROM host_groups WHERE id = $1;

-- name: ExistingHostGroupIDs :many
SELECT id FROM host_groups WHERE id = ANY(@ids::TEXT[]);

-- name: HostGroupNames :many
SELECT name FROM host_groups WHERE id = ANY(@ids::TEXT[]) ORDER BY name;

-- name: CreateHostGroup :exec
INSERT INTO host_groups (id, name, description, color, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6);

-- name: UpdateHostGroup :exec
UPDATE host_groups SET name = $1, description = $2, color = $3, updated_at = $4 WHERE id = $5;

-- name: DeleteHostGroup :exec
DELETE FROM host_groups WHERE id = $1;

-- name: GetHostIDsByGroup :many
SELECT host_id FROM host_group_memberships WHERE host_group_id = $1;

-- name: GetHostIDsInGroups :many
-- Hosts in one of the groups, and in one of within unless it is null.
SELECT DISTINCT m.host_id FROM host_group_memberships m
WHERE m.host_group_id = ANY(@group_ids::TEXT[])
  AND (sqlc.narg('within')::TEXT[] IS NULL OR EXISTS (
      SELECT 1 FROM host_group_memberships w WHERE w.host_id = m.host_id AND w.host_group_id = ANY(sqlc.narg('within')::TEXT[])));

-- name: GetHostGroupsForHosts :many
SELECT hgm.host_id, hg.id, left(hg.name, 255)::text AS name, COALESCE(left(hg.description, 2000), '')::text AS description, hg.color, hg.created_at, hg.updated_at
FROM host_group_memberships hgm
JOIN host_groups hg ON hg.id = hgm.host_group_id
WHERE hgm.host_id = ANY($1::text[])
ORDER BY hgm.host_id, hg.name;

-- name: DeleteHostGroupMembershipsExcept :exec
DELETE FROM host_group_memberships WHERE host_id = @host_id AND NOT (host_group_id = ANY(@keep_group_ids::TEXT[]));

-- name: DeleteHostGroupMembershipsWithin :exec
DELETE FROM host_group_memberships WHERE host_id = @host_id AND host_group_id = ANY(@within_group_ids::TEXT[]) AND NOT (host_group_id = ANY(@keep_group_ids::TEXT[]));

-- name: LockHostGroupMembershipsWithin :many
SELECT id FROM host_group_memberships WHERE host_id = @host_id AND host_group_id = ANY(@group_ids::TEXT[]) ORDER BY id FOR UPDATE;

-- name: InsertHostGroupMembership :exec
-- ON CONFLICT: a group the host is already in, or the same id passed twice, is left as it is.
INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1, $2, $3)
ON CONFLICT (host_id, host_group_id) DO NOTHING;

-- name: HostInHostGroup :one
SELECT EXISTS (
    SELECT 1 FROM host_group_memberships WHERE host_id = $1 AND host_group_id = $2
) AS exists;
