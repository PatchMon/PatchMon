-- name: ListHosts :many
-- All hosts at once, so only short columns: GetRecentHosts has the same ones, and GetHostByID reads one host whole.
SELECT id, friendly_name, hostname, ip, os_type, os_version, architecture, status, last_update, agent_version, docker_enabled, needs_reboot,
    api_id, host_down_alerts_enabled, read_only_at
FROM hosts
WHERE COALESCE(cardinality(sqlc.arg('ids')::text[]), 0) = 0 OR id = ANY(sqlc.arg('ids')::text[])
ORDER BY friendly_name;

-- name: TopHostsByUpdates :many
-- What a report prints of the hosts with the most pending updates, of all hosts or of host_ids.
SELECT h.id, h.friendly_name, h.hostname, h.api_id, h.status, h.last_update,
    COUNT(hp.id)::int AS updates_count, COUNT(hp.id) FILTER (WHERE hp.is_security_update)::int AS security_count
FROM hosts h
LEFT JOIN host_packages hp ON hp.host_id = h.id AND hp.needs_update = true
WHERE sqlc.narg('host_ids')::text[] IS NULL OR h.id = ANY(sqlc.narg('host_ids')::text[])
GROUP BY h.id, h.friendly_name, h.hostname, h.api_id, h.status, h.last_update
ORDER BY updates_count DESC, h.friendly_name, h.id
LIMIT sqlc.arg('row_limit')::int;

-- name: ListHostsPaginated :many
SELECT id, friendly_name, hostname, ip, os_type, os_version, architecture, last_update, status, api_id, agent_version, auto_update, created_at, notes, system_uptime, boot_time, needs_reboot, docker_enabled, compliance_enabled
FROM hosts
ORDER BY created_at DESC
LIMIT $1 OFFSET $2;

-- name: ListHostOptions :many
SELECT id, friendly_name, hostname, os_type, status, package_manager
FROM hosts
WHERE (sqlc.narg('search')::text IS NULL OR friendly_name ILIKE '%' || sqlc.narg('search') || '%' OR hostname ILIKE '%' || sqlc.narg('search') || '%')
ORDER BY friendly_name ASC, hostname ASC NULLS LAST, id ASC
LIMIT sqlc.arg('row_limit')::int
OFFSET sqlc.arg('row_offset')::int;

-- name: CountHosts :one
SELECT COUNT(*) FROM hosts WHERE status = 'active';

-- name: GetHostByID :one
SELECT * FROM hosts WHERE id = $1;

-- name: GetHostsByIDs :many
SELECT * FROM hosts WHERE id = ANY($1::text[]);

-- name: GetHostReadSize :one
-- How large the parts of a host are that GetHostsByIDs and the host page read. Client logins have no Docker tables, so those are not here.
SELECT
    (COALESCE(octet_length(h.disk_details::text), 0) + COALESCE(octet_length(h.network_interfaces::text), 0)
        + COALESCE(octet_length(h.dns_servers::text), 0) + COALESCE(octet_length(h.compliance_scanner_status::text), 0))::bigint AS inventory_bytes,
    (SELECT COUNT(*) FROM host_packages hp WHERE hp.host_id = h.id)::bigint AS packages
FROM hosts h
WHERE h.id = $1;

