-- name: LockHypervisorMatching :exec
SELECT pg_advisory_xact_lock(hashtext('hypervisor_matching'));

-- name: UpsertHypervisor :exec
INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, cluster_name,
    clustered, inventory_allowed, snapshots_allowed, max_used_percent, capabilities, reported_at, left_out)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
ON CONFLICT (host_id) DO UPDATE SET
    platform = EXCLUDED.platform, platform_name = EXCLUDED.platform_name, version = EXCLUDED.version,
    id_label = EXCLUDED.id_label, node_name = EXCLUDED.node_name, cluster_key = EXCLUDED.cluster_key,
    cluster_name = EXCLUDED.cluster_name, clustered = EXCLUDED.clustered,
    inventory_allowed = EXCLUDED.inventory_allowed, snapshots_allowed = EXCLUDED.snapshots_allowed,
    max_used_percent = EXCLUDED.max_used_percent, capabilities = EXCLUDED.capabilities,
    reported_at = EXCLUDED.reported_at, left_out = EXCLUDED.left_out;

-- name: UpsertHypervisorGuests :exec
INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, hardware_uuid, platform_uid, macs, snapshot,
    first_seen_at, last_seen_at)
SELECT g.id, sqlc.arg('node_host_id')::text, g.external_id, g.name, g.kind, g.state, g.hardware_uuid, g.platform_uid,
    COALESCE(g.macs, '{}'), g.snapshot, sqlc.arg('seen_at')::timestamptz, sqlc.arg('seen_at')::timestamptz
FROM jsonb_to_recordset(sqlc.arg('payload')::jsonb)
    AS g(id text, external_id text, name text, kind text, state text, hardware_uuid text, platform_uid text, macs text[], snapshot jsonb)
ON CONFLICT (node_host_id, external_id) DO UPDATE SET
    name = EXCLUDED.name, kind = EXCLUDED.kind, state = EXCLUDED.state, hardware_uuid = EXCLUDED.hardware_uuid,
    platform_uid = EXCLUDED.platform_uid, macs = EXCLUDED.macs, snapshot = EXCLUDED.snapshot,
    last_seen_at = EXCLUDED.last_seen_at, gone_at = NULL,
    first_seen_at = CASE WHEN hypervisor_guests.gone_at IS NULL THEN hypervisor_guests.first_seen_at ELSE EXCLUDED.first_seen_at END;

-- name: MarkHypervisorGuestsGone :exec
UPDATE hypervisor_guests SET gone_at = sqlc.arg('seen_at')::timestamptz
WHERE node_host_id = sqlc.arg('node_host_id') AND gone_at IS NULL AND external_id <> ALL(sqlc.arg('reported')::text[]);

-- name: DeleteHypervisorGuestsNotNeeded :execrows
DELETE FROM hypervisor_guests g WHERE g.node_host_id = $1 AND g.gone_at IS NOT NULL
    AND (g.gone_at < sqlc.arg('before')::timestamptz OR NOT EXISTS (SELECT 1 FROM host_hypervisor_links l WHERE l.guest_id = g.id));

-- name: DeleteHypervisorGuests :exec
DELETE FROM hypervisor_guests WHERE node_host_id = $1;

-- name: ListGuestsForMatching :many
SELECT g.id, g.node_host_id, g.external_id, g.kind, g.hardware_uuid, g.platform_uid, g.macs, (g.gone_at IS NOT NULL)::boolean AS gone,
    g.first_seen_at, h.cluster_key, h.node_name, h.reported_at
FROM hypervisor_guests g
JOIN hypervisors h ON h.host_id = g.node_host_id;

-- name: ListGuestsThatMatchHost :many
SELECT g.id, g.node_host_id, g.external_id, g.kind, g.hardware_uuid, g.platform_uid, g.macs, (g.gone_at IS NOT NULL)::boolean AS gone,
    g.first_seen_at, h.cluster_key, h.node_name, h.reported_at
FROM hypervisor_guests g
JOIN hypervisors h ON h.host_id = g.node_host_id
WHERE g.gone_at IS NULL AND g.node_host_id <> sqlc.arg('host_id')
  AND ((g.kind = 'vm' AND g.hardware_uuid = (SELECT lower(x.machine_id) FROM hosts x WHERE x.id = sqlc.arg('host_id')))
    OR g.macs && ARRAY(SELECT lower(i->>'macAddress') FROM hosts x
        CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(x.network_interfaces) = 'array' THEN x.network_interfaces ELSE '[]'::jsonb END) i
        WHERE x.id = sqlc.arg('host_id') AND COALESCE(i->>'macAddress', '') <> ''))
ORDER BY (g.id = sqlc.arg('picked')::text) DESC, g.id
LIMIT sqlc.arg('row_limit');

