-- name: GetDashboardStats :one
WITH host_counts AS (
    SELECT
        COUNT(*)::int AS total_hosts,
        -- Must match the effective_status = 'inactive' predicate the
        -- filter=inactive host list uses, otherwise the count and the list it
        -- links to disagree.
        COUNT(*) FILTER (WHERE (status = 'active' AND last_update < $1) OR status = 'inactive')::int AS errored_hosts,
        COUNT(*) FILTER (WHERE status = 'active' AND last_update < $2)::int AS offline_hosts,
        COUNT(*) FILTER (WHERE needs_reboot = true)::int AS hosts_needing_reboot,
        -- Hosts we have actually received packages from. "Up to date" is
        -- derived from this, not from total_hosts, so a host we know nothing
        -- about is never reported as healthy.
        --
        -- An EXISTS semi-join, not COUNT(DISTINCT host_id) over host_packages:
        -- the latter reads every row in the table (1.25M at 1k hosts, 55 ms)
        -- to rediscover something 1000 index probes answer in 2 ms, and it
        -- scales with package rows rather than host count. It also rides the
        -- scan of hosts this CTE is already doing.
        COUNT(*) FILTER (WHERE EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id
        ))::int AS hosts_with_package_data
    FROM hosts
),
hp_package_counts AS (
    SELECT
        COALESCE((
            SELECT COUNT(*)::int
            FROM (
                SELECT hp.host_id
                FROM host_packages hp
                WHERE hp.needs_update = true
                GROUP BY hp.host_id
            ) hosts_with_updates
        ), 0)::int AS hosts_needing_updates,
        COALESCE((
            SELECT COUNT(*)::int
            FROM (
                SELECT hp.package_id
                FROM host_packages hp
                WHERE hp.needs_update = true
                GROUP BY hp.package_id
            ) outdated_packages
        ), 0)::int AS total_outdated_packages,
        COALESCE((
            SELECT COUNT(*)::int
            FROM (
                SELECT hp.package_id
                FROM host_packages hp
                WHERE hp.needs_update = true AND hp.is_security_update = true
                GROUP BY hp.package_id
            ) security_packages
        ), 0)::int AS security_updates
)
SELECT
    hc.total_hosts,
    hpc.hosts_needing_updates,
    hpc.total_outdated_packages,
    hc.errored_hosts,
    hpc.security_updates,
    hc.offline_hosts,
    hc.hosts_needing_reboot,
    (SELECT COUNT(*)::int FROM host_groups),
    (SELECT COUNT(*)::int FROM users),
    (SELECT COUNT(*)::int FROM repositories),
    hc.hosts_with_package_data
FROM host_counts hc
CROSS JOIN hp_package_counts hpc;

-- name: GetOSDistribution :many
SELECT os_type as name, COUNT(*)::int as count FROM hosts WHERE status = 'active' GROUP BY os_type;

-- name: GetOSDistributionByTypeAndVersion :many
SELECT os_type, os_version,
    (os_type || ' ' || os_version)::text as name,
    COUNT(*)::int as count
FROM hosts
WHERE status = 'active'
GROUP BY os_type, os_version
ORDER BY count DESC, os_type, os_version;