-- name: GetCompactHostsByIDs :many
-- A host without what can be large: disks, interfaces, DNS servers and installation events. Every column of hosts must be here, in the order of
-- the table, so that the row converts to db.Host. GetHostsByIDs has everything.
SELECT
    id, machine_id, friendly_name, ip, os_type, os_version, architecture, last_update, status, created_at, updated_at, api_id, api_key, agent_version,
    auto_update, cpu_cores, cpu_model, NULL::jsonb AS disk_details, NULL::jsonb AS dns_servers, gateway_ip, hostname, kernel_version,
    installed_kernel_version, load_average, NULL::jsonb AS network_interfaces, ram_installed, selinux_status, swap_size, system_uptime, boot_time,
    notes, needs_reboot, reboot_reason, patch_reboot_pending_boot_time, docker_enabled, compliance_enabled, compliance_on_demand_only,
    compliance_openscap_enabled, compliance_docker_bench_enabled,
    (CASE WHEN jsonb_typeof(compliance_scanner_status) = 'object' THEN compliance_scanner_status - 'install_events' END)::jsonb AS compliance_scanner_status,
    compliance_scanner_updated_at, compliance_default_profile_id, compliance_interval_sent, compliance_interval_sent_at, compliance_interval_recheck_at, compliance_interval_sending_at, compliance_interval_resent, host_down_alerts_enabled, expected_platform, package_manager, primary_interface,
    awaiting_post_patch_report_run_id, packages_hash, repos_hash, interfaces_hash, hostname_hash, docker_hash, compliance_hash, last_full_report_at,
    config_version, reported_host_id, enrolment_token_id, credentials_reissued_at, identity_fingerprint, identity_prev_fingerprint,
    identity_fingerprint_changed_at, identity_conflict_at, enrolment_machine_id, install_warning, license_refused_platform, agent_permissions,
    agent_permissions_updated_at, vuln_scan_enabled_at, integrations_reapply_at, report_rejected_at, report_rejected_reason, report_rejected_message,
    read_only_at, read_only_released_at
FROM hosts WHERE id = ANY($1::text[]);

-- name: GetCompactHostByApiID :one
-- The same columns, for the requests and connections of agents.
SELECT
    id, machine_id, friendly_name, ip, os_type, os_version, architecture, last_update, status, created_at, updated_at, api_id, api_key, agent_version,
    auto_update, cpu_cores, cpu_model, NULL::jsonb AS disk_details, NULL::jsonb AS dns_servers, gateway_ip, hostname, kernel_version,
    installed_kernel_version, load_average, NULL::jsonb AS network_interfaces, ram_installed, selinux_status, swap_size, system_uptime, boot_time,
    notes, needs_reboot, reboot_reason, patch_reboot_pending_boot_time, docker_enabled, compliance_enabled, compliance_on_demand_only,
    compliance_openscap_enabled, compliance_docker_bench_enabled,
    (CASE WHEN jsonb_typeof(compliance_scanner_status) = 'object' THEN compliance_scanner_status - 'install_events' END)::jsonb AS compliance_scanner_status,
    compliance_scanner_updated_at, compliance_default_profile_id, compliance_interval_sent, compliance_interval_sent_at, compliance_interval_recheck_at, compliance_interval_sending_at, compliance_interval_resent, host_down_alerts_enabled, expected_platform, package_manager, primary_interface,
    awaiting_post_patch_report_run_id, packages_hash, repos_hash, interfaces_hash, hostname_hash, docker_hash, compliance_hash, last_full_report_at,
    config_version, reported_host_id, enrolment_token_id, credentials_reissued_at, identity_fingerprint, identity_prev_fingerprint,
    identity_fingerprint_changed_at, identity_conflict_at, enrolment_machine_id, install_warning, license_refused_platform, agent_permissions,
    agent_permissions_updated_at, vuln_scan_enabled_at, integrations_reapply_at, report_rejected_at, report_rejected_reason, report_rejected_message,
    read_only_at, read_only_released_at
FROM hosts WHERE api_id = $1;

-- name: GetHostPrimaryInterface :one
SELECT primary_interface FROM hosts WHERE id = $1;

-- name: DeleteHostsByIDs :exec
DELETE FROM hosts WHERE id = ANY($1::text[]);

-- name: GetHostByApiID :one
SELECT * FROM hosts WHERE api_id = $1;

-- name: GetHostIDByMachineIDAndName :one
SELECT id FROM hosts
WHERE (lower(replace(enrolment_machine_id, '-', '')) = sqlc.arg('normalised_machine_id')::text
       OR lower(replace(machine_id, '-', '')) = sqlc.arg('normalised_machine_id')::text)
  AND lower(friendly_name) = lower(sqlc.arg('friendly_name'))
ORDER BY created_at ASC
LIMIT 1;

