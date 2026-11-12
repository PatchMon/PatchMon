INSERT INTO policies (id, name, description, priority, is_default, created_at, updated_at)
SELECT pp.id, pp.name, pp.description,
       (10 * row_number() OVER (ORDER BY pp.created_at, pp.id))::INTEGER,
       false, pp.created_at, pp.updated_at
FROM patch_policies pp
ON CONFLICT (id) DO NOTHING;

-- timezone stays NULL: legacy manual runs use the organisation timezone, never the policy's own column.
INSERT INTO policy_schedule (policy_id, trigger, delay_minutes, patch_delay_type, fixed_time_utc)
SELECT pp.id, 'manual',
       CASE WHEN pp.delay_minutes >= 0 THEN pp.delay_minutes END,
       CASE WHEN pp.patch_delay_type IN ('immediate', 'delayed', 'fixed_time') THEN pp.patch_delay_type ELSE 'immediate' END,
       pp.fixed_time_utc
FROM patch_policies pp
JOIN policies p ON p.id = pp.id
ON CONFLICT (policy_id) DO NOTHING;

INSERT INTO policy_assignments (policy_id, target_type, target_id, created_at)
SELECT ppa.patch_policy_id,
       CASE ppa.target_type WHEN 'host_group' THEN 'group' ELSE 'host' END,
       ppa.target_id, ppa.created_at
FROM patch_policy_assignments ppa
JOIN policies p ON p.id = ppa.patch_policy_id
WHERE ppa.target_type IN ('host', 'host_group')
ON CONFLICT (target_type, target_id, policy_id) DO NOTHING;

INSERT INTO policies (id, name, description, priority, is_default)
SELECT 'policy-default', 'Default', 'Applies to every host that no other policy covers.', 1000000, true
WHERE NOT EXISTS (SELECT 1 FROM policies WHERE is_default);

INSERT INTO policy_schedule (policy_id) SELECT id FROM policies ON CONFLICT (policy_id) DO NOTHING;
INSERT INTO policy_reboot (policy_id) SELECT id FROM policies ON CONFLICT (policy_id) DO NOTHING;
INSERT INTO policy_run_options (policy_id) SELECT id FROM policies ON CONFLICT (policy_id) DO NOTHING;
INSERT INTO policy_integrations (policy_id, vuln_scanning_enabled)
SELECT id, CASE WHEN is_default THEN false END FROM policies
ON CONFLICT (policy_id) DO NOTHING;

INSERT INTO host_policy_overrides (host_id, docker_enabled, compliance_mode, openscap_enabled, docker_bench_enabled)
SELECT h.id, h.docker_enabled,
       CASE WHEN NOT h.compliance_enabled THEN 'off'
            WHEN h.compliance_on_demand_only THEN 'on_demand'
            ELSE 'scheduled' END,
       h.compliance_openscap_enabled, h.compliance_docker_bench_enabled
FROM hosts h
ON CONFLICT (host_id) DO NOTHING;

INSERT INTO host_policy_overrides (host_id, trigger)
SELECT DISTINCT e.host_id, 'manual'
FROM patch_policy_exclusions e
JOIN hosts h ON h.id = e.host_id
ON CONFLICT (host_id) DO UPDATE SET trigger = COALESCE(host_policy_overrides.trigger, EXCLUDED.trigger);
