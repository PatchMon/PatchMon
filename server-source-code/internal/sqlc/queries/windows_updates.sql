-- Windows Update (WUA) specific queries
-- These operate on host_packages rows where category='Windows Update' and wua_guid IS NOT NULL

-- name: GetHostWindowsUpdates :many
-- Returns all Windows Update entries for a host, most recently checked first.
SELECT hp.id, hp.host_id, hp.package_id, hp.current_version, hp.available_version,
    hp.needs_update, hp.is_security_update,
    hp.wua_guid, hp.wua_kb, hp.wua_severity, hp.wua_categories,
    hp.wua_description, hp.wua_support_url, hp.wua_revision_number,
    hp.wua_date_installed, hp.last_checked,
    p.name AS pkg_name, p.description AS pkg_description
FROM host_packages hp
JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = $1
  AND hp.wua_guid IS NOT NULL
ORDER BY hp.needs_update DESC, hp.is_security_update DESC, p.name ASC;

-- name: GetHostWindowsUpdatesReadSize :one
-- How many rows GetHostWindowsUpdates reads, and the bytes of their texts.
SELECT COUNT(*)::bigint AS row_count, COALESCE(SUM(COALESCE(octet_length(hp.wua_description), 0) + COALESCE(octet_length(hp.wua_support_url), 0)
    + COALESCE(octet_length(hp.wua_categories::text), 0) + COALESCE(octet_length(p.description), 0)), 0)::bigint AS text_bytes
FROM host_packages hp
JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = $1
  AND hp.wua_guid IS NOT NULL;

-- name: CountWindowsUpdatesByHostID :one
-- Counts pending Windows Updates for a host (for dashboard/stats).
SELECT
    COUNT(*) FILTER (WHERE needs_update = true)::int                          AS pending_count,
    COUNT(*) FILTER (WHERE needs_update = true AND is_security_update = true)::int AS security_count,
    COUNT(*) FILTER (WHERE needs_update = false)::int                         AS installed_count
FROM host_packages
WHERE host_id = $1 AND wua_guid IS NOT NULL;

-- name: ListPendingWindowsPatchability :many
-- What Patch all takes and leaves out on a Windows host is decided from these rows by store.patchAllLeftOut.
SELECT h.agent_version,
    (CASE WHEN h.os_type ILIKE '%windows%'
        THEN hp.needs_update AND (hp.wua_guid IS NOT NULL OR hp.winget_id IS NOT NULL) AND NOT COALESCE(hp.winget_pinned, false) AND NOT COALESCE(hp.winget_store_app, false)
        ELSE hp.needs_update END)::boolean AS patchable,
    (CASE
        WHEN COALESCE(hp.winget_pinned, false) THEN 'winget_pinned'
        WHEN COALESCE(hp.winget_store_app, false) THEN 'store_app'
        WHEN hp.wua_guid IS NULL AND hp.winget_id IS NULL THEN 'no_winget_id'
        ELSE ''
    END)::text AS not_patchable_reason,
    (CASE WHEN hp.wua_guid IS NOT NULL THEN 'wua' WHEN hp.winget_id IS NOT NULL THEN 'winget' ELSE '' END)::text AS patch_source,
    COALESCE(hp.wua_browse_only, false)::boolean AS wua_browse_only,
    COALESCE(hp.wua_update_type, '')::text AS wua_update_type,
    (hp.wua_update_type IS NOT DISTINCT FROM 'FeatureUpgrade' OR COALESCE(hp.wua_categories @> '["Upgrades"]'::jsonb, false))::boolean AS is_feature_upgrade
FROM host_packages hp
JOIN hosts h ON h.id = hp.host_id
WHERE hp.host_id = $1 AND hp.needs_update;
