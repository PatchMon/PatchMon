-- name: GetPackageByID :one
SELECT * FROM packages WHERE id = $1;

-- name: GetCategories :many
SELECT category FROM packages WHERE category IS NOT NULL AND category != ''
UNION
SELECT category FROM host_packages WHERE category IS NOT NULL AND category != ''
ORDER BY category;

-- name: CountNeedingUpdates :one
-- How many rows ListNeedingUpdates reads.
SELECT COUNT(*) FROM host_packages WHERE needs_update = true;

-- name: TopSecurityPackages :many
-- The packages with security updates that are pending on the most hosts, of all hosts or of host_ids.
SELECT p.id, p.name, p.category, p.latest_version, COUNT(*)::int AS affected_hosts
FROM packages p
JOIN host_packages hp ON hp.package_id = p.id AND hp.needs_update = true
WHERE sqlc.narg('host_ids')::text[] IS NULL OR hp.host_id = ANY(sqlc.narg('host_ids')::text[])
GROUP BY p.id, p.name, p.category, p.latest_version
HAVING bool_or(hp.is_security_update)
ORDER BY affected_hosts DESC, p.name
LIMIT sqlc.arg('row_limit')::int;

-- name: ListNeedingUpdates :many
SELECT p.id as pkg_id, p.name as pkg_name, p.category, p.latest_version,
    hp.current_version, hp.available_version, hp.is_security_update,
    h.id as host_id, h.friendly_name, h.os_type
FROM packages p
JOIN host_packages hp ON hp.package_id = p.id AND hp.needs_update = true
JOIN hosts h ON h.id = hp.host_id
ORDER BY p.name;

-- ListPackages and CountPackages are intentionally NOT defined here.
-- They live as raw SQL builders in internal/store/packages_list_sql.go.
--
-- Why hand-rolled rather than sqlc:
--   1. ORDER BY needs a CASE-WHEN-per-sort-key dance to stay parameterised,
--      which forces a full sort over the entire filtered CTE before LIMIT
--      can fire — defeats any index-ordered scan + LIMIT pushdown.
--      Building "ORDER BY <whitelisted column> <dir>" in Go lets the
--      planner drive output from the existing btree on packages(name)
--      (and similar) for typical queries, killing the parallel-sort path
--      that blows Docker's default /dev/shm.
--   2. The host_packages EXISTS / NOT EXISTS branches are only relevant
--      when the corresponding filter param is set; emitting them
--      conditionally in Go produces a much tighter predicate that the
--      planner can prune cheaply.
-- Per-package counters still come from mv_package_stats (refreshed every
-- ~2 min by an asynq scheduler — see TypePackageStatsRefresh) so we avoid
-- per-request aggregation over host_packages.

-- (Removed) GetHostPackageStatsByPackageIDs / GetUpdatesCountByPackageIDs /
-- GetSecurityCountByPackageIDs — superseded by mv_package_stats. The
-- per-package counters returned to the Packages list page now come from
-- ListPackages itself (which joins the matview), so the previous
-- per-id aggregate round-trips are no longer needed.

-- name: GetHostPackagesWithHostsByPackageID :many
SELECT hp.id, hp.host_id, hp.package_id, hp.current_version, hp.available_version,
    hp.needs_update, hp.is_security_update, hp.last_checked,
    hp.source_repository_id, hp.installed_on_request,
    hp.homepage, hp.deprecated, hp.disabled, hp.deprecation_reason, hp.auto_updates, hp.category AS host_category,
    r.name as source_repo_name, r.url as source_repo_url,
    h.friendly_name as host_friendly_name, h.hostname as host_hostname, h.ip as host_ip,
    h.os_type as host_os_type, h.os_version as host_os_version,
    h.last_update as host_last_update, h.needs_reboot as host_needs_reboot, h.agent_version as host_agent_version,
    (CASE WHEN h.os_type ILIKE '%windows%'
        THEN hp.needs_update AND (hp.wua_guid IS NOT NULL OR hp.winget_id IS NOT NULL) AND NOT COALESCE(hp.winget_pinned, false) AND NOT COALESCE(hp.winget_store_app, false)
        ELSE hp.needs_update END)::boolean AS patchable,
    (CASE
        WHEN NOT hp.needs_update THEN 'not_pending'
        WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_pinned, false) THEN 'winget_pinned'
        WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_store_app, false) THEN 'store_app'
        WHEN h.os_type ILIKE '%windows%' AND hp.wua_guid IS NULL AND hp.winget_id IS NULL THEN 'no_winget_id'
        ELSE ''
    END)::text AS not_patchable_reason,
    (CASE WHEN hp.wua_guid IS NOT NULL THEN 'wua' WHEN hp.winget_id IS NOT NULL THEN 'winget' ELSE '' END)::text AS patch_source,
    COALESCE(hp.wua_browse_only, false)::boolean AS wua_browse_only,
    COALESCE(hp.wua_update_type, '')::text AS wua_update_type,
    (hp.wua_update_type IS NOT DISTINCT FROM 'FeatureUpgrade' OR COALESCE(hp.wua_categories @> '["Upgrades"]'::jsonb, false))::boolean AS is_feature_upgrade,
    (hp.current_version = 'pending restart'
        AND EXISTS (SELECT 1 FROM packages wp WHERE wp.id = hp.package_id AND wp.category = 'Windows Update'))::boolean AS pending_restart