-- name: GetHostsWithCounts :many
-- Paginated host list for the Hosts UI. Filtering and ordering happen
-- over the full matching set, then LIMIT/OFFSET selects the current page.
-- That keeps header sorting correct across all hosts, not just the page
-- already loaded in the browser.
WITH base_hosts AS (
    SELECT h.id, h.machine_id, h.friendly_name, h.hostname, h.ip, h.os_type, h.os_version,
        h.status, h.agent_version, h.auto_update, h.notes, h.api_id,
        h.needs_reboot, h.reboot_reason, h.system_uptime, h.boot_time, h.docker_enabled, h.compliance_enabled, h.compliance_on_demand_only,
        h.last_update,
        h.config_version, h.reported_host_id, (h.reported_host_id IS NOT NULL AND h.reported_host_id <> h.id)::boolean AS host_id_mismatch, h.identity_conflict_at, h.agent_permissions,
        h.report_rejected_at, h.report_rejected_reason, h.read_only_at,
        h.compliance_scanner_status->'scanner_info'->>'ssg_version' as ssg_version,
        COALESCE((
            SELECT MIN(hg.name)
            FROM host_group_memberships hgm
            JOIN host_groups hg ON hg.id = hgm.host_group_id
            WHERE hgm.host_id = h.id
        ), '')::text AS first_group_name
    FROM hosts h
    WHERE (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR h.ip ILIKE '%' || sqlc.narg('search') || '%' OR h.os_type ILIKE '%' || sqlc.narg('search') || '%' OR h.notes ILIKE '%' || sqlc.narg('search') || '%'
        OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.external_id ILIKE '%' || sqlc.narg('search') || '%'))
    AND (
        sqlc.narg('group')::text IS NULL
        OR (sqlc.narg('group') = 'ungrouped' AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
        OR (sqlc.narg('group') != 'ungrouped' AND EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = sqlc.narg('group')))
    )
    AND (sqlc.narg('status')::text IS NULL OR h.status = sqlc.narg('status'))
    AND (sqlc.narg('os')::text IS NULL OR h.os_type ILIKE sqlc.narg('os'))
    AND (sqlc.narg('os_version')::text IS NULL OR h.os_version ILIKE sqlc.narg('os_version'))
    AND (
        sqlc.narg('filter')::text IS DISTINCT FROM 'selected'
        OR h.id = ANY(sqlc.arg('selected_ids')::text[])
    )
    AND (COALESCE(cardinality(sqlc.arg('f_os')::text[]), 0) = 0 OR lower(h.os_type) = ANY(sqlc.arg('f_os')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_os_version')::text[]), 0) = 0 OR COALESCE(h.os_version, '') = ANY(sqlc.arg('f_os_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_agent_version')::text[]), 0) = 0 OR COALESCE(h.agent_version, '') = ANY(sqlc.arg('f_agent_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_config_version')::text[]), 0) = 0 OR COALESCE(h.config_version, '') = ANY(sqlc.arg('f_config_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_ssg_version')::text[]), 0) = 0 OR COALESCE(h.compliance_scanner_status->'scanner_info'->>'ssg_version', '') = ANY(sqlc.arg('f_ssg_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_auto_update')::boolean[]), 0) = 0 OR h.auto_update = ANY(sqlc.arg('f_auto_update')::boolean[]))
    AND (COALESCE(cardinality(sqlc.arg('f_needs_reboot')::boolean[]), 0) = 0 OR COALESCE(h.needs_reboot, false) = ANY(sqlc.arg('f_needs_reboot')::boolean[]))
    AND (
        COALESCE(cardinality(sqlc.arg('f_group')::text[]), 0) = 0
        OR EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = ANY(sqlc.arg('f_group')::text[]))
        OR ('~none' = ANY(sqlc.arg('f_group')::text[]) AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
    )
    AND (
        COALESCE(cardinality(sqlc.arg('f_integrations')::text[]), 0) = 0
        OR ('docker' = ANY(sqlc.arg('f_integrations')::text[]) AND h.docker_enabled)
        OR ('compliance' = ANY(sqlc.arg('f_integrations')::text[]) AND h.compliance_enabled)
        OR ('none' = ANY(sqlc.arg('f_integrations')::text[]) AND NOT h.docker_enabled AND NOT h.compliance_enabled)
    )
    AND (sqlc.narg('f_name')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('f_name') || '%')
    AND (sqlc.narg('f_hostname')::text IS NULL OR (CASE WHEN sqlc.narg('f_hostname') = '' THEN COALESCE(h.hostname, '') = '' ELSE h.hostname ILIKE '%' || sqlc.narg('f_hostname') || '%' END))
    AND (sqlc.narg('f_ip')::text IS NULL OR (CASE WHEN sqlc.narg('f_ip') = '' THEN COALESCE(h.ip, '') = '' ELSE h.ip ILIKE '%' || sqlc.narg('f_ip') || '%' END))
    AND (sqlc.narg('f_notes')::text IS NULL OR (CASE WHEN sqlc.narg('f_notes') = '' THEN COALESCE(h.notes, '') = '' ELSE h.notes ILIKE '%' || sqlc.narg('f_notes') || '%' END))
    AND (sqlc.narg('hypervisor')::text IS NULL OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.node_host_id = sqlc.narg('hypervisor')))
    AND (sqlc.narg('guest_kind')::text IS NULL OR (CASE WHEN sqlc.narg('guest_kind') = 'none'
        THEN h.id NOT IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL)
        ELSE h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.kind = sqlc.narg('guest_kind')) END))
    AND (
        sqlc.narg('live_connection')::text IS NULL
        OR (h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[]))) = (sqlc.narg('live_connection') = 'connected')
    )
    AND (
        sqlc.narg('live_reporting')::text IS NULL
        OR sqlc.narg('live_reporting') = CASE
            WHEN h.status = 'pending' THEN 'awaiting'
            WHEN h.last_update >= (now() AT TIME ZONE 'UTC') - make_interval(mins => sqlc.arg('update_interval_minutes')::int) THEN 'reporting'
            WHEN h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'overdue'
            ELSE 'stale'
        END
    )
),
hp_counts AS (
    SELECT hp.host_id,
           COUNT(*) FILTER (WHERE hp.needs_update)::int                                AS updates_count,
           COUNT(*) FILTER (WHERE hp.needs_update AND hp.is_security_update)::int       AS security_count,
           COUNT(*)::int                                                               AS total_count
    FROM host_packages hp
    JOIN base_hosts bh ON bh.id = hp.host_id
    GROUP BY hp.host_id
),
enriched_hosts AS (
    SELECT bh.*,
           COALESCE(hp.updates_count, 0)::int AS updates_count,
           COALESCE(hp.security_count, 0)::int AS security_updates_count,
           COALESCE(hp.total_count, 0)::int AS total_packages_count,
           (bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp) AS is_stale,
           CASE
               WHEN bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp THEN 'inactive'
               ELSE bh.status
           END AS effective_status,
           ((CASE WHEN bh.docker_enabled THEN 1 ELSE 0 END) + (CASE WHEN bh.compliance_enabled THEN 1 ELSE 0 END))::int AS integrations_count,
           CASE
               WHEN bh.last_update IS NULL THEN 'stale'
               WHEN bh.last_update >= sqlc.arg('overdue_threshold')::timestamp THEN 'reporting'
               WHEN bh.last_update >= sqlc.arg('stale_threshold')::timestamp THEN 'overdue'
               ELSE 'stale'
           END AS reporting_state,
           CASE
               WHEN COALESCE(hp.security_count, 0) > 0 THEN 'security_required'
               WHEN COALESCE(hp.updates_count, 0) > 0 THEN 'updates_pending'
               ELSE 'up_to_date'
           END AS update_state
    FROM base_hosts bh
    LEFT JOIN hp_counts hp ON hp.host_id = bh.id
),
filtered_hosts AS (
    SELECT *
    FROM enriched_hosts
    WHERE (
        sqlc.narg('filter')::text IS NULL
        OR (sqlc.narg('filter') = 'needsUpdates' AND updates_count > 0)
        OR (sqlc.narg('filter') = 'inactive' AND effective_status = 'inactive')
        -- "Up to date" requires package data. A host we have never received
        -- packages from is not healthy, it is unknown: see filter 'awaitingData'.
        OR (sqlc.narg('filter') = 'upToDate' AND is_stale = false AND total_packages_count > 0 AND updates_count = 0)
        OR (sqlc.narg('filter') = 'awaitingData' AND total_packages_count = 0)
        OR (sqlc.narg('filter') = 'stale' AND is_stale = true)
        OR (sqlc.narg('filter') = 'selected')
    )
    AND (sqlc.arg('reboot_only')::boolean = false OR needs_reboot = true)
    AND (sqlc.arg('hide_stale')::boolean = false OR is_stale = false)
)
SELECT id, machine_id, friendly_name, hostname, ip, os_type, os_version,
    status, agent_version, auto_update, notes, api_id,
    needs_reboot, reboot_reason, system_uptime, boot_time, docker_enabled, compliance_enabled, compliance_on_demand_only,
    last_update, ssg_version, updates_count, security_updates_count, total_packages_count,
    reporting_state, update_state,
    config_version, reported_host_id, host_id_mismatch, identity_conflict_at, agent_permissions,
    report_rejected_at, report_rejected_reason, read_only_at
FROM filtered_hosts
ORDER BY
    CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN friendly_name END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'      AND sqlc.arg('sort_dir')::text = 'desc' THEN friendly_name END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'hostname'           AND sqlc.arg('sort_dir')::text = 'asc'  THEN hostname END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'hostname'           AND sqlc.arg('sort_dir')::text = 'desc' THEN hostname END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ip'                 AND sqlc.arg('sort_dir')::text = 'asc'  THEN ip END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ip'                 AND sqlc.arg('sort_dir')::text = 'desc' THEN ip END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'group'              AND sqlc.arg('sort_dir')::text = 'asc'  THEN first_group_name END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'group'              AND sqlc.arg('sort_dir')::text = 'desc' THEN first_group_name END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_type'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN os_type END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_type'            AND sqlc.arg('sort_dir')::text = 'desc' THEN os_type END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_version'         AND sqlc.arg('sort_dir')::text = 'asc'  THEN os_version END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_version'         AND sqlc.arg('sort_dir')::text = 'desc' THEN os_version END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN agent_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'      AND sqlc.arg('sort_dir')::text = 'desc' THEN agent_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'config_version'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN config_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'config_version'     AND sqlc.arg('sort_dir')::text = 'desc' THEN config_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'status'             AND sqlc.arg('sort_dir')::text = 'asc'  THEN effective_status END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'status'             AND sqlc.arg('sort_dir')::text = 'desc' THEN effective_status END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'updates'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN updates_count END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'updates'            AND sqlc.arg('sort_dir')::text = 'desc' THEN updates_count END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'security_updates'   AND sqlc.arg('sort_dir')::text = 'asc'  THEN security_updates_count END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'security_updates'   AND sqlc.arg('sort_dir')::text = 'desc' THEN security_updates_count END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'       AND sqlc.arg('sort_dir')::text = 'asc'  THEN needs_reboot END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'       AND sqlc.arg('sort_dir')::text = 'desc' THEN needs_reboot END DESC,
    -- 'uptime' sorts by boot_time with the direction inverted: longest uptime
    -- means earliest boot_time, so a "longest first" (desc) request maps to
    -- ORDER BY boot_time ASC. NULLS LAST keeps unreported hosts at the bottom
    -- regardless of direction.
    CASE WHEN sqlc.arg('sort_key')::text = 'uptime'             AND sqlc.arg('sort_dir')::text = 'asc'  THEN boot_time END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'uptime'             AND sqlc.arg('sort_dir')::text = 'desc' THEN boot_time END ASC  NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_update'        AND sqlc.arg('sort_dir')::text = 'asc'  THEN last_update END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_update'        AND sqlc.arg('sort_dir')::text = 'desc' THEN last_update END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'        AND sqlc.arg('sort_dir')::text = 'asc'  THEN ssg_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'        AND sqlc.arg('sort_dir')::text = 'desc' THEN ssg_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'notes'              AND sqlc.arg('sort_dir')::text = 'asc'  THEN notes END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'notes'              AND sqlc.arg('sort_dir')::text = 'desc' THEN notes END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'integrations'       AND sqlc.arg('sort_dir')::text = 'asc'  THEN integrations_count END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'integrations'       AND sqlc.arg('sort_dir')::text = 'desc' THEN integrations_count END DESC,
    -- Default sort (also the tiebreaker for every key above): newest activity first.
    last_update DESC NULLS LAST,
    id ASC -- stable ordering across paginated requests