-- name: AnotherHostMatchesGuest :one
SELECT EXISTS (
    SELECT 1 FROM hypervisor_guests g
    JOIN hosts x ON x.id <> g.node_host_id AND x.id <> sqlc.arg('host_id')::text
    WHERE g.id = sqlc.arg('guest_id')::text
      AND ((g.kind = 'vm' AND lower(x.machine_id) = g.hardware_uuid)
        OR EXISTS (SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(x.network_interfaces) = 'array' THEN x.network_interfaces ELSE '[]'::jsonb END) i
            WHERE lower(i->>'macAddress') = ANY(g.macs)))
);

-- The MAC addresses alone, because the interfaces of one host can take 5 MB.
-- name: GetHostReportedInterfaces :one
SELECT (network_interfaces IS NOT NULL)::boolean AS reported,
    ARRAY(SELECT DISTINCT left(lower(i->>'macAddress'), 64) FROM jsonb_array_elements(CASE WHEN sqlc.arg('with_macs')::boolean AND jsonb_typeof(network_interfaces) = 'array'
        THEN network_interfaces ELSE '[]'::jsonb END) i WHERE COALESCE(i->>'macAddress', '') <> '' LIMIT 20000)::text[] AS macs
FROM hosts WHERE id = sqlc.arg('host_id');

-- The caller joins hosts and guests: as one query this takes seconds until the tables are analysed.
-- name: ListHostsWithMachineIDs :many
SELECT id, lower(machine_id)::text AS machine_id FROM hosts WHERE lower(machine_id) = ANY(sqlc.arg('machine_ids')::text[]);

-- Instead of a MAC address, '' stands for all those of a host that has too many, and '-' for those that too many hosts have. So a
-- host never has more than most + 1 rows.
-- name: ListHostsWithMACs :many
WITH pairs AS (
    SELECT DISTINCT h.id, lower(i->>'macAddress')::text AS mac
    FROM hosts h
    CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(h.network_interfaces) = 'array' THEN h.network_interfaces ELSE '[]'::jsonb END) i
    WHERE lower(i->>'macAddress') = ANY(sqlc.arg('macs')::text[])
), counted AS (
    SELECT id, mac, count(*) OVER (PARTITION BY id) AS macs, count(*) OVER (PARTITION BY mac) AS hosts FROM pairs
)
SELECT DISTINCT id, (CASE WHEN macs > sqlc.arg('most')::int THEN '' WHEN hosts > sqlc.arg('most')::int THEN '-' ELSE mac END)::text AS mac
FROM counted ORDER BY id, mac;

-- name: ListHypervisorLinks :many
SELECT * FROM host_hypervisor_links ORDER BY host_id;

-- name: GetHypervisorLink :one
SELECT * FROM host_hypervisor_links WHERE host_id = $1;

-- name: GetHypervisorLinkByGuest :one
SELECT * FROM host_hypervisor_links WHERE guest_id = $1;

-- name: ReleaseHypervisorLinkGuests :exec
UPDATE host_hypervisor_links SET guest_id = NULL WHERE host_id = ANY(sqlc.arg('host_ids')::text[]);

