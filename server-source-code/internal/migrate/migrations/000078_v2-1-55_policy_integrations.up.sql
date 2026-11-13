ALTER TABLE hosts ADD COLUMN IF NOT EXISTS vuln_scan_enabled_at TIMESTAMPTZ;

INSERT INTO host_pending_config (host_id, docker_enabled, created_at, updated_at)
SELECT h.id, CASE WHEN h.docker_enabled THEN false END, NOW(), NOW()
FROM hosts h LEFT JOIN host_pending_config pc ON pc.host_id = h.id
WHERE h.agent_permissions -> 'allow_docker_socket' = 'false'::jsonb AND (h.docker_enabled OR COALESCE(pc.docker_enabled, false))
ON CONFLICT (host_id) DO UPDATE SET docker_enabled = EXCLUDED.docker_enabled, updated_at = NOW();

INSERT INTO host_pending_config (host_id, compliance_enabled, compliance_openscap_enabled, compliance_docker_bench_enabled, created_at, updated_at)
SELECT h.id, CASE WHEN h.compliance_enabled THEN false END, CASE WHEN h.compliance_openscap_enabled THEN false END,
       CASE WHEN h.compliance_docker_bench_enabled THEN false END, NOW(), NOW()
FROM hosts h LEFT JOIN host_pending_config pc ON pc.host_id = h.id
WHERE h.agent_permissions -> 'allow_compliance' = 'false'::jsonb
  AND (h.compliance_enabled OR h.compliance_openscap_enabled OR h.compliance_docker_bench_enabled
       OR COALESCE(pc.compliance_enabled, false) OR COALESCE(pc.compliance_openscap_enabled, false) OR COALESCE(pc.compliance_docker_bench_enabled, false))
ON CONFLICT (host_id) DO UPDATE SET compliance_enabled = EXCLUDED.compliance_enabled, compliance_openscap_enabled = EXCLUDED.compliance_openscap_enabled,
    compliance_docker_bench_enabled = EXCLUDED.compliance_docker_bench_enabled, updated_at = NOW();

DELETE FROM host_pending_config
WHERE docker_enabled IS NULL AND compliance_enabled IS NULL AND compliance_on_demand_only IS NULL
  AND compliance_openscap_enabled IS NULL AND compliance_docker_bench_enabled IS NULL;