-- name: ListExistingHostApiIDs :many
SELECT api_id FROM hosts WHERE api_id = ANY($1::text[]);

-- name: CreateHost :exec
INSERT INTO hosts (
    id, machine_id, friendly_name, ip, os_type, os_version, architecture, last_update, status,
    api_id, api_key, agent_version, auto_update, created_at, updated_at,
    docker_enabled, compliance_enabled, compliance_on_demand_only, expected_platform,
    enrolment_token_id, enrolment_machine_id
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9,
    $10, $11, $12, $13, $14, $15,
    $16, $17, $18, $19,
    $20, $21
);

-- name: UpdateHostFriendlyName :exec
UPDATE hosts SET friendly_name = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostNotes :exec
UPDATE hosts SET notes = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostConnection :exec
UPDATE hosts SET ip = $1, hostname = $2, updated_at = NOW() WHERE id = $3;

-- name: UpdateHostPrimaryInterface :exec
UPDATE hosts SET primary_interface = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostAutoUpdate :exec
UPDATE hosts SET auto_update = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostDockerEnabled :exec
UPDATE hosts SET docker_enabled = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostComplianceEnabled :exec
UPDATE hosts SET compliance_enabled = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostComplianceMode :exec
UPDATE hosts SET compliance_enabled = $1, compliance_on_demand_only = $2, updated_at = NOW() WHERE id = $3;

-- name: UpdateHostComplianceScanners :exec
UPDATE hosts SET compliance_openscap_enabled = $1, compliance_docker_bench_enabled = $2, updated_at = NOW() WHERE id = $3;

-- name: UpdateHostComplianceDefaultProfile :exec
UPDATE hosts SET compliance_default_profile_id = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostComplianceScannerStatus :exec
UPDATE hosts SET compliance_scanner_status = $1, compliance_scanner_updated_at = $2, updated_at = NOW() WHERE id = $3;

-- name: UpdateHostApiCredentials :exec
UPDATE hosts SET
    api_id = $1,
    api_key = $2,
    compliance_interval_sent = NULL,
    compliance_interval_sent_at = NULL,
    compliance_interval_sending_at = NULL,
    compliance_interval_resent = NULL,
    reported_host_id = NULL,
    identity_fingerprint = NULL,
    identity_prev_fingerprint = NULL,
    identity_fingerprint_changed_at = NULL,
    identity_conflict_at = NULL,
    updated_at = NOW()
WHERE id = $3;

-- name: ReissueHostApiKey :execrows
UPDATE hosts SET api_key = $2, credentials_reissued_at = NOW(), updated_at = NOW()
WHERE id = $1
  AND status = 'pending'
  AND agent_version IS NULL
  AND last_full_report_at IS NULL
  AND (credentials_reissued_at IS NULL OR credentials_reissued_at < NOW() - INTERVAL '60 seconds');

-- name: UpdateHostIdentityFingerprint :exec
UPDATE hosts SET
    identity_fingerprint = sqlc.arg('fingerprint'),
    identity_prev_fingerprint = sqlc.narg('prev_fingerprint'),
    identity_fingerprint_changed_at = sqlc.arg('changed_at'),
    identity_conflict_at = COALESCE(identity_conflict_at, sqlc.narg('conflict_at')::timestamp)
WHERE id = sqlc.arg('id');

-- name: DismissHostIdentityConflict :execrows
UPDATE hosts SET
    identity_conflict_at = NULL,
    identity_prev_fingerprint = NULL,
    identity_fingerprint_changed_at = NULL,
    updated_at = NOW()
WHERE id = $1;

-- name: SetHostPatchRebootPending :exec
UPDATE hosts SET needs_reboot = true, reboot_reason = $2, patch_reboot_pending_boot_time = boot_time, updated_at = NOW() WHERE id = $1;

-- name: UpdateHostPing :exec
UPDATE hosts SET last_update = NOW(), updated_at = NOW(), status = 'active' WHERE id = $1;

