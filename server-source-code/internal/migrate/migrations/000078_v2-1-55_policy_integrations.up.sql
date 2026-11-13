ALTER TABLE hosts ADD COLUMN IF NOT EXISTS vuln_scan_enabled_at TIMESTAMPTZ;

INSERT INTO host_pending_config (host_id, docker_enabled, created_at, updated_at)
SELECT h.id, false, NOW(), NOW() FROM hosts h
WHERE h.docker_enabled AND h.agent_permissions -> 'allow_docker_socket' = 'false'::jsonb
ON CONFLICT (host_id) DO UPDATE SET docker_enabled = false, updated_at = NOW();

INSERT INTO host_pending_config (host_id, compliance_enabled, compliance_openscap_enabled, compliance_docker_bench_enabled, created_at, updated_at)
SELECT h.id, false, false, false, NOW(), NOW() FROM hosts h
WHERE (h.compliance_enabled OR h.compliance_openscap_enabled OR h.compliance_docker_bench_enabled)
  AND h.agent_permissions -> 'allow_compliance' = 'false'::jsonb
ON CONFLICT (host_id) DO UPDATE SET compliance_enabled = false, compliance_openscap_enabled = false, compliance_docker_bench_enabled = false, updated_at = NOW();
