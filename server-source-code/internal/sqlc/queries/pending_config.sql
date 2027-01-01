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
    updated_at = NOW();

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
SELECT host_id, apply_requested_at, apply_snapshot FROM host_pending_config WHERE host_id = @host_id FOR UPDATE;

-- Locked before the pending row, in the same order as a policy write, which stamps hosts first.
-- name: LockHostForDelivery :one
SELECT agent_permissions, integrations_reapply_at, clock_timestamp()::TIMESTAMPTZ AS locked_at FROM hosts WHERE id = @id FOR UPDATE;

-- A delivery whose send failed is queued again as the snapshot that was sent, without touching newer pending values.
-- An Apply requested after the delivery started keeps its own snapshot, which already has the delivered values.
-- name: RequeuePendingConfig :exec
INSERT INTO host_pending_config (host_id, apply_requested_at, apply_snapshot, created_at, updated_at)
VALUES (@host_id, COALESCE(sqlc.narg(apply_requested_at)::TIMESTAMPTZ, NOW()), @apply_snapshot, NOW(), NOW())
ON CONFLICT (host_id) DO UPDATE SET apply_requested_at = EXCLUDED.apply_requested_at, apply_snapshot = EXCLUDED.apply_snapshot, updated_at = NOW()
WHERE host_pending_config.apply_snapshot IS NULL OR host_pending_config.apply_requested_at IS NULL
   OR host_pending_config.apply_requested_at <= @delivery_started_at::TIMESTAMPTZ;

-- The snapshot is what Apply covers: the host's settings with what is pending now merged in.
-- name: RequestPendingApply :execrows
UPDATE host_pending_config pc SET apply_requested_at = clock_timestamp(), updated_at = NOW(),
    apply_snapshot = jsonb_build_object('docker_enabled', COALESCE(pc.docker_enabled, h.docker_enabled),
        'compliance_enabled', COALESCE(pc.compliance_enabled, h.compliance_enabled),
        'compliance_on_demand_only', COALESCE(pc.compliance_on_demand_only, h.compliance_on_demand_only),
        'compliance_openscap_enabled', COALESCE(pc.compliance_openscap_enabled, h.compliance_openscap_enabled),
        'compliance_docker_bench_enabled', COALESCE(pc.compliance_docker_bench_enabled, h.compliance_docker_bench_enabled))
FROM hosts h WHERE h.id = pc.host_id AND pc.host_id = @host_id
  AND (pc.docker_enabled IS NOT NULL OR pc.compliance_enabled IS NOT NULL OR pc.compliance_on_demand_only IS NOT NULL
       OR pc.compliance_openscap_enabled IS NOT NULL OR pc.compliance_docker_bench_enabled IS NOT NULL);

-- After a snapshot is delivered: the request ends, and pending values the host now has, or that a host lock
-- held off, are cleared.
-- name: SettleDeliveredSnapshot :exec
UPDATE host_pending_config SET apply_requested_at = NULL, apply_snapshot = NULL, updated_at = NOW(),
    docker_enabled = CASE WHEN @docker_locked::BOOLEAN THEN NULL ELSE NULLIF(docker_enabled, @docker_enabled::BOOLEAN) END,
    compliance_enabled = CASE WHEN @compliance_locked::BOOLEAN THEN NULL ELSE NULLIF(compliance_enabled, @compliance_enabled::BOOLEAN) END,
    compliance_on_demand_only = NULLIF(compliance_on_demand_only, @compliance_on_demand_only::BOOLEAN),
    compliance_openscap_enabled = CASE WHEN @compliance_locked::BOOLEAN THEN NULL ELSE NULLIF(compliance_openscap_enabled, @compliance_openscap_enabled::BOOLEAN) END,
    compliance_docker_bench_enabled = CASE WHEN @compliance_locked::BOOLEAN THEN NULL ELSE NULLIF(compliance_docker_bench_enabled, @compliance_docker_bench_enabled::BOOLEAN) END
WHERE host_id = @host_id;

-- name: DeleteEmptyPendingConfig :exec
DELETE FROM host_pending_config WHERE host_id = @host_id AND docker_enabled IS NULL AND compliance_enabled IS NULL
  AND compliance_on_demand_only IS NULL AND compliance_openscap_enabled IS NULL AND compliance_docker_bench_enabled IS NULL;

-- name: MarkIntegrationsReapply :exec
UPDATE hosts SET integrations_reapply_at = NOW() WHERE id = @id;

-- name: ClearIntegrationsReapply :exec
UPDATE hosts SET integrations_reapply_at = NULL WHERE id = @id AND integrations_reapply_at IS NOT NULL;

-- name: ListPendingConfigHostIDs :many
SELECT host_id FROM host_pending_config ORDER BY host_id;

-- name: ApplyHostIntegrations :exec
UPDATE hosts SET
    docker_hash = CASE WHEN @docker_enabled::BOOLEAN AND NOT docker_enabled THEN NULL ELSE docker_hash END,
    docker_enabled = @docker_enabled::BOOLEAN,
    compliance_interval_recheck_at = CASE WHEN @compliance_enabled::BOOLEAN AND NOT @compliance_on_demand_only::BOOLEAN
        AND NOT (compliance_enabled AND NOT compliance_on_demand_only) THEN NOW() ELSE compliance_interval_recheck_at END,
    compliance_enabled = @compliance_enabled::BOOLEAN,
    compliance_on_demand_only = @compliance_on_demand_only::BOOLEAN,
    compliance_openscap_enabled = @compliance_openscap_enabled::BOOLEAN,
    compliance_docker_bench_enabled = @compliance_docker_bench_enabled::BOOLEAN,
    updated_at = NOW()
WHERE id = @id;

-- name: GetIntegrationsReapply :one
SELECT integrations_reapply_at FROM hosts WHERE id = @id;

-- name: AnyHostNeedsDelivery :one
SELECT (EXISTS (SELECT 1 FROM host_pending_config WHERE apply_requested_at IS NOT NULL)
    OR EXISTS (SELECT 1 FROM hosts WHERE integrations_reapply_at IS NOT NULL))::BOOLEAN AS needed;

-- name: HostNeedsDelivery :one
SELECT (EXISTS (SELECT 1 FROM host_pending_config WHERE host_id = @id AND apply_requested_at IS NOT NULL)
    OR EXISTS (SELECT 1 FROM hosts WHERE id = @id AND integrations_reapply_at IS NOT NULL))::BOOLEAN AS needed;