LIMIT  sqlc.arg('row_limit')::int
OFFSET sqlc.arg('row_offset')::int;

-- name: GetHostsWithPageCounts :many
-- Fast path for host-column sorting: order/page hosts first, then aggregate
-- package counts only for the visible page. Package-count sorting uses
-- GetHostsWithCounts so the sort still applies across the full filtered set.
WITH base_hosts AS (
    SELECT h.id, h.machine_id, h.friendly_name, h.hostname, h.ip, h.os_type, h.os_version,
        h.status, h.agent_version, h.auto_update, h.notes, h.api_id,
        h.needs_reboot, h.reboot_reason, h.system_uptime, h.boot_time, h.docker_enabled, h.compliance_enabled, h.compliance_on_demand_only,
        h.last_update,
        h.config_version, h.reported_host_id, (h.reported_host_id IS NOT NULL AND h.reported_host_id <> h.id)::boolean AS host_id_mismatch, h.identity_conflict_at, h.agent_permissions,
        h.report_rejected_at, h.report_rejected_reason, h.read_only_at,
        h.compliance_scanner_status->'scanner_info'->>'ssg_version' as ssg_version,
        COALESCE((
            SELECT MIN(hg.name)
            FROM host_group_memberships hgm
            JOIN host_groups hg ON hg.id = hgm.host_group_id
            WHERE hgm.host_id = h.id
        ), '')::text AS first_group_name,
        (h.status = 'active' AND h.last_update < sqlc.arg('stale_threshold')::timestamp) AS is_stale,
        CASE
            WHEN h.status = 'active' AND h.last_update < sqlc.arg('stale_threshold')::timestamp THEN 'inactive'
            ELSE h.status
        END AS effective_status,
        ((CASE WHEN h.docker_enabled THEN 1 ELSE 0 END) + (CASE WHEN h.compliance_enabled THEN 1 ELSE 0 END))::int AS integrations_count,
        CASE
            WHEN h.last_update IS NULL THEN 'stale'
            WHEN h.last_update >= sqlc.arg('overdue_threshold')::timestamp THEN 'reporting'
            WHEN h.last_update >= sqlc.arg('stale_threshold')::timestamp THEN 'overdue'
            ELSE 'stale'
        END AS reporting_state,
        lp.completed_at AS last_patched_at,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_patch_status' THEN (
            SELECT pr.status FROM patch_runs pr
            WHERE pr.host_id = h.id AND NOT pr.dry_run
            ORDER BY pr.created_at DESC, pr.id DESC
            LIMIT 1
        ) END AS last_patch_status
    FROM hosts h
    LEFT JOIN (
        SELECT pr.host_id, MAX(pr.completed_at) AS completed_at
        FROM patch_runs pr
        WHERE sqlc.arg('sort_key')::text = 'last_patched' AND pr.status = 'completed' AND NOT pr.dry_run
        GROUP BY pr.host_id
    ) lp ON lp.host_id = h.id
    WHERE (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR h.ip ILIKE '%' || sqlc.narg('search') || '%' OR h.os_type ILIKE '%' || sqlc.narg('search') || '%' OR h.notes ILIKE '%' || sqlc.narg('search') || '%'
        OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.external_id ILIKE '%' || sqlc.narg('search') || '%'))
    AND (
        sqlc.narg('group')::text IS NULL
        OR (sqlc.narg('group') = 'ungrouped' AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
        OR (sqlc.narg('group') != 'ungrouped' AND EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = sqlc.narg('group')))
    )
    AND (sqlc.narg('status')::text IS NULL OR h.status = sqlc.narg('status'))
    AND (sqlc.narg('os')::text IS NULL OR h.os_type ILIKE sqlc.narg('os'))
    AND (sqlc.narg('os_version')::text IS NULL OR h.os_version ILIKE sqlc.narg('os_version'))
    AND (
        sqlc.narg('filter')::text IS DISTINCT FROM 'selected'
        OR h.id = ANY(sqlc.arg('selected_ids')::text[])
    )
    AND (COALESCE(cardinality(sqlc.arg('f_os')::text[]), 0) = 0 OR lower(h.os_type) = ANY(sqlc.arg('f_os')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_os_version')::text[]), 0) = 0 OR COALESCE(h.os_version, '') = ANY(sqlc.arg('f_os_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_agent_version')::text[]), 0) = 0 OR COALESCE(h.agent_version, '') = ANY(sqlc.arg('f_agent_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_config_version')::text[]), 0) = 0 OR COALESCE(h.config_version, '') = ANY(sqlc.arg('f_config_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_ssg_version')::text[]), 0) = 0 OR COALESCE(h.compliance_scanner_status->'scanner_info'->>'ssg_version', '') = ANY(sqlc.arg('f_ssg_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_auto_update')::boolean[]), 0) = 0 OR h.auto_update = ANY(sqlc.arg('f_auto_update')::boolean[]))
    AND (COALESCE(cardinality(sqlc.arg('f_needs_reboot')::boolean[]), 0) = 0 OR COALESCE(h.needs_reboot, false) = ANY(sqlc.arg('f_needs_reboot')::boolean[]))
    AND (
        COALESCE(cardinality(sqlc.arg('f_group')::text[]), 0) = 0
        OR EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = ANY(sqlc.arg('f_group')::text[]))
        OR ('~none' = ANY(sqlc.arg('f_group')::text[]) AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
    )
    AND (
        COALESCE(cardinality(sqlc.arg('f_integrations')::text[]), 0) = 0
        OR ('docker' = ANY(sqlc.arg('f_integrations')::text[]) AND h.docker_enabled)
        OR ('compliance' = ANY(sqlc.arg('f_integrations')::text[]) AND h.compliance_enabled)
        OR ('none' = ANY(sqlc.arg('f_integrations')::text[]) AND NOT h.docker_enabled AND NOT h.compliance_enabled)
    )
    AND (sqlc.narg('f_name')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('f_name') || '%')
    AND (sqlc.narg('f_hostname')::text IS NULL OR (CASE WHEN sqlc.narg('f_hostname') = '' THEN COALESCE(h.hostname, '') = '' ELSE h.hostname ILIKE '%' || sqlc.narg('f_hostname') || '%' END))
    AND (sqlc.narg('f_ip')::text IS NULL OR (CASE WHEN sqlc.narg('f_ip') = '' THEN COALESCE(h.ip, '') = '' ELSE h.ip ILIKE '%' || sqlc.narg('f_ip') || '%' END))
    AND (sqlc.narg('f_notes')::text IS NULL OR (CASE WHEN sqlc.narg('f_notes') = '' THEN COALESCE(h.notes, '') = '' ELSE h.notes ILIKE '%' || sqlc.narg('f_notes') || '%' END))
    AND (sqlc.narg('hypervisor')::text IS NULL OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.node_host_id = sqlc.narg('hypervisor')))
    AND (sqlc.narg('guest_kind')::text IS NULL OR (CASE WHEN sqlc.narg('guest_kind') = 'none'
        THEN h.id NOT IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL)
        ELSE h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.kind = sqlc.narg('guest_kind')) END))
    AND (
        sqlc.narg('live_connection')::text IS NULL
        OR (h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[]))) = (sqlc.narg('live_connection') = 'connected')
    )
    AND (
        sqlc.narg('live_reporting')::text IS NULL
        OR sqlc.narg('live_reporting') = CASE
            WHEN h.status = 'pending' THEN 'awaiting'
            WHEN h.last_update >= (now() AT TIME ZONE 'UTC') - make_interval(mins => sqlc.arg('update_interval_minutes')::int) THEN 'reporting'
            WHEN h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'overdue'
            ELSE 'stale'
        END
    )
),
filtered_hosts AS (
    SELECT *
    FROM base_hosts bh
    WHERE (
        sqlc.narg('filter')::text IS NULL
        OR (sqlc.narg('filter') = 'needsUpdates' AND EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = bh.id AND hp.needs_update
        ))
        OR (sqlc.narg('filter') = 'inactive' AND bh.effective_status = 'inactive')
        OR (sqlc.narg('filter') = 'upToDate' AND bh.is_stale = false AND EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = bh.id
        ) AND NOT EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = bh.id AND hp.needs_update
        ))
        OR (sqlc.narg('filter') = 'awaitingData' AND NOT EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = bh.id
        ))
        OR (sqlc.narg('filter') = 'stale' AND bh.is_stale = true)
        OR (sqlc.narg('filter') = 'selected')
    )
    AND (sqlc.arg('reboot_only')::boolean = false OR bh.needs_reboot = true)
    AND (sqlc.arg('hide_stale')::boolean = false OR bh.is_stale = false)
),
ordered_page AS (
    SELECT *
    FROM filtered_hosts
    ORDER BY
        CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'    AND sqlc.arg('sort_dir')::text = 'asc'  THEN friendly_name END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'    AND sqlc.arg('sort_dir')::text = 'desc' THEN friendly_name END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'hostname'         AND sqlc.arg('sort_dir')::text = 'asc'  THEN hostname END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'hostname'         AND sqlc.arg('sort_dir')::text = 'desc' THEN hostname END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'ip'               AND sqlc.arg('sort_dir')::text = 'asc'  THEN ip END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'ip'               AND sqlc.arg('sort_dir')::text = 'desc' THEN ip END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'group'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN first_group_name END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'group'            AND sqlc.arg('sort_dir')::text = 'desc' THEN first_group_name END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'os_type'          AND sqlc.arg('sort_dir')::text = 'asc'  THEN os_type END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'os_type'          AND sqlc.arg('sort_dir')::text = 'desc' THEN os_type END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'os_version'       AND sqlc.arg('sort_dir')::text = 'asc'  THEN os_version END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'os_version'       AND sqlc.arg('sort_dir')::text = 'desc' THEN os_version END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'    AND sqlc.arg('sort_dir')::text = 'asc'  THEN agent_version END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'    AND sqlc.arg('sort_dir')::text = 'desc' THEN agent_version END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'config_version'   AND sqlc.arg('sort_dir')::text = 'asc'  THEN config_version END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'config_version'   AND sqlc.arg('sort_dir')::text = 'desc' THEN config_version END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'status'           AND sqlc.arg('sort_dir')::text = 'asc'  THEN effective_status END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'status'           AND sqlc.arg('sort_dir')::text = 'desc' THEN effective_status END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN needs_reboot END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'     AND sqlc.arg('sort_dir')::text = 'desc' THEN needs_reboot END DESC,
        -- See note above on the GetHostsWithCounts ORDER BY: 'uptime' sorts by
        -- boot_time with direction inverted (longest uptime = earliest boot).
        CASE WHEN sqlc.arg('sort_key')::text = 'uptime'           AND sqlc.arg('sort_dir')::text = 'asc'  THEN boot_time END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'uptime'           AND sqlc.arg('sort_dir')::text = 'desc' THEN boot_time END ASC  NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_update'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN last_update END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_update'      AND sqlc.arg('sort_dir')::text = 'desc' THEN last_update END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN ssg_version END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'      AND sqlc.arg('sort_dir')::text = 'desc' THEN ssg_version END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'notes'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN notes END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'notes'            AND sqlc.arg('sort_dir')::text = 'desc' THEN notes END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'integrations'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN integrations_count END ASC,
        CASE WHEN sqlc.arg('sort_key')::text = 'integrations'     AND sqlc.arg('sort_dir')::text = 'desc' THEN integrations_count END DESC,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_patched'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN last_patched_at END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_patched'     AND sqlc.arg('sort_dir')::text = 'desc' THEN last_patched_at END DESC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_patch_status'AND sqlc.arg('sort_dir')::text = 'asc'  THEN last_patch_status END ASC NULLS LAST,
        CASE WHEN sqlc.arg('sort_key')::text = 'last_patch_status'AND sqlc.arg('sort_dir')::text = 'desc' THEN last_patch_status END DESC NULLS LAST,
        last_update DESC NULLS LAST,
        id ASC
    LIMIT  sqlc.arg('row_limit')::int
    OFFSET sqlc.arg('row_offset')::int
)
SELECT op.id, op.machine_id, op.friendly_name, op.hostname, op.ip, op.os_type, op.os_version,
    op.status, op.agent_version, op.auto_update, op.notes, op.api_id,
    op.needs_reboot, op.reboot_reason, op.system_uptime, op.boot_time, op.docker_enabled, op.compliance_enabled, op.compliance_on_demand_only,
    op.last_update, op.ssg_version,
    op.config_version, op.reported_host_id, op.host_id_mismatch, op.identity_conflict_at, op.agent_permissions,
    op.report_rejected_at, op.report_rejected_reason, op.read_only_at,
    COALESCE(pc.updates_count, 0)::int AS updates_count,
    COALESCE(pc.security_count, 0)::int AS security_updates_count,
    COALESCE(pc.total_count, 0)::int AS total_packages_count,
    op.reporting_state,
    CASE
        WHEN COALESCE(pc.security_count, 0) > 0 THEN 'security_required'
        WHEN COALESCE(pc.updates_count, 0) > 0 THEN 'updates_pending'
        ELSE 'up_to_date'
    END AS update_state