-- name: SaveHypervisorLink :exec
INSERT INTO host_hypervisor_links (host_id, guest_id, method, trust, verified_by, verified_by_user_id, verified_at,
    pinned_cluster_key, pinned_external_id, pinned_uuid, pinned_uid, unlinked, problem, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
ON CONFLICT (host_id) DO UPDATE SET
    guest_id = EXCLUDED.guest_id, method = EXCLUDED.method, trust = EXCLUDED.trust, verified_by = EXCLUDED.verified_by,
    verified_by_user_id = EXCLUDED.verified_by_user_id, verified_at = EXCLUDED.verified_at,
    pinned_cluster_key = EXCLUDED.pinned_cluster_key, pinned_external_id = EXCLUDED.pinned_external_id,
    pinned_uuid = EXCLUDED.pinned_uuid, pinned_uid = EXCLUDED.pinned_uid, unlinked = EXCLUDED.unlinked,
    problem = EXCLUDED.problem, updated_at = EXCLUDED.updated_at;

-- name: DeleteHypervisorLink :exec
DELETE FROM host_hypervisor_links WHERE host_id = $1;

-- name: HypervisorGuestsHaveIdentity :one
SELECT EXISTS (
    SELECT 1 FROM hypervisor_guests g
    WHERE g.hardware_uuid = ANY(sqlc.arg('uuids')::text[]) OR g.macs && sqlc.arg('macs')::text[]
);

-- name: ListHostNames :many
SELECT id, friendly_name, hostname FROM hosts WHERE id = ANY(sqlc.arg('ids')::text[]);

-- name: GetHypervisor :one
SELECT * FROM hypervisors WHERE host_id = $1;

-- name: GetHypervisorGuests :many
SELECT g.id, g.node_host_id, g.external_id, g.name, g.kind, g.state, g.hardware_uuid, g.platform_uid, g.macs, g.snapshot, g.gone_at,
    h.platform, h.platform_name, h.id_label, h.cluster_name, h.reported_at,
    COALESCE(NULLIF(n.friendly_name, ''), h.node_name)::text AS node_label, n.api_id AS node_api_id,
    host.id AS linked_host_id, host.friendly_name AS linked_host_name
FROM hypervisor_guests g
JOIN hypervisors h ON h.host_id = g.node_host_id
JOIN hosts n ON n.id = g.node_host_id
LEFT JOIN host_hypervisor_links l ON l.guest_id = g.id
LEFT JOIN hosts host ON host.id = l.host_id
WHERE g.id = ANY(sqlc.arg('ids')::text[])
ORDER BY node_label, length(g.external_id), g.external_id;

-- At most two guests of each node are listed, the longest known first, so that one node cannot fill the list.
-- name: ListCandidateGuestIDs :many
WITH host_macs AS (
    SELECT DISTINCT lower(i->>'macAddress') AS mac
    FROM hosts h
    CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(h.network_interfaces) = 'array' THEN h.network_interfaces ELSE '[]'::jsonb END) i
    WHERE h.id = sqlc.arg('host_id') AND COALESCE(i->>'macAddress', '') <> ''
)
, matches AS (
    SELECT g.id, g.node_host_id, g.external_id, g.first_seen_at, (l.host_id IS NOT NULL)::boolean AS linked
    FROM hypervisor_guests g
    LEFT JOIN host_hypervisor_links l ON l.guest_id = g.id AND l.host_id = sqlc.arg('host_id')
    WHERE g.gone_at IS NULL AND g.node_host_id <> sqlc.arg('host_id')
      AND ((g.kind = 'vm' AND g.hardware_uuid = (SELECT lower(h.machine_id) FROM hosts h WHERE h.id = sqlc.arg('host_id')))
        OR g.macs && ARRAY(SELECT mac FROM host_macs))
), ranked AS (
    SELECT *, row_number() OVER (PARTITION BY node_host_id ORDER BY linked DESC, first_seen_at, length(external_id), external_id) AS place, count(*) OVER () AS total FROM matches
)
SELECT id, total::int AS total FROM ranked WHERE place <= 2
ORDER BY linked DESC, first_seen_at, length(external_id), external_id, id
LIMIT sqlc.arg('row_limit');

-- name: CountNodeGuests :one
SELECT COUNT(*)::int AS total, COUNT(l.host_id)::int AS with_host,
    (COUNT(*) FILTER (WHERE (sqlc.arg('link_filter')::text = 'all'
            OR (sqlc.arg('link_filter')::text = 'with' AND l.host_id IS NOT NULL)
            OR (sqlc.arg('link_filter')::text = 'without' AND l.host_id IS NULL))
        AND (sqlc.narg('search')::text IS NULL OR g.name ILIKE '%' || sqlc.narg('search') || '%' OR g.external_id ILIKE '%' || sqlc.narg('search') || '%'
            OR host.friendly_name ILIKE '%' || sqlc.narg('search') || '%')))::int AS matching
FROM hypervisor_guests g
LEFT JOIN host_hypervisor_links l ON l.guest_id = g.id
LEFT JOIN hosts host ON host.id = l.host_id
WHERE g.node_host_id = sqlc.arg('node_host_id') AND g.gone_at IS NULL;

-- name: ListNodeGuests :many
SELECT g.id, g.external_id, g.name, g.kind, g.state, l.method, l.trust, host.id AS linked_host_id, host.friendly_name AS linked_host_name
FROM hypervisor_guests g
LEFT JOIN host_hypervisor_links l ON l.guest_id = g.id
LEFT JOIN hosts host ON host.id = l.host_id
WHERE g.node_host_id = sqlc.arg('node_host_id') AND g.gone_at IS NULL
  AND (sqlc.arg('link_filter')::text = 'all'
    OR (sqlc.arg('link_filter')::text = 'with' AND l.host_id IS NOT NULL)
    OR (sqlc.arg('link_filter')::text = 'without' AND l.host_id IS NULL))
  AND (sqlc.narg('search')::text IS NULL OR g.name ILIKE '%' || sqlc.narg('search') || '%' OR g.external_id ILIKE '%' || sqlc.narg('search') || '%'
    OR host.friendly_name ILIKE '%' || sqlc.narg('search') || '%')
ORDER BY length(g.external_id), g.external_id
LIMIT sqlc.arg('row_limit') OFFSET sqlc.arg('row_offset');

