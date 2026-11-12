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

INSERT INTO host_policy_overrides (host_id, docker_enabled, compliance_mode, openscap_enabled, docker_bench_enabled, legacy_copy)
SELECT h.id, h.docker_enabled,
       CASE WHEN NOT h.compliance_enabled THEN 'off'
            WHEN h.compliance_on_demand_only THEN 'on_demand'
            ELSE 'scheduled' END,
       h.compliance_openscap_enabled, h.compliance_docker_bench_enabled, true
FROM hosts h
ON CONFLICT (host_id) DO NOTHING;

-- Replays the legacy patch-policy lookup (store.PatchPoliciesStore.ResolveEffectivePolicy) so each host keeps its timing.
DROP TABLE IF EXISTS pg_temp.policies_copy_timing;
CREATE TEMP TABLE policies_copy_timing AS
WITH direct AS (
    SELECT DISTINCT ON (ppa.target_id) ppa.target_id AS host_id, ppa.patch_policy_id AS policy_id
    FROM patch_policy_assignments ppa
    WHERE ppa.target_type = 'host'
    ORDER BY ppa.target_id, ppa.created_at, ppa.id
),
group_first AS (
    SELECT DISTINCT ON (ppa.target_id) ppa.target_id AS group_id, ppa.patch_policy_id AS policy_id
    FROM patch_policy_assignments ppa
    WHERE ppa.target_type = 'host_group'
    ORDER BY ppa.target_id, ppa.created_at, ppa.id
),
candidates AS (
    SELECT DISTINCT m.host_id, gf.policy_id
    FROM host_group_memberships m
    JOIN group_first gf ON gf.group_id = m.host_group_id
    WHERE NOT EXISTS (SELECT 1 FROM direct d WHERE d.host_id = m.host_id)
      AND NOT EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.host_id = m.host_id AND e.patch_policy_id = gf.policy_id)
),
group_pick AS (
    SELECT DISTINCT ON (c.host_id) c.host_id, c.policy_id
    FROM candidates c JOIN policies p ON p.id = c.policy_id
    ORDER BY c.host_id, p.priority, p.created_at, p.id
),
legacy AS (
    SELECT h.id AS host_id, COALESCE(d.policy_id, g.policy_id) AS policy_id,
           (SELECT count(*) FROM candidates c WHERE c.host_id = h.id) AS choices
    FROM hosts h
    LEFT JOIN direct d ON d.host_id = h.id
    LEFT JOIN group_pick g ON g.host_id = h.id
),
resolved AS (
    SELECT l.host_id, l.policy_id AS legacy_policy_id, l.choices,
           (SELECT pa.policy_id
            FROM policy_assignments pa JOIN policies p ON p.id = pa.policy_id
            WHERE NOT p.is_default
              AND ((pa.target_type = 'host' AND pa.target_id = l.host_id)
                   OR (pa.target_type = 'group' AND EXISTS (
                        SELECT 1 FROM host_group_memberships m WHERE m.host_id = l.host_id AND m.host_group_id = pa.target_id)))
            ORDER BY (pa.target_type = 'host') DESC, p.priority, p.created_at, p.id
            LIMIT 1) AS new_policy_id
    FROM legacy l
)
SELECT r.host_id, r.choices, r.new_policy_id,
       CASE WHEN pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0 THEN 'delayed'
            WHEN pp.patch_delay_type = 'fixed_time' AND COALESCE(pp.fixed_time_utc, '') <> '' THEN 'fixed_time'
            ELSE 'immediate' END AS legacy_type,
       CASE WHEN pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0 THEN pp.delay_minutes END AS legacy_delay,
       CASE WHEN pp.patch_delay_type = 'fixed_time' AND COALESCE(pp.fixed_time_utc, '') <> '' THEN pp.fixed_time_utc END AS legacy_fixed,
       CASE WHEN s.patch_delay_type = 'delayed' AND s.delay_minutes > 0 THEN 'delayed:' || s.delay_minutes
            WHEN s.patch_delay_type = 'fixed_time' AND COALESCE(s.fixed_time_utc, '') <> '' THEN 'fixed_time:' || s.fixed_time_utc
            ELSE 'immediate' END AS new_key
FROM resolved r
LEFT JOIN patch_policies pp ON pp.id = r.legacy_policy_id
LEFT JOIN policy_schedule s ON s.policy_id = r.new_policy_id;

UPDATE host_policy_overrides o
SET patch_delay_type = t.legacy_type, delay_minutes = t.legacy_delay, fixed_time_utc = t.legacy_fixed, updated_at = CURRENT_TIMESTAMP
FROM policies_copy_timing t
WHERE o.host_id = t.host_id
  AND o.legacy_copy
  AND o.patch_delay_type IS NULL
  AND t.new_key <> CASE t.legacy_type WHEN 'delayed' THEN 'delayed:' || t.legacy_delay
                                      WHEN 'fixed_time' THEN 'fixed_time:' || t.legacy_fixed
                                      ELSE 'immediate' END;

INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, legacy_timing_kept, kind)
SELECT t.host_id, t.new_policy_id, COALESCE(p.name, 'Default'), o.patch_delay_type IS NOT NULL, 'multi_group'
FROM policies_copy_timing t
LEFT JOIN policies p ON p.id = t.new_policy_id
LEFT JOIN host_policy_overrides o ON o.host_id = t.host_id
WHERE t.choices > 1
ON CONFLICT (host_id, kind) DO NOTHING;

DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT h.id, h.friendly_name, COALESCE(p.name, 'the default policy') AS policy_name, o.patch_delay_type IS NOT NULL AS pinned
        FROM policies_copy_timing t
        JOIN hosts h ON h.id = t.host_id
        LEFT JOIN policies p ON p.id = t.new_policy_id
        LEFT JOIN host_policy_overrides o ON o.host_id = t.host_id
        WHERE t.choices > 1
        ORDER BY h.friendly_name, h.id
    LOOP
        RAISE NOTICE 'policies: host % (%) is in several groups with different patch policies; it now gets % (legacy timing kept on the host: %)',
            r.friendly_name, r.id, r.policy_name, r.pinned;
    END LOOP;
END $$;

DROP TABLE pg_temp.policies_copy_timing;