FROM ordered_page op
LEFT JOIN LATERAL (
    SELECT COUNT(*) FILTER (WHERE hp.needs_update)::int                          AS updates_count,
           COUNT(*) FILTER (WHERE hp.needs_update AND hp.is_security_update)::int AS security_count,
           COUNT(*)::int                                                         AS total_count
    FROM host_packages hp
    WHERE hp.host_id = op.id
) pc ON true
ORDER BY
    CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'    AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.friendly_name END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'friendly_name'    AND sqlc.arg('sort_dir')::text = 'desc' THEN op.friendly_name END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'hostname'         AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.hostname END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'hostname'         AND sqlc.arg('sort_dir')::text = 'desc' THEN op.hostname END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ip'               AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.ip END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ip'               AND sqlc.arg('sort_dir')::text = 'desc' THEN op.ip END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'group'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.first_group_name END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'group'            AND sqlc.arg('sort_dir')::text = 'desc' THEN op.first_group_name END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_type'          AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.os_type END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_type'          AND sqlc.arg('sort_dir')::text = 'desc' THEN op.os_type END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_version'       AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.os_version END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'os_version'       AND sqlc.arg('sort_dir')::text = 'desc' THEN op.os_version END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'    AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.agent_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'agent_version'    AND sqlc.arg('sort_dir')::text = 'desc' THEN op.agent_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'config_version'   AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.config_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'config_version'   AND sqlc.arg('sort_dir')::text = 'desc' THEN op.config_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'status'           AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.effective_status END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'status'           AND sqlc.arg('sort_dir')::text = 'desc' THEN op.effective_status END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.needs_reboot END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'needs_reboot'     AND sqlc.arg('sort_dir')::text = 'desc' THEN op.needs_reboot END DESC,
    -- Inverted direction: longest uptime = earliest boot_time.
    CASE WHEN sqlc.arg('sort_key')::text = 'uptime'           AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.boot_time END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'uptime'           AND sqlc.arg('sort_dir')::text = 'desc' THEN op.boot_time END ASC  NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_update'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.last_update END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_update'      AND sqlc.arg('sort_dir')::text = 'desc' THEN op.last_update END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'      AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.ssg_version END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'ssg_version'      AND sqlc.arg('sort_dir')::text = 'desc' THEN op.ssg_version END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'notes'            AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.notes END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'notes'            AND sqlc.arg('sort_dir')::text = 'desc' THEN op.notes END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'integrations'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.integrations_count END ASC,
    CASE WHEN sqlc.arg('sort_key')::text = 'integrations'     AND sqlc.arg('sort_dir')::text = 'desc' THEN op.integrations_count END DESC,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_patched'     AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.last_patched_at END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_patched'     AND sqlc.arg('sort_dir')::text = 'desc' THEN op.last_patched_at END DESC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_patch_status'AND sqlc.arg('sort_dir')::text = 'asc'  THEN op.last_patch_status END ASC NULLS LAST,
    CASE WHEN sqlc.arg('sort_key')::text = 'last_patch_status'AND sqlc.arg('sort_dir')::text = 'desc' THEN op.last_patch_status END DESC NULLS LAST,
    op.last_update DESC NULLS LAST,
    op.id ASC;

