-- name: GetPendingConfig :one
SELECT * FROM host_pending_config WHERE host_id = $1;

-- name: UpsertPendingConfig :exec
INSERT INTO host_pending_config (
    host_id,
    docker_enabled,
    compliance_enabled,
    compliance_on_demand_only,
    compliance_openscap_enabled,
    compliance_docker_bench_enabled,
    created_at,
    updated_at
) VALUES (
    $1, $2, $3, $4, $5, $6, COALESCE((SELECT created_at FROM host_pending_config WHERE host_id = $1), NOW()), NOW()
)
ON CONFLICT (host_id) DO UPDATE SET
    docker_enabled = COALESCE(EXCLUDED.docker_enabled, host_pending_config.docker_enabled),
    compliance_enabled = COALESCE(EXCLUDED.compliance_enabled, host_pending_config.compliance_enabled),
    compliance_on_demand_only = COALESCE(EXCLUDED.compliance_on_demand_only, host_pending_config.compliance_on_demand_only),
    compliance_openscap_enabled = COALESCE(EXCLUDED.compliance_openscap_enabled, host_pending_config.compliance_openscap_enabled),
    compliance_docker_bench_enabled = COALESCE(EXCLUDED.compliance_docker_bench_enabled, host_pending_config.compliance_docker_bench_enabled),
    apply_requested_at = CASE WHEN (EXCLUDED.docker_enabled IS NOT NULL AND EXCLUDED.docker_enabled IS DISTINCT FROM host_pending_config.docker_enabled)
        OR (EXCLUDED.compliance_enabled IS NOT NULL AND EXCLUDED.compliance_enabled IS DISTINCT FROM host_pending_config.compliance_enabled)
        OR (EXCLUDED.compliance_on_demand_only IS NOT NULL AND EXCLUDED.compliance_on_demand_only IS DISTINCT FROM host_pending_config.compliance_on_demand_only)
        OR (EXCLUDED.compliance_openscap_enabled IS NOT NULL AND EXCLUDED.compliance_openscap_enabled IS DISTINCT FROM host_pending_config.compliance_openscap_enabled)
        OR (EXCLUDED.compliance_docker_bench_enabled IS NOT NULL AND EXCLUDED.compliance_docker_bench_enabled IS DISTINCT FROM host_pending_config.compliance_docker_bench_enabled)
        THEN NULL ELSE host_pending_config.apply_requested_at END,
    updated_at = NOW();

-- A change resets apply_requested_at, so an Apply only ever covers what was pending when it was pressed.
-- name: UpsertPendingConfigBatch :exec
INSERT INTO host_pending_config (host_id, docker_enabled, compliance_enabled, compliance_on_demand_only, compliance_openscap_enabled,
    compliance_docker_bench_enabled, created_at, updated_at)
SELECT t.host_id, t.docker_enabled, t.compliance_enabled, t.compliance_on_demand_only, t.compliance_openscap_enabled, t.compliance_docker_bench_enabled, NOW(), NOW()
FROM jsonb_to_recordset(@payload::jsonb) AS t(host_id text, docker_enabled boolean, compliance_enabled boolean, compliance_on_demand_only boolean,
    compliance_openscap_enabled boolean, compliance_docker_bench_enabled boolean)
ON CONFLICT (host_id) DO UPDATE SET
    docker_enabled = COALESCE(EXCLUDED.docker_enabled, host_pending_config.docker_enabled),
    compliance_enabled = COALESCE(EXCLUDED.compliance_enabled, host_pending_config.compliance_enabled),
    compliance_on_demand_only = COALESCE(EXCLUDED.compliance_on_demand_only, host_pending_config.compliance_on_demand_only),
    compliance_openscap_enabled = COALESCE(EXCLUDED.compliance_openscap_enabled, host_pending_config.compliance_openscap_enabled),
    compliance_docker_bench_enabled = COALESCE(EXCLUDED.compliance_docker_bench_enabled, host_pending_config.compliance_docker_bench_enabled),
    apply_requested_at = CASE WHEN (EXCLUDED.docker_enabled IS NOT NULL AND EXCLUDED.docker_enabled IS DISTINCT FROM host_pending_config.docker_enabled)
        OR (EXCLUDED.compliance_enabled IS NOT NULL AND EXCLUDED.compliance_enabled IS DISTINCT FROM host_pending_config.compliance_enabled)
        OR (EXCLUDED.compliance_on_demand_only IS NOT NULL AND EXCLUDED.compliance_on_demand_only IS DISTINCT FROM host_pending_config.compliance_on_demand_only)
        OR (EXCLUDED.compliance_openscap_enabled IS NOT NULL AND EXCLUDED.compliance_openscap_enabled IS DISTINCT FROM host_pending_config.compliance_openscap_enabled)
        OR (EXCLUDED.compliance_docker_bench_enabled IS NOT NULL AND EXCLUDED.compliance_docker_bench_enabled IS DISTINCT FROM host_pending_config.compliance_docker_bench_enabled)
        THEN NULL ELSE host_pending_config.apply_requested_at END,
    updated_at = NOW();