-- name: ListGuestsForPicker :many
SELECT g.id, g.external_id, g.name, g.kind, g.state, h.host_id AS node_host_id, h.platform, h.platform_name, h.id_label, h.cluster_name,
    COALESCE(NULLIF(n.friendly_name, ''), h.node_name)::text AS node_label,
    host.id AS linked_host_id, host.friendly_name AS linked_host_name, COUNT(*) OVER ()::int AS total
FROM hypervisor_guests g
JOIN hypervisors h ON h.host_id = g.node_host_id
JOIN hosts n ON n.id = h.host_id
LEFT JOIN host_hypervisor_links l ON l.guest_id = g.id
LEFT JOIN hosts host ON host.id = l.host_id
WHERE g.gone_at IS NULL
  AND (sqlc.arg('unlinked_only')::boolean = false OR l.host_id IS NULL OR l.host_id = sqlc.narg('for_host_id')::text)
  AND (sqlc.narg('search')::text IS NULL OR g.external_id ILIKE '%' || sqlc.narg('search') || '%'
    OR (sqlc.arg('search_names')::boolean AND (g.name ILIKE '%' || sqlc.narg('search') || '%' OR n.friendly_name ILIKE '%' || sqlc.narg('search') || '%')))
ORDER BY COALESCE(l.host_id = sqlc.narg('for_host_id')::text, false) DESC, node_label, length(g.external_id), g.external_id
LIMIT sqlc.arg('row_limit');

-- name: ListHostHypervisors :many
SELECT l.host_id, g.node_host_id, g.external_id, g.kind, h.platform, h.id_label,
    COALESCE(NULLIF(n.friendly_name, ''), h.node_name)::text AS node_label
FROM host_hypervisor_links l
JOIN hypervisor_guests g ON g.id = l.guest_id AND g.gone_at IS NULL
JOIN hypervisors h ON h.host_id = g.node_host_id
JOIN hosts n ON n.id = h.host_id
WHERE l.host_id = ANY(sqlc.arg('host_ids')::text[]);

-- name: ListHypervisorFilterOptions :many
SELECT h.host_id, h.platform, COALESCE(NULLIF(n.friendly_name, ''), h.node_name)::text AS node_label
FROM hypervisors h
JOIN hosts n ON n.id = h.host_id
ORDER BY node_label, h.host_id;

-- name: ListNodeGuestIdentities :many
SELECT external_id, kind, hardware_uuid, platform_uid, macs, (gone_at IS NOT NULL)::boolean AS gone
FROM hypervisor_guests WHERE node_host_id = $1;

-- name: TwinWentSilent :one
SELECT EXISTS (
    SELECT 1 FROM hypervisor_guests g
    JOIN hypervisors other ON other.cluster_key = sqlc.arg('cluster_key') AND other.host_id <> sqlc.arg('node_host_id')
        AND other.reported_at >= sqlc.arg('after')::timestamptz AND other.reported_at < sqlc.arg('until')::timestamptz
    JOIN hypervisor_guests twin ON twin.node_host_id = other.host_id AND twin.external_id = g.external_id AND twin.gone_at IS NULL
    WHERE g.node_host_id = sqlc.arg('node_host_id') AND g.gone_at IS NULL
);

-- name: ListLinksOfGuests :many
SELECT l.* FROM host_hypervisor_links l
JOIN hypervisor_guests g ON g.id = l.guest_id
WHERE g.node_host_id = $1 AND g.external_id = ANY(sqlc.arg('external_ids')::text[])
ORDER BY l.host_id;

-- name: LinksWaitForGuest :one
SELECT EXISTS (SELECT 1 FROM host_hypervisor_links WHERE guest_id IS NULL AND NOT unlinked);

-- name: CountContextGuests :one
SELECT count(*) FILTER (WHERE node_host_id <> sqlc.arg('node_host_id'))::int AS others, count(*) FILTER (WHERE node_host_id = sqlc.arg('node_host_id'))::int AS own,
    COALESCE(sum(cardinality(macs)) FILTER (WHERE node_host_id <> sqlc.arg('node_host_id')), 0)::int AS other_macs,
    COALESCE(sum(cardinality(macs)) FILTER (WHERE node_host_id = sqlc.arg('node_host_id')), 0)::int AS own_macs
FROM hypervisor_guests;

-- name: LockHypervisor :one
SELECT * FROM hypervisors WHERE host_id = $1 FOR UPDATE;

-- name: IsHypervisor :one
SELECT EXISTS (SELECT 1 FROM hypervisors WHERE host_id = $1);

-- name: DeleteHypervisor :execrows
DELETE FROM hypervisors WHERE host_id = $1;

-- name: DeleteHypervisorsSilentSince :exec
DELETE FROM hypervisors WHERE reported_at < sqlc.arg('since')::timestamptz;

-- name: AnyHypervisorData :one
SELECT (EXISTS (SELECT 1 FROM hypervisors) OR EXISTS (SELECT 1 FROM host_hypervisor_links))::boolean;