FROM host_packages hp
JOIN hosts h ON h.id = hp.host_id
LEFT JOIN repositories r ON r.id = hp.source_repository_id
WHERE hp.package_id = $1
ORDER BY hp.needs_update DESC;

-- name: CountHostsForPackage :one
SELECT COUNT(*)::int FROM host_packages hp
JOIN hosts h ON h.id = hp.host_id
WHERE hp.package_id = $1
AND (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR hp.current_version ILIKE '%' || sqlc.narg('search') || '%' OR hp.available_version ILIKE '%' || sqlc.narg('search') || '%')
AND (sqlc.narg('needs_update')::bool IS NULL OR hp.needs_update = sqlc.narg('needs_update'));

-- name: GetHostRefsForPackageIDs :many
WITH ranked_refs AS (
    SELECT hp.package_id, h.id as host_id, h.friendly_name, h.os_type, h.agent_version,
        hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update, hp.installed_on_request,
        hp.homepage, hp.deprecated, hp.disabled, hp.deprecation_reason, hp.auto_updates, hp.category AS host_category,
        (CASE WHEN h.os_type ILIKE '%windows%'
            THEN hp.needs_update AND (hp.wua_guid IS NOT NULL OR hp.winget_id IS NOT NULL) AND NOT COALESCE(hp.winget_pinned, false) AND NOT COALESCE(hp.winget_store_app, false)
            ELSE hp.needs_update END)::boolean AS patchable,
        (CASE
            WHEN NOT hp.needs_update THEN 'not_pending'
            WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_pinned, false) THEN 'winget_pinned'
            WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_store_app, false) THEN 'store_app'
            WHEN h.os_type ILIKE '%windows%' AND hp.wua_guid IS NULL AND hp.winget_id IS NULL THEN 'no_winget_id'
            ELSE ''
        END)::text AS not_patchable_reason,
        (CASE WHEN hp.wua_guid IS NOT NULL THEN 'wua' WHEN hp.winget_id IS NOT NULL THEN 'winget' ELSE '' END)::text AS patch_source,
        COALESCE(hp.wua_browse_only, false)::boolean AS wua_browse_only,
        COALESCE(hp.wua_update_type, '')::text AS wua_update_type,
        (hp.wua_update_type IS NOT DISTINCT FROM 'FeatureUpgrade' OR COALESCE(hp.wua_categories @> '["Upgrades"]'::jsonb, false))::boolean AS is_feature_upgrade,
    (hp.current_version = 'pending restart'
        AND EXISTS (SELECT 1 FROM packages wp WHERE wp.id = hp.package_id AND wp.category = 'Windows Update'))::boolean AS pending_restart,
        row_number() OVER (
            PARTITION BY hp.package_id
            ORDER BY hp.needs_update DESC, h.friendly_name ASC, h.id ASC
        ) AS rn
    FROM host_packages hp
    JOIN hosts h ON h.id = hp.host_id
    WHERE hp.package_id = ANY($1::text[])
    AND (sqlc.narg('host_id')::text IS NULL OR hp.host_id = sqlc.narg('host_id'))
)
SELECT package_id, host_id, friendly_name, os_type, agent_version, current_version, available_version, needs_update, is_security_update, installed_on_request,
    homepage, deprecated, disabled, deprecation_reason, auto_updates, host_category,
    patchable, not_patchable_reason, patch_source, wua_browse_only, wua_update_type, is_feature_upgrade, pending_restart
FROM ranked_refs
WHERE rn <= 10
ORDER BY package_id, needs_update DESC, friendly_name ASC;

-- name: CountDeprecatedHostsByPackageIDs :many
SELECT package_id, COUNT(*)::int AS host_count
FROM host_packages
WHERE package_id = ANY(sqlc.arg('package_ids')::text[]) AND (deprecated OR disabled)
GROUP BY package_id;