-- name: GetHostCheckin :one
-- Single-row read used on the per-ping hot path. Returns the host's identity
-- and the six per-section hashes the server compares against incoming agent
-- hashes.
SELECT
    id, api_key, friendly_name, hostname, docker_enabled, compliance_enabled,
    packages_hash, repos_hash, interfaces_hash, hostname_hash, docker_hash, compliance_hash,
    reported_host_id, identity_fingerprint, identity_prev_fingerprint,
    identity_fingerprint_changed_at, identity_conflict_at,
    status, created_at, last_update, machine_id, os_type, package_manager, expected_platform,
    license_refused_platform, agent_permissions, read_only_at, read_only_released_at
FROM hosts
WHERE api_id = $1;

-- name: UpdateHostMetrics :exec
-- Ping-side write of volatile metrics. Every column is guarded so a ping that
-- omits a metric leaves the stored value intact.
UPDATE hosts SET
    last_update    = NOW(),
    updated_at     = NOW(),
    status         = CASE WHEN status = 'pending' THEN 'active' ELSE status END,
    cpu_cores      = COALESCE(sqlc.narg('cpu_cores')::int, cpu_cores),
    cpu_model      = COALESCE(sqlc.narg('cpu_model')::text, cpu_model),
    ram_installed  = COALESCE(sqlc.narg('ram_installed')::double precision, ram_installed),
    swap_size      = COALESCE(sqlc.narg('swap_size')::double precision, swap_size),
    disk_details   = COALESCE(sqlc.narg('disk_details')::jsonb, disk_details),
    system_uptime  = COALESCE(sqlc.narg('system_uptime')::text, system_uptime),
    boot_time      = COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time),
    load_average   = COALESCE(sqlc.narg('load_average')::jsonb, load_average),
    -- A run that needed a restart pins needs_reboot until boot_time moves; 60s absorbs uptime jitter.
    needs_reboot   = COALESCE(sqlc.narg('needs_reboot')::boolean, needs_reboot) OR (patch_reboot_pending_boot_time IS NOT NULL
            AND ABS(EXTRACT(EPOCH FROM (COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time) - patch_reboot_pending_boot_time))) < 60),
    -- Not a plain COALESCE: that would make the reason unclearable. Tied to
    -- needs_reboot so clearing the flag clears both, while a ping asserting the
    -- flag without a reason leaves the stored one alone.
    reboot_reason  = CASE
        WHEN (patch_reboot_pending_boot_time IS NOT NULL
                AND ABS(EXTRACT(EPOCH FROM (COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time) - patch_reboot_pending_boot_time))) < 60)
             AND NOT COALESCE(sqlc.narg('needs_reboot')::boolean, false) THEN 'Reboot required to finish a patch run'
        WHEN sqlc.narg('needs_reboot')::boolean IS NULL THEN reboot_reason
        WHEN sqlc.narg('needs_reboot')::boolean IS TRUE
             AND sqlc.narg('reboot_reason')::text IS NULL THEN reboot_reason
        ELSE sqlc.narg('reboot_reason')::text
    END,
    agent_version  = COALESCE(sqlc.narg('agent_version')::text, agent_version),
    patch_reboot_pending_boot_time = CASE WHEN (patch_reboot_pending_boot_time IS NOT NULL
            AND ABS(EXTRACT(EPOCH FROM (COALESCE(sqlc.narg('boot_time')::timestamptz, boot_time) - patch_reboot_pending_boot_time))) < 60) THEN patch_reboot_pending_boot_time END,
    config_version = CASE
        WHEN sqlc.narg('config_version')::text IS NOT NULL THEN sqlc.narg('config_version')::text
        WHEN sqlc.narg('agent_version')::text IS NOT NULL THEN NULL
        ELSE config_version
    END,
    reported_host_id = COALESCE(sqlc.narg('reported_host_id')::text, reported_host_id),
    agent_permissions = COALESCE(sqlc.narg('agent_permissions')::jsonb, agent_permissions),
    agent_permissions_updated_at = CASE WHEN sqlc.narg('agent_permissions')::jsonb IS NULL THEN agent_permissions_updated_at ELSE NOW() END