-- name: GetHostsLastPatch :many
-- Hosts without a real run are left out. The completed runs are joined and grouped, not looked up per host:
-- a per-host MAX reads the whole completed index for each host that was never patched.
WITH page AS (
    SELECT unnest(sqlc.arg('host_ids')::text[]) AS host_id
),
patched AS (
    SELECT pr.host_id, MAX(pr.completed_at)::timestamp AS completed_at
    FROM page
    JOIN patch_runs pr ON pr.host_id = page.host_id
    WHERE pr.status = 'completed' AND NOT pr.dry_run
    GROUP BY pr.host_id
)
SELECT lr.host_id, patched.completed_at AS last_patched_at, lr.id AS run_id, lr.status, lr.scheduled_at,
    (lr.agent_end_pending AND lr.status IN ('running', 'cancelled'))::boolean AS stopping
FROM page
JOIN LATERAL (
    SELECT pr.host_id, pr.id, pr.status, pr.scheduled_at, pr.agent_end_pending
    FROM patch_runs pr
    WHERE pr.host_id = page.host_id AND NOT pr.dry_run
    ORDER BY pr.created_at DESC, pr.id DESC
    LIMIT 1
) lr ON true
LEFT JOIN patched ON patched.host_id = lr.host_id;

-- name: CountHostsForList :one
-- Total count matching the same filter set as GetHostsWithCounts. Used by
-- the paginated UI so it can render "Showing X-Y of Z" and a correct page
-- count.
WITH base_hosts AS (
    SELECT h.id, h.status, h.last_update, h.needs_reboot
    FROM hosts h
    WHERE (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR h.ip ILIKE '%' || sqlc.narg('search') || '%' OR h.os_type ILIKE '%' || sqlc.narg('search') || '%' OR h.notes ILIKE '%' || sqlc.narg('search') || '%'
        OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.external_id ILIKE '%' || sqlc.narg('search') || '%'))
    AND (
        sqlc.narg('group')::text IS NULL
        OR (sqlc.narg('group') = 'ungrouped' AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
        OR (sqlc.narg('group') != 'ungrouped' AND EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = sqlc.narg('group')))
    )
    AND (sqlc.narg('status')::text IS NULL OR h.status = sqlc.narg('status'))
    AND (sqlc.narg('os')::text IS NULL OR h.os_type ILIKE sqlc.narg('os'))
    AND (sqlc.narg('os_version')::text IS NULL OR h.os_version ILIKE sqlc.narg('os_version'))
    AND (
        sqlc.narg('filter')::text IS DISTINCT FROM 'selected'
        OR h.id = ANY(sqlc.arg('selected_ids')::text[])
    )
    AND (COALESCE(cardinality(sqlc.arg('f_os')::text[]), 0) = 0 OR lower(h.os_type) = ANY(sqlc.arg('f_os')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_os_version')::text[]), 0) = 0 OR COALESCE(h.os_version, '') = ANY(sqlc.arg('f_os_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_agent_version')::text[]), 0) = 0 OR COALESCE(h.agent_version, '') = ANY(sqlc.arg('f_agent_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_config_version')::text[]), 0) = 0 OR COALESCE(h.config_version, '') = ANY(sqlc.arg('f_config_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_ssg_version')::text[]), 0) = 0 OR COALESCE(h.compliance_scanner_status->'scanner_info'->>'ssg_version', '') = ANY(sqlc.arg('f_ssg_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_auto_update')::boolean[]), 0) = 0 OR h.auto_update = ANY(sqlc.arg('f_auto_update')::boolean[]))
    AND (COALESCE(cardinality(sqlc.arg('f_needs_reboot')::boolean[]), 0) = 0 OR COALESCE(h.needs_reboot, false) = ANY(sqlc.arg('f_needs_reboot')::boolean[]))
    AND (
        COALESCE(cardinality(sqlc.arg('f_group')::text[]), 0) = 0
        OR EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = ANY(sqlc.arg('f_group')::text[]))
        OR ('~none' = ANY(sqlc.arg('f_group')::text[]) AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
    )
    AND (
        COALESCE(cardinality(sqlc.arg('f_integrations')::text[]), 0) = 0
        OR ('docker' = ANY(sqlc.arg('f_integrations')::text[]) AND h.docker_enabled)
        OR ('compliance' = ANY(sqlc.arg('f_integrations')::text[]) AND h.compliance_enabled)
        OR ('none' = ANY(sqlc.arg('f_integrations')::text[]) AND NOT h.docker_enabled AND NOT h.compliance_enabled)
    )
    AND (sqlc.narg('f_name')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('f_name') || '%')
    AND (sqlc.narg('f_hostname')::text IS NULL OR (CASE WHEN sqlc.narg('f_hostname') = '' THEN COALESCE(h.hostname, '') = '' ELSE h.hostname ILIKE '%' || sqlc.narg('f_hostname') || '%' END))
    AND (sqlc.narg('f_ip')::text IS NULL OR (CASE WHEN sqlc.narg('f_ip') = '' THEN COALESCE(h.ip, '') = '' ELSE h.ip ILIKE '%' || sqlc.narg('f_ip') || '%' END))
    AND (sqlc.narg('f_notes')::text IS NULL OR (CASE WHEN sqlc.narg('f_notes') = '' THEN COALESCE(h.notes, '') = '' ELSE h.notes ILIKE '%' || sqlc.narg('f_notes') || '%' END))
    AND (sqlc.narg('hypervisor')::text IS NULL OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.node_host_id = sqlc.narg('hypervisor')))
    AND (sqlc.narg('guest_kind')::text IS NULL OR (CASE WHEN sqlc.narg('guest_kind') = 'none'
        THEN h.id NOT IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL)
        ELSE h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.kind = sqlc.narg('guest_kind')) END))
    AND (
        sqlc.narg('live_connection')::text IS NULL
        OR (h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[]))) = (sqlc.narg('live_connection') = 'connected')
    )
    AND (
        sqlc.narg('live_reporting')::text IS NULL
        OR sqlc.narg('live_reporting') = CASE
            WHEN h.status = 'pending' THEN 'awaiting'
            WHEN h.last_update >= (now() AT TIME ZONE 'UTC') - make_interval(mins => sqlc.arg('update_interval_minutes')::int) THEN 'reporting'
            WHEN h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'overdue'
            ELSE 'stale'
        END
    )
),
filtered_hosts AS (
    SELECT bh.id,
           (bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp) AS is_stale,
           CASE
               WHEN bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp THEN 'inactive'
               ELSE bh.status
           END AS effective_status,
           bh.needs_reboot
    FROM base_hosts bh
)
SELECT COUNT(*)::int
FROM filtered_hosts
WHERE (
    sqlc.narg('filter')::text IS NULL
    OR (sqlc.narg('filter') = 'needsUpdates' AND EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id AND hp.needs_update
    ))
    OR (sqlc.narg('filter') = 'inactive' AND effective_status = 'inactive')
    OR (sqlc.narg('filter') = 'upToDate' AND is_stale = false AND EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id
    ) AND NOT EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id AND hp.needs_update
    ))
    OR (sqlc.narg('filter') = 'awaitingData' AND NOT EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id
    ))
    OR (sqlc.narg('filter') = 'stale' AND is_stale = true)
    OR (sqlc.narg('filter') = 'selected')
)
AND (sqlc.arg('reboot_only')::boolean = false OR needs_reboot = true)
AND (sqlc.arg('hide_stale')::boolean = false OR is_stale = false);