-- name: DeletePendingConfig :exec
DELETE FROM host_pending_config WHERE host_id = $1;

-- name: ListHostIntegrationStates :many
SELECT h.id, h.docker_enabled, h.compliance_enabled, h.compliance_on_demand_only, h.compliance_openscap_enabled, h.compliance_docker_bench_enabled,
       pc.docker_enabled AS pending_docker_enabled, pc.compliance_enabled AS pending_compliance_enabled,
       pc.compliance_on_demand_only AS pending_compliance_on_demand_only, pc.compliance_openscap_enabled AS pending_compliance_openscap_enabled,
       pc.compliance_docker_bench_enabled AS pending_compliance_docker_bench_enabled
FROM hosts h LEFT JOIN host_pending_config pc ON pc.host_id = h.id
WHERE h.id = ANY(@host_ids::TEXT[]);

-- name: MarkVulnScanningTurnedOn :exec
UPDATE hosts SET vuln_scan_enabled_at = NOW() WHERE id = ANY(@host_ids::TEXT[]);

-- An accepted CVE inventory older than the moment scanning was turned on means the agent has not scanned since.
-- name: HostAwaitsVulnScan :one
SELECT h.id, h.os_type, (h.vuln_scan_enabled_at IS NOT NULL AND (vi.received_at IS NULL OR vi.received_at < h.vuln_scan_enabled_at))::BOOLEAN AS awaiting
FROM hosts h LEFT JOIN vuln_inventories vi ON vi.host_id = h.id
WHERE h.api_id = @api_id;

-- name: LockPendingConfig :one
SELECT host_id, apply_requested_at FROM host_pending_config WHERE host_id = @host_id FOR UPDATE;

-- Locked before the pending row, in the same order as a policy write, which stamps hosts first.
-- name: LockHostForDelivery :one
SELECT agent_permissions FROM hosts WHERE id = @id FOR UPDATE;

-- name: RequeuePendingConfig :exec
INSERT INTO host_pending_config (host_id, docker_enabled, compliance_enabled, compliance_on_demand_only, compliance_openscap_enabled,
    compliance_docker_bench_enabled, apply_requested_at, created_at, updated_at)
VALUES (@host_id, @docker_enabled, @compliance_enabled, @compliance_on_demand_only, @compliance_openscap_enabled, @compliance_docker_bench_enabled,
    COALESCE(sqlc.narg(apply_requested_at)::TIMESTAMPTZ, NOW()), NOW(), NOW())
ON CONFLICT (host_id) DO UPDATE SET
    docker_enabled = COALESCE(host_pending_config.docker_enabled, EXCLUDED.docker_enabled),
    compliance_enabled = COALESCE(host_pending_config.compliance_enabled, EXCLUDED.compliance_enabled),
    compliance_on_demand_only = COALESCE(host_pending_config.compliance_on_demand_only, EXCLUDED.compliance_on_demand_only),
    compliance_openscap_enabled = COALESCE(host_pending_config.compliance_openscap_enabled, EXCLUDED.compliance_openscap_enabled),
    compliance_docker_bench_enabled = COALESCE(host_pending_config.compliance_docker_bench_enabled, EXCLUDED.compliance_docker_bench_enabled),
    updated_at = NOW();

-- name: RequestPendingApply :execrows
UPDATE host_pending_config SET apply_requested_at = COALESCE(apply_requested_at, NOW()), updated_at = NOW() WHERE host_id = @host_id;

-- name: ListPendingConfigHostIDs :many
SELECT host_id FROM host_pending_config ORDER BY host_id;

-- name: ApplyHostIntegrations :exec
UPDATE hosts SET
    docker_hash = CASE WHEN @docker_enabled::BOOLEAN AND NOT docker_enabled THEN NULL ELSE docker_hash END,
    docker_enabled = @docker_enabled::BOOLEAN,
    compliance_enabled = @compliance_enabled::BOOLEAN,
    compliance_on_demand_only = @compliance_on_demand_only::BOOLEAN,
    compliance_openscap_enabled = @compliance_openscap_enabled::BOOLEAN,
    compliance_docker_bench_enabled = @compliance_docker_bench_enabled::BOOLEAN,
    updated_at = NOW()
WHERE id = @id;