-- name: GetSourceReposByPackageIDs :many
SELECT DISTINCT hp.package_id, r.id as repo_id, r.name as repo_name, r.url as repo_url, r.repo_type
FROM host_packages hp
JOIN repositories r ON r.id = hp.source_repository_id
WHERE hp.package_id = ANY($1::text[])
AND (sqlc.narg('host_id')::text IS NULL OR hp.host_id = sqlc.narg('host_id'))
ORDER BY hp.package_id, r.name;

-- name: ListHostsForPackage :many
SELECT h.id, h.friendly_name, h.hostname, h.os_type, h.os_version, h.package_manager, h.last_update, h.needs_reboot, h.reboot_reason, h.agent_version,
    hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update, hp.last_checked,
    hp.source_repository_id, r.name as source_repo_name, hp.installed_on_request,
    hp.homepage, hp.deprecated, hp.disabled, hp.deprecation_reason, hp.auto_updates, hp.category AS host_category,
    (CASE WHEN h.os_type ILIKE '%windows%'
        THEN hp.needs_update AND (hp.wua_guid IS NOT NULL OR hp.winget_id IS NOT NULL) AND NOT COALESCE(hp.winget_pinned, false) AND NOT COALESCE(hp.winget_store_app, false)
        ELSE hp.needs_update END)::boolean AS patchable,
    (CASE
        WHEN NOT hp.needs_update THEN 'not_pending'
        WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_pinned, false) THEN 'winget_pinned'
        WHEN h.os_type ILIKE '%windows%' AND COALESCE(hp.winget_store_app, false) THEN 'store_app'
        WHEN h.os_type ILIKE '%windows%' AND hp.wua_guid IS NULL AND hp.winget_id IS NULL THEN 'no_winget_id'
        ELSE ''
    END)::text AS not_patchable_reason,
    (CASE WHEN hp.wua_guid IS NOT NULL THEN 'wua' WHEN hp.winget_id IS NOT NULL THEN 'winget' ELSE '' END)::text AS patch_source,
    COALESCE(hp.wua_browse_only, false)::boolean AS wua_browse_only,
    COALESCE(hp.wua_update_type, '')::text AS wua_update_type,
    (hp.wua_update_type IS NOT DISTINCT FROM 'FeatureUpgrade' OR COALESCE(hp.wua_categories @> '["Upgrades"]'::jsonb, false))::boolean AS is_feature_upgrade,
    (hp.current_version = 'pending restart'
        AND EXISTS (SELECT 1 FROM packages wp WHERE wp.id = hp.package_id AND wp.category = 'Windows Update'))::boolean AS pending_restart
FROM host_packages hp
JOIN hosts h ON h.id = hp.host_id
LEFT JOIN repositories r ON r.id = hp.source_repository_id
WHERE hp.package_id = $1
AND (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR hp.current_version ILIKE '%' || sqlc.narg('search') || '%' OR hp.available_version ILIKE '%' || sqlc.narg('search') || '%')
AND (sqlc.narg('needs_update')::bool IS NULL OR hp.needs_update = sqlc.narg('needs_update'))
ORDER BY hp.needs_update DESC, h.friendly_name ASC
LIMIT sqlc.arg('limit') OFFSET sqlc.arg('offset');

-- name: GetHostPackageStatsByHostIDs :many
SELECT host_id,
    COUNT(*)::int AS total,
    SUM(CASE WHEN needs_update THEN 1 ELSE 0 END)::int AS outdated,
    SUM(CASE WHEN needs_update AND is_security_update THEN 1 ELSE 0 END)::int AS security
FROM host_packages
WHERE host_id = ANY($1::text[])
GROUP BY host_id;

-- name: ListOrphanedPackages :many
SELECT id FROM packages p
WHERE NOT EXISTS (SELECT 1 FROM host_packages hp WHERE hp.package_id = p.id);

-- name: DeletePackagesByIDs :exec
DELETE FROM packages WHERE id = ANY($1::text[]);

-- name: GetPendingUpdateCountsPerHost :many
SELECT
    hp.host_id,
    SUM(CASE WHEN hp.needs_update THEN 1 ELSE 0 END)::int AS pending_count,
    SUM(CASE WHEN hp.needs_update AND hp.is_security_update THEN 1 ELSE 0 END)::int AS security_count
FROM host_packages hp
JOIN hosts h ON h.id = hp.host_id AND h.status = 'active'
GROUP BY hp.host_id;

-- name: ListPackageIDsByNames :many
SELECT id, name FROM packages WHERE name = ANY(@names::text[]);