-- name: GetHostColumnFacet :many
-- Distinct values of one host column with their counts, under the same
-- filter set as CountHostsForList. The caller clears the column's own filter.
WITH base_hosts AS (
    SELECT h.id, h.api_id, h.status, h.last_update, h.needs_reboot, h.os_type, h.os_version, h.agent_version,
        h.config_version, h.auto_update, h.docker_enabled, h.compliance_enabled,
        h.compliance_scanner_status->'scanner_info'->>'ssg_version' AS ssg_version
    FROM hosts h
    WHERE (sqlc.narg('search')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR h.hostname ILIKE '%' || sqlc.narg('search') || '%' OR h.ip ILIKE '%' || sqlc.narg('search') || '%' OR h.os_type ILIKE '%' || sqlc.narg('search') || '%' OR h.notes ILIKE '%' || sqlc.narg('search') || '%'
        OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.external_id ILIKE '%' || sqlc.narg('search') || '%'))
    AND (
        sqlc.narg('group')::text IS NULL
        OR (sqlc.narg('group') = 'ungrouped' AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
        OR (sqlc.narg('group') != 'ungrouped' AND EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = sqlc.narg('group')))
    )
    AND (sqlc.narg('status')::text IS NULL OR h.status = sqlc.narg('status'))
    AND (sqlc.narg('os')::text IS NULL OR h.os_type ILIKE sqlc.narg('os'))
    AND (sqlc.narg('os_version')::text IS NULL OR h.os_version ILIKE sqlc.narg('os_version'))
    AND (
        sqlc.narg('filter')::text IS DISTINCT FROM 'selected'
        OR h.id = ANY(sqlc.arg('selected_ids')::text[])
    )
    AND (COALESCE(cardinality(sqlc.arg('f_os')::text[]), 0) = 0 OR lower(h.os_type) = ANY(sqlc.arg('f_os')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_os_version')::text[]), 0) = 0 OR COALESCE(h.os_version, '') = ANY(sqlc.arg('f_os_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_agent_version')::text[]), 0) = 0 OR COALESCE(h.agent_version, '') = ANY(sqlc.arg('f_agent_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_config_version')::text[]), 0) = 0 OR COALESCE(h.config_version, '') = ANY(sqlc.arg('f_config_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_ssg_version')::text[]), 0) = 0 OR COALESCE(h.compliance_scanner_status->'scanner_info'->>'ssg_version', '') = ANY(sqlc.arg('f_ssg_version')::text[]))
    AND (COALESCE(cardinality(sqlc.arg('f_auto_update')::boolean[]), 0) = 0 OR h.auto_update = ANY(sqlc.arg('f_auto_update')::boolean[]))
    AND (COALESCE(cardinality(sqlc.arg('f_needs_reboot')::boolean[]), 0) = 0 OR COALESCE(h.needs_reboot, false) = ANY(sqlc.arg('f_needs_reboot')::boolean[]))
    AND (
        COALESCE(cardinality(sqlc.arg('f_group')::text[]), 0) = 0
        OR EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id AND hgm.host_group_id = ANY(sqlc.arg('f_group')::text[]))
        OR ('~none' = ANY(sqlc.arg('f_group')::text[]) AND NOT EXISTS (SELECT 1 FROM host_group_memberships hgm WHERE hgm.host_id = h.id))
    )
    AND (
        COALESCE(cardinality(sqlc.arg('f_integrations')::text[]), 0) = 0
        OR ('docker' = ANY(sqlc.arg('f_integrations')::text[]) AND h.docker_enabled)
        OR ('compliance' = ANY(sqlc.arg('f_integrations')::text[]) AND h.compliance_enabled)
        OR ('none' = ANY(sqlc.arg('f_integrations')::text[]) AND NOT h.docker_enabled AND NOT h.compliance_enabled)
    )
    AND (sqlc.narg('f_name')::text IS NULL OR h.friendly_name ILIKE '%' || sqlc.narg('f_name') || '%')
    AND (sqlc.narg('f_hostname')::text IS NULL OR (CASE WHEN sqlc.narg('f_hostname') = '' THEN COALESCE(h.hostname, '') = '' ELSE h.hostname ILIKE '%' || sqlc.narg('f_hostname') || '%' END))
    AND (sqlc.narg('f_ip')::text IS NULL OR (CASE WHEN sqlc.narg('f_ip') = '' THEN COALESCE(h.ip, '') = '' ELSE h.ip ILIKE '%' || sqlc.narg('f_ip') || '%' END))
    AND (sqlc.narg('f_notes')::text IS NULL OR (CASE WHEN sqlc.narg('f_notes') = '' THEN COALESCE(h.notes, '') = '' ELSE h.notes ILIKE '%' || sqlc.narg('f_notes') || '%' END))
    AND (sqlc.narg('hypervisor')::text IS NULL OR h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.node_host_id = sqlc.narg('hypervisor')))
    AND (sqlc.narg('guest_kind')::text IS NULL OR (CASE WHEN sqlc.narg('guest_kind') = 'none'
        THEN h.id NOT IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL)
        ELSE h.id IN (SELECT hl.host_id FROM host_hypervisor_links hl JOIN hypervisor_guests hg ON hg.id = hl.guest_id AND hg.gone_at IS NULL WHERE hg.kind = sqlc.narg('guest_kind')) END))
    AND (
        sqlc.narg('live_connection')::text IS NULL
        OR (h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[]))) = (sqlc.narg('live_connection') = 'connected')
    )
    AND (
        sqlc.narg('live_reporting')::text IS NULL
        OR sqlc.narg('live_reporting') = CASE
            WHEN h.status = 'pending' THEN 'awaiting'
            WHEN h.last_update >= (now() AT TIME ZONE 'UTC') - make_interval(mins => sqlc.arg('update_interval_minutes')::int) THEN 'reporting'
            WHEN h.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'overdue'
            ELSE 'stale'
        END
    )
),
filtered_hosts AS (
    SELECT bh.*,
           (bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp) AS is_stale,
           CASE
               WHEN bh.status = 'active' AND bh.last_update < sqlc.arg('stale_threshold')::timestamp THEN 'inactive'
               ELSE bh.status
           END AS effective_status
    FROM base_hosts bh
),
matching AS (
    SELECT *
    FROM filtered_hosts
    WHERE (
        sqlc.narg('filter')::text IS NULL
        OR (sqlc.narg('filter') = 'needsUpdates' AND EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id AND hp.needs_update
        ))
        OR (sqlc.narg('filter') = 'inactive' AND effective_status = 'inactive')
        OR (sqlc.narg('filter') = 'upToDate' AND is_stale = false AND EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id
        ) AND NOT EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id AND hp.needs_update
        ))
        OR (sqlc.narg('filter') = 'awaitingData' AND NOT EXISTS (
            SELECT 1 FROM host_packages hp WHERE hp.host_id = filtered_hosts.id
        ))
        OR (sqlc.narg('filter') = 'stale' AND is_stale = true)
        OR (sqlc.narg('filter') = 'selected')
    )
    AND (sqlc.arg('reboot_only')::boolean = false OR needs_reboot = true)
    AND (sqlc.arg('hide_stale')::boolean = false OR is_stale = false)
),
facet_values AS (
    SELECT CASE sqlc.arg('facet_column')::text
            WHEN 'os' THEN lower(m.os_type)
            WHEN 'os_version' THEN COALESCE(m.os_version, '')
            WHEN 'agent_version' THEN COALESCE(m.agent_version, '')
            WHEN 'config_version' THEN COALESCE(m.config_version, '')
            WHEN 'ssg_version' THEN COALESCE(m.ssg_version, '')
            WHEN 'auto_update' THEN m.auto_update::text
            WHEN 'needs_reboot' THEN COALESCE(m.needs_reboot, false)::text
            WHEN 'connection' THEN CASE WHEN m.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'connected' ELSE 'offline' END
            WHEN 'reporting' THEN CASE
                WHEN m.status = 'pending' THEN 'awaiting'
                WHEN m.last_update >= (now() AT TIME ZONE 'UTC') - make_interval(mins => sqlc.arg('update_interval_minutes')::int) THEN 'reporting'
                WHEN m.api_id IN (SELECT unnest(sqlc.arg('connected_api_ids')::text[])) THEN 'overdue'
                ELSE 'stale'
            END
        END AS value,
        NULL::text AS label
    FROM matching m
    WHERE sqlc.arg('facet_column')::text NOT IN ('group', 'integrations')
    UNION ALL
    SELECT COALESCE(hgm.host_group_id, '~none') AS value, COALESCE(hg.name, 'No group') AS label
    FROM matching m
    LEFT JOIN host_group_memberships hgm ON hgm.host_id = m.id
    LEFT JOIN host_groups hg ON hg.id = hgm.host_group_id
    WHERE sqlc.arg('facet_column')::text = 'group'
    UNION ALL
    SELECT x.value, NULL::text AS label
    FROM matching m
    CROSS JOIN LATERAL (VALUES
        (CASE WHEN m.docker_enabled THEN 'docker' END),
        (CASE WHEN m.compliance_enabled THEN 'compliance' END),
        (CASE WHEN NOT m.docker_enabled AND NOT m.compliance_enabled THEN 'none' END)
    ) AS x(value)
    WHERE sqlc.arg('facet_column')::text = 'integrations' AND x.value IS NOT NULL
)
SELECT fv.value::text AS value,
       COUNT(*)::int AS count,
       (COUNT(*) OVER ())::int AS distinct_count
