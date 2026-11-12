-- Settings documents must stay valid for policy.ParseForWrite; assertValidSettings checks them.
-- timezone is left out: legacy manual runs use the organisation timezone, never the policy's own column.
-- Legacy values ComputeRunAt treated as "now" become immediate; delays over a year are capped at 525600.
CREATE FUNCTION pg_temp.policies_copy_hhmm(t TEXT) RETURNS BOOLEAN LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN t ~ '^\s*[0-9]{1,9}:[0-9]{1,9}(:[0-9]{1,9})?\s*$' THEN
        split_part(btrim(t), ':', 1)::INTEGER BETWEEN 0 AND 23
        AND split_part(btrim(t), ':', 2)::INTEGER BETWEEN 0 AND 59
        AND COALESCE(NULLIF(split_part(btrim(t), ':', 3), '')::INTEGER, 0) BETWEEN 0 AND 59
    ELSE false END
$$;

CREATE FUNCTION pg_temp.policies_copy_when(kind TEXT, delay INTEGER, fixed TEXT) RETURNS JSONB LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE
        WHEN kind = 'delayed' AND delay > 0 THEN jsonb_build_object('patch_delay_type', 'delayed', 'delay_minutes', LEAST(delay, 525600))
        WHEN kind = 'fixed_time' AND pg_temp.policies_copy_hhmm(fixed) THEN jsonb_build_object('patch_delay_type', 'fixed_time', 'fixed_time_utc', btrim(fixed))
        ELSE jsonb_build_object('patch_delay_type', 'immediate')
    END
$$;

INSERT INTO policies (id, name, description, priority, is_default, settings, created_at, updated_at)
SELECT pp.id, pp.name, pp.description,
       (10 * row_number() OVER (ORDER BY pp.created_at, pp.id))::INTEGER,
       false,
       jsonb_build_object('version', 1, 'schedule',
           jsonb_build_object('trigger', 'manual') || pg_temp.policies_copy_when(pp.patch_delay_type, pp.delay_minutes, pp.fixed_time_utc)),
       pp.created_at, pp.updated_at
FROM patch_policies pp
ON CONFLICT (id) DO NOTHING;

INSERT INTO policy_assignments (policy_id, target_type, target_id, created_at)
SELECT ppa.patch_policy_id,
       CASE ppa.target_type WHEN 'host_group' THEN 'group' ELSE 'host' END,
       ppa.target_id, ppa.created_at
FROM patch_policy_assignments ppa
JOIN policies p ON p.id = ppa.patch_policy_id
WHERE ppa.target_type IN ('host', 'host_group')
ON CONFLICT (target_type, target_id, policy_id) DO NOTHING;

INSERT INTO policies (id, name, description, priority, is_default, settings)
SELECT 'policy-default', 'Default', 'Applies to every host that no other policy covers.', 1000000, true,
       '{"version": 1,
         "schedule": {"trigger": "manual", "scope": "all", "approval": "auto", "patch_delay_type": "immediate"},
         "reboot": {"reboot_policy": "never", "wait_minutes": 0},
         "run_options": {"autoremove": false, "purge": false, "clean_cache": false, "confold": false},
         "integrations": {"vuln_scanning_enabled": false}}'::jsonb
WHERE NOT EXISTS (SELECT 1 FROM policies WHERE is_default);

INSERT INTO host_policy_overrides (host_id, settings, legacy_copy)
SELECT h.id,
       jsonb_build_object('version', 1, 'integrations', jsonb_build_object(
           'docker_enabled', h.docker_enabled,
           'compliance_mode', CASE WHEN NOT h.compliance_enabled THEN 'off'
                                   WHEN h.compliance_on_demand_only THEN 'on_demand'
                                   ELSE 'scheduled' END,
           'openscap_enabled', h.compliance_openscap_enabled,
           'docker_bench_enabled', h.compliance_docker_bench_enabled)),
       true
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
),
timed AS (
    SELECT r.*,
           pp.patch_delay_type AS l_type, pp.delay_minutes AS l_delay, pp.fixed_time_utc AS l_fixed,
           COALESCE(np.settings -> 'schedule' ->> 'patch_delay_type', dp.settings -> 'schedule' ->> 'patch_delay_type') AS n_type,
           COALESCE(np.settings -> 'schedule' ->> 'delay_minutes', dp.settings -> 'schedule' ->> 'delay_minutes')::INTEGER AS n_delay,
           COALESCE(np.settings -> 'schedule' ->> 'fixed_time_utc', dp.settings -> 'schedule' ->> 'fixed_time_utc') AS n_fixed
    FROM resolved r
    LEFT JOIN patch_policies pp ON pp.id = r.legacy_policy_id
    LEFT JOIN policies np ON np.id = r.new_policy_id
    LEFT JOIN policies dp ON dp.is_default
)
SELECT t.host_id, t.choices, t.new_policy_id,
       pg_temp.policies_copy_when(t.l_type, t.l_delay, t.l_fixed) AS legacy_timing,
       pg_temp.policies_copy_when(t.n_type, t.n_delay, t.n_fixed) AS new_timing
FROM timed t;

UPDATE host_policy_overrides o
SET settings = jsonb_set(o.settings, '{schedule}', COALESCE(o.settings -> 'schedule', '{}'::jsonb) || t.legacy_timing),
    updated_at = CURRENT_TIMESTAMP
FROM policies_copy_timing t
WHERE o.host_id = t.host_id
  AND o.legacy_copy
  AND o.settings -> 'schedule' -> 'patch_delay_type' IS NULL
  AND t.new_timing <> t.legacy_timing;

INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, legacy_timing_kept, kind)
SELECT t.host_id, t.new_policy_id, COALESCE(p.name, 'Default'),
       (o.settings -> 'schedule' -> 'patch_delay_type') IS NOT NULL, 'multi_group'
FROM policies_copy_timing t
LEFT JOIN policies p ON p.id = t.new_policy_id
LEFT JOIN host_policy_overrides o ON o.host_id = t.host_id
WHERE t.choices > 1
ON CONFLICT (host_id, kind) DO NOTHING;

DO $$
DECLARE r RECORD;
BEGIN
    FOR r IN
        SELECT h.id, h.friendly_name, COALESCE(p.name, 'the default policy') AS policy_name,
               (o.settings -> 'schedule' -> 'patch_delay_type') IS NOT NULL AS pinned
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
DROP FUNCTION pg_temp.policies_copy_when(TEXT, INTEGER, TEXT);
DROP FUNCTION pg_temp.policies_copy_hhmm(TEXT);