WHERE id = sqlc.arg('id');

-- name: UpdateHostDockerHash :exec
UPDATE hosts SET docker_hash = $1, updated_at = NOW() WHERE id = $2;

-- name: UpdateHostComplianceHash :exec
UPDATE hosts SET compliance_hash = $1, updated_at = NOW() WHERE id = $2;

-- name: ClearHostDockerHashOnEnable :exec
-- Force a fresh docker payload on next check-in by NULLing the hash whenever
-- the operator re-enables docker. If the agent was already streaming docker
-- data (docker_enabled stays true) the hash is left alone.
UPDATE hosts
SET docker_hash = CASE WHEN $1 = true AND docker_enabled = false THEN NULL ELSE docker_hash END,
    docker_enabled = $1,
    updated_at = NOW()
WHERE id = $2;

-- name: ClearHostComplianceHashOnEnable :exec
UPDATE hosts
SET compliance_hash = CASE WHEN $1 = true AND compliance_enabled = false THEN NULL ELSE compliance_hash END,
    compliance_enabled = $1,
    updated_at = NOW()
WHERE id = $2;

-- name: LockPolicyWrites :exec
SELECT pg_advisory_xact_lock(hashtext('policies_write'));

-- name: LockHostRow :one
SELECT id FROM hosts WHERE id = $1 FOR UPDATE;

-- name: DeleteHost :exec
DELETE FROM hosts WHERE id = $1;

-- name: ListHostsForComplianceDashboard :many
SELECT id, hostname, friendly_name, compliance_enabled, compliance_on_demand_only, docker_enabled,
       compliance_openscap_enabled, compliance_docker_bench_enabled, os_type, package_manager
FROM hosts;

-- name: CountUnscannedHosts :one
SELECT COUNT(*) FROM hosts h
WHERE NOT EXISTS (SELECT 1 FROM compliance_scans cs WHERE cs.host_id = h.id)
  AND (sqlc.narg('host_ids')::text[] IS NULL OR h.id = ANY(sqlc.narg('host_ids')::text[]));

-- name: SetHostAwaitingPostPatchReport :exec
UPDATE hosts SET awaiting_post_patch_report_run_id = $1, updated_at = NOW() WHERE id = $2;

-- name: RestoreHostAwaitingPostPatchReport :execrows
UPDATE hosts SET awaiting_post_patch_report_run_id = sqlc.arg('run_id'), updated_at = NOW()
WHERE hosts.id = sqlc.arg('host_id') AND hosts.awaiting_post_patch_report_run_id IS NULL
  AND EXISTS (SELECT 1 FROM patch_runs pr
      WHERE pr.id = sqlc.arg('run_id') AND pr.host_id = hosts.id AND pr.status = 'completed' AND NOT pr.dry_run
        AND pr.reboot_policy = 'if_required' AND pr.reboot_required IS NULL);

-- name: SetHostLicenseRefused :exec
UPDATE hosts SET license_refused_platform = $2 WHERE id = $1;

-- name: ClearHostLicenseRefused :exec
UPDATE hosts SET license_refused_platform = NULL WHERE id = $1 AND license_refused_platform IS NOT NULL;

-- name: SetHostAgentPermissions :exec
UPDATE hosts SET agent_permissions = $2, agent_permissions_updated_at = NOW() WHERE id = $1;

-- name: MarkHostReportRejected :one
WITH prev AS (
    SELECT p.id, p.report_rejected_at FROM hosts p WHERE p.id = sqlc.arg('host_id')::text FOR UPDATE
)
UPDATE hosts h SET
    report_rejected_at = COALESCE(prev.report_rejected_at, sqlc.arg('rejected_at')::timestamp),
    report_rejected_reason = sqlc.arg('reason')::text,
    report_rejected_message = sqlc.arg('message')::text
FROM prev
WHERE h.id = prev.id
RETURNING (prev.report_rejected_at IS NULL)::boolean AS entered;