FROM facet_values fv
WHERE fv.value IS NOT NULL
  AND (sqlc.narg('facet_search')::text IS NULL OR COALESCE(fv.label, fv.value) ILIKE '%' || sqlc.narg('facet_search') || '%')
GROUP BY fv.value
ORDER BY COUNT(*) DESC, fv.value ASC
LIMIT sqlc.arg('facet_limit')::int;

-- name: GetHostCounts :one
-- Cheap host-only counts for the sidebar / navbar widgets. Replaces the
-- old pattern of fetching the entire host list and computing counts in
-- the browser. $1 = stale threshold, $2 = down threshold (timestamps).
SELECT
    COUNT(*)::int                                                                              AS total,
    COUNT(*) FILTER (WHERE status = 'active' AND last_update >= $1)::int                       AS up,
    COUNT(*) FILTER (WHERE status = 'active' AND last_update <  $1 AND last_update >= $2)::int AS stale,
    COUNT(*) FILTER (WHERE status = 'active' AND last_update <  $2)::int                       AS down,
    COUNT(*) FILTER (WHERE status = 'inactive')::int                                           AS inactive,
    COUNT(*) FILTER (WHERE needs_reboot = true)::int                                           AS needs_reboot,
    COUNT(*) FILTER (WHERE EXISTS (
        SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id AND hp.needs_update = true
    ))::int                                                                                    AS needs_updates
FROM hosts;

-- name: GetNavigationStats :one
SELECT
    (SELECT COUNT(*)::int FROM hosts) AS total_hosts,
    (SELECT COUNT(*)::int FROM repositories) AS total_repos,
    COALESCE((
        SELECT unique_packages_count::int
        FROM system_statistics
        ORDER BY timestamp DESC
        LIMIT 1
    ), 0)::int AS total_outdated_packages,
    NOW()::timestamp AS last_updated;

-- name: GetHostPackageStats :one
SELECT COUNT(*)::int, COUNT(*) FILTER (WHERE needs_update)::int, COUNT(*) FILTER (WHERE needs_update AND is_security_update)::int
FROM host_packages WHERE host_id = $1;

-- name: GetHostPackagesWithPackages :many
SELECT hp.id, hp.host_id, hp.package_id, hp.current_version, hp.available_version,
    hp.needs_update, hp.is_security_update, hp.last_checked,
    p.name as pkg_name
FROM host_packages hp
JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = $1
ORDER BY hp.needs_update DESC;

-- name: GetHostPackagesReadSize :one
-- How much GetHostPackagesForScopedApi reads: its rows, and the bytes of the descriptions.
SELECT COUNT(*)::bigint AS row_count, COALESCE(SUM(LEAST(octet_length(p.description), 1000)), 0)::bigint AS text_bytes
FROM host_packages hp JOIN packages p ON p.id = hp.package_id WHERE hp.host_id = $1;

-- name: GetHostPackagesForScopedApi :many
SELECT hp.id, hp.host_id, hp.package_id, hp.current_version, hp.available_version,
    hp.needs_update, hp.is_security_update, hp.last_checked,
    p.name as pkg_name, COALESCE((CASE WHEN octet_length(p.description) <= 1000 OR char_length(p.description) <= 1000 THEN p.description ELSE left(p.description, 1000) || ' [...]' END), '')::text AS pkg_description, p.category as pkg_category
FROM host_packages hp
JOIN packages p ON p.id = hp.package_id
WHERE hp.host_id = $1
ORDER BY hp.is_security_update DESC, hp.needs_update DESC;

-- name: CountUpdateHistory :one
SELECT COUNT(*)::int
FROM update_history
WHERE host_id = $1
  AND report_type IN ('full', 'partial');

-- name: GetUpdateHistory :many
SELECT id, host_id, packages_count, security_count, total_packages,
    payload_size_kb, execution_time, timestamp, status, error_message
FROM update_history
WHERE host_id = $1
  AND report_type IN ('full', 'partial')
ORDER BY timestamp DESC
LIMIT $2 OFFSET $3;

-- name: GetRecentUsers :many
SELECT id, username, email, first_name, last_name, role, last_login, created_at, avatar_url
FROM users WHERE last_login IS NOT NULL ORDER BY last_login DESC LIMIT $1;

-- name: GetRecentHosts :many
SELECT id, friendly_name, hostname, ip, os_type, os_version, architecture, status, last_update, agent_version, docker_enabled, needs_reboot,
    api_id, host_down_alerts_enabled, read_only_at
FROM hosts ORDER BY last_update DESC LIMIT $1;

-- name: GetUpdateTrends :many
SELECT DATE(timestamp) as ts, COUNT(*)::int as cnt,
    COALESCE(SUM(packages_count), 0)::int as pkg_sum,
    COALESCE(SUM(security_count), 0)::int as sec_sum
FROM update_history
WHERE timestamp >= $1
  AND report_type IN ('full', 'partial')
GROUP BY DATE(timestamp)
ORDER BY ts;

-- name: ListUpdateHistoryByDateRange :many
SELECT id, host_id, packages_count, security_count, total_packages,
    payload_size_kb, execution_time, timestamp, status, error_message
FROM update_history
WHERE host_id = $1 AND timestamp >= $2 AND timestamp <= $3 AND status = 'success'
  AND report_type IN ('full', 'partial')
ORDER BY timestamp ASC;

-- name: GetUpdateHistoryDaily :many
SELECT DATE(timestamp)::text as ts,
    MAX(packages_count)::int as packages_count,
    MAX(security_count)::int as security_count,
    MAX(COALESCE(total_packages, 0))::int as total_packages
FROM update_history
WHERE host_id = $1 AND timestamp >= $2 AND timestamp <= $3 AND status = 'success'
  AND report_type IN ('full', 'partial')
  AND COALESCE(total_packages, 0) >= 0
  AND packages_count >= 0
  AND security_count >= 0
  AND security_count <= packages_count
GROUP BY DATE(timestamp)
ORDER BY ts;

-- name: GetHostsForPackageTrends :many
SELECT id, friendly_name, hostname
FROM hosts
ORDER BY friendly_name ASC;

-- name: GetHomepageStats :one
-- The host counters here must match GetDashboardStats, otherwise a widget and
-- the dashboard card it mirrors report different numbers for the same fleet.
-- They previously filtered on status = 'active', which silently dropped hosts
-- that had been created but not yet enrolled. That filter also did not mean
-- what it appeared to: hosts.status is an enrolment lifecycle column and never
-- becomes 'inactive', so a host that stopped reporting was counted regardless.
WITH host_counts AS (
    SELECT COUNT(*)::int AS total_hosts,
           -- See GetDashboardStats: semi-join, not COUNT(DISTINCT), and it
           -- rides the scan of `hosts` already happening here.
           COUNT(*) FILTER (WHERE EXISTS (
               SELECT 1 FROM host_packages hp WHERE hp.host_id = hosts.id
           ))::int AS hosts_with_package_data
    FROM hosts
),
-- Distinct counts are expressed as GROUP BY subqueries, not COUNT(DISTINCT),
-- and must stay that way. COUNT(DISTINCT) cannot stream: it sorts the whole
-- matching set, which at 3.7M host_packages rows spills multiple megabytes to
-- disk and costs ~3x what the identical aggregates cost in GetDashboardStats,
-- which already uses this shape. GROUP BY reads straight off the partial
-- covering indexes (idx_host_packages_needs_update_host_cover and the
-- _package / _security_package pair) and sorts nothing worth spilling.
--
-- Exact, not approximate: the two forms differ only on NULL handling, and
-- host_id and package_id are both NOT NULL.
hosts_needing_updates AS (
    SELECT COUNT(*)::int AS cnt FROM (
        SELECT hp.host_id
        FROM host_packages hp
        WHERE hp.needs_update = true
        GROUP BY hp.host_id
    ) t
),
hosts_with_security AS (
    SELECT COUNT(*)::int AS cnt FROM (
        SELECT hp.host_id
        FROM host_packages hp
        WHERE hp.needs_update = true AND hp.is_security_update = true
        GROUP BY hp.host_id
    ) t
),
package_counts AS (
    -- Split rather than one pass with FILTER: two passes each driven by their
    -- own covering index beat one pass that can only use the wider of them.
    SELECT
        COALESCE((
            SELECT COUNT(*)::int FROM (
                SELECT hp.package_id
                FROM host_packages hp
                WHERE hp.needs_update = true
                GROUP BY hp.package_id
            ) t
        ), 0)::int AS total_outdated,
        COALESCE((
            SELECT COUNT(*)::int FROM (
                SELECT hp.package_id
                FROM host_packages hp
                WHERE hp.needs_update = true AND hp.is_security_update = true
                GROUP BY hp.package_id
            ) t
        ), 0)::int AS security_updates
)
SELECT
    hc.total_hosts,
    hnu.cnt AS hosts_needing_updates,
    pc.total_outdated AS total_outdated_packages,
    pc.security_updates AS security_updates,
    hws.cnt AS hosts_with_security_updates,
    (SELECT COUNT(*)::int FROM repositories WHERE is_active = true) AS total_repos,
    (SELECT COUNT(*)::int FROM update_history WHERE timestamp >= sqlc.arg('since') AND status = 'success' AND report_type IN ('full', 'partial')) AS recent_updates_24h,
    hc.hosts_with_package_data
FROM host_counts hc
CROSS JOIN hosts_needing_updates hnu
CROSS JOIN hosts_with_security hws
CROSS JOIN package_counts pc;

