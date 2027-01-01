ALTER TABLE policy_upgrade_notes ADD COLUMN IF NOT EXISTS old_start JSONB;
ALTER TABLE policy_upgrade_notes ADD COLUMN IF NOT EXISTS new_start JSONB;
ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion', 'delay_missing', 'start_changed'));

CREATE FUNCTION pg_temp.start_time(t TEXT) RETURNS TEXT LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN h BETWEEN 0 AND 23 AND m BETWEEN 0 AND 59 AND s BETWEEN 0 AND 59
                THEN lpad(h::TEXT, 2, '0') || ':' || lpad(m::TEXT, 2, '0') || CASE WHEN s > 0 THEN ':' || lpad(s::TEXT, 2, '0') ELSE '' END END
    FROM (SELECT split_part(v, ':', 1)::INTEGER AS h, split_part(v, ':', 2)::INTEGER AS m, COALESCE(NULLIF(split_part(v, ':', 3), ''), '0')::INTEGER AS s
          FROM (SELECT CASE WHEN t ~ '^\s*\+?[0-9]{1,9}:\+?[0-9]{1,9}(:\+?[0-9]{1,9})?\s*$' THEN regexp_replace(t, '[\s+]', '', 'g') ELSE '99:0' END AS v) c) x
$$;

CREATE FUNCTION pg_temp.legacy_start(kind TEXT, delay INTEGER, fixed TEXT) RETURNS JSONB LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE WHEN kind = 'delayed' AND delay > 0 THEN jsonb_build_object('start', 'delayed', 'minutes', delay)
                WHEN kind = 'fixed_time' AND pg_temp.start_time(fixed) IS NOT NULL THEN jsonb_build_object('start', 'fixed_time', 'time', pg_temp.start_time(fixed))
                ELSE '{"start": "immediate"}'::JSONB END
$$;

-- What policy.Resolver and policy.ManualStart make of the schedules of a host's override, policy and Default policy.
CREATE FUNCTION pg_temp.manual_start(override JSONB, assigned JSONB, fallback JSONB) RETURNS JSONB LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    layer JSONB;
    kind TEXT;
    minutes INTEGER;
    fixed TEXT;
    zone TEXT;
BEGIN
    FOREACH layer IN ARRAY ARRAY[override, assigned, fallback] LOOP
        CONTINUE WHEN layer IS NULL OR jsonb_typeof(layer) <> 'object';
        zone := COALESCE(zone, layer ->> 'timezone');
        IF kind IS NULL AND layer ->> 'patch_delay_type' IS NOT NULL THEN
            kind := layer ->> 'patch_delay_type';
            minutes := (layer ->> 'delay_minutes')::INTEGER;
            fixed := layer ->> 'fixed_time_utc';
        END IF;
    END LOOP;
    IF kind = 'delayed' THEN
        RETURN CASE WHEN minutes IS NULL THEN '{"start": "refused"}'::JSONB WHEN minutes = 0 THEN '{"start": "immediate"}'::JSONB
                    ELSE jsonb_build_object('start', 'delayed', 'minutes', minutes) END;
    ELSIF kind = 'fixed_time' THEN
        RETURN CASE WHEN pg_temp.start_time(fixed) IS NULL THEN '{"start": "refused"}'::JSONB
                    ELSE jsonb_strip_nulls(jsonb_build_object('start', 'fixed_time', 'time', pg_temp.start_time(fixed), 'timezone', zone)) END;
    END IF;
    RETURN '{"start": "immediate"}'::JSONB;
END
$$;

-- Replays 000071's lookup per host. "certain" is a start the upgrade must have pinned: the old tables are read-only since, so
-- only the host's groups can have changed, and a host that had several candidate policies then has a multi_group note.
DROP TABLE IF EXISTS pg_temp.manual_hosts;
CREATE TEMP TABLE manual_hosts AS
WITH upgraded AS (
    SELECT created_at AS at FROM policies WHERE is_default
), direct AS (
    SELECT DISTINCT ON (a.target_id) a.target_id AS host_id, a.patch_policy_id AS policy_id
    FROM patch_policy_assignments a WHERE a.target_type = 'host'
    ORDER BY a.target_id, a.created_at, a.id
), group_first AS (
    SELECT DISTINCT ON (a.target_id) a.target_id AS group_id, a.patch_policy_id AS policy_id
    FROM patch_policy_assignments a WHERE a.target_type = 'host_group'
    ORDER BY a.target_id, a.created_at, a.id
), candidates AS (
    SELECT host_id, policy_id, true AS is_direct FROM direct
    UNION
    SELECT m.host_id, g.policy_id, false
    FROM host_group_memberships m JOIN group_first g ON g.group_id = m.host_group_id
    WHERE NOT EXISTS (SELECT 1 FROM direct d WHERE d.host_id = m.host_id)
      AND NOT EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.host_id = m.host_id AND e.patch_policy_id = g.policy_id)
), starts AS (
    SELECT c.host_id, c.is_direct, pg_temp.legacy_start(pp.patch_delay_type, pp.delay_minutes, pp.fixed_time_utc) AS start,
           row_number() OVER (PARTITION BY c.host_id ORDER BY pp.created_at, pp.id) AS place
    FROM candidates c JOIN patch_policies pp ON pp.id = c.policy_id
), legacy AS (
    SELECT host_id, bool_or(is_direct) AS is_direct, count(*) AS choices, count(DISTINCT start) AS different,
           (array_agg(start ORDER BY place))[1] AS start
    FROM starts GROUP BY host_id
), one_delay AS (
    SELECT min(delay_minutes) AS minutes FROM patch_policies WHERE patch_delay_type = 'delayed' AND delay_minutes > 0
    HAVING count(DISTINCT delay_minutes) = 1
)
SELECT h.id AS host_id, w.id AS policy_id, w.name AS policy_name, COALESCE(l.start, '{"start": "immediate"}'::JSONB) AS old_start,
       COALESCE(l.different > 1, false) AS ambiguous,
       l.start ->> 'start' = 'delayed' AND h.created_at <= (SELECT at FROM upgraded)
       AND (l.is_direct
            OR EXISTS (SELECT 1 FROM one_delay)
            OR (l.choices = 1
                AND NOT EXISTS (SELECT 1 FROM policy_upgrade_notes n WHERE n.host_id = h.id AND n.kind = 'multi_group')
                AND NOT EXISTS (SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.created_at > (SELECT at FROM upgraded)))) AS certain
FROM hosts h
LEFT JOIN legacy l ON l.host_id = h.id
-- Keep this ORDER BY in step with GetAssignedPolicyForHost.
LEFT JOIN LATERAL (
    SELECT q.id, q.name
    FROM policy_assignments pa JOIN policies q ON q.id = pa.policy_id
    WHERE NOT q.is_default
      AND ((pa.target_type = 'host' AND pa.target_id = h.id)
           OR (pa.target_type = 'group' AND EXISTS (
                SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
    ORDER BY (pa.target_type = 'host') DESC, q.priority, q.created_at, q.id
    LIMIT 1
) w ON true;

-- delay_minutes is also the delay of the on_available_delay trigger, so nothing is restored where that trigger would use it.
-- A host that triggers that way by its own override gets its present automatic delay as its own number first. That cannot be
-- done for one whose override also delays manual runs without a number: the same number would then start those.
DROP TABLE IF EXISTS pg_temp.repaired_policies;
CREATE TEMP TABLE repaired_policies AS
SELECT p.id, LEAST(pp.delay_minutes, 525600) AS minutes
FROM policies p JOIN patch_policies pp ON pp.id = p.id
WHERE pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0
  AND p.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed'
  AND p.settings -> 'schedule' ->> 'delay_minutes' IS NULL
  AND COALESCE(p.settings -> 'schedule' ->> 'trigger', (SELECT d.settings -> 'schedule' ->> 'trigger' FROM policies d WHERE d.is_default), 'manual') <> 'on_available_delay'
  AND NOT EXISTS (
      SELECT 1 FROM manual_hosts h JOIN host_policy_overrides o ON o.host_id = h.host_id
      WHERE h.policy_id = p.id AND o.settings -> 'schedule' ->> 'trigger' = 'on_available_delay'
        AND o.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed'
        AND o.settings -> 'schedule' ->> 'delay_minutes' IS NULL);

UPDATE host_policy_overrides o
SET settings = jsonb_set(o.settings, '{schedule,delay_minutes}',
                         to_jsonb(COALESCE((SELECT (d.settings -> 'schedule' ->> 'delay_minutes')::INTEGER FROM policies d WHERE d.is_default), 0))),
    updated_at = CURRENT_TIMESTAMP
FROM manual_hosts h JOIN repaired_policies r ON r.id = h.policy_id
WHERE h.host_id = o.host_id AND o.settings -> 'schedule' ->> 'trigger' = 'on_available_delay'
  AND o.settings -> 'schedule' ->> 'delay_minutes' IS NULL;

UPDATE policies p
SET settings = jsonb_set(p.settings, '{schedule,delay_minutes}', to_jsonb(r.minutes)), updated_at = CURRENT_TIMESTAMP
FROM repaired_policies r WHERE r.id = p.id;

UPDATE host_policy_overrides o
SET settings = jsonb_set(o.settings, '{schedule,delay_minutes}', to_jsonb(LEAST((h.old_start ->> 'minutes')::INTEGER, 525600))), updated_at = CURRENT_TIMESTAMP
FROM manual_hosts h
WHERE h.host_id = o.host_id AND h.certain
  AND o.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed'
  AND o.settings -> 'schedule' ->> 'delay_minutes' IS NULL
  AND COALESCE(o.settings -> 'schedule' ->> 'trigger',
               (SELECT p.settings -> 'schedule' ->> 'trigger' FROM policies p WHERE p.id = h.policy_id),
               (SELECT d.settings -> 'schedule' ->> 'trigger' FROM policies d WHERE d.is_default), 'manual') <> 'on_available_delay';

INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, kind, outcome, old_start, new_start)
SELECT x.host_id, x.source_id, COALESCE(x.source_name, ''), CASE x.new_start ->> 'start' WHEN 'refused' THEN 'delay_missing' ELSE 'start_changed' END,
       CASE WHEN x.ambiguous THEN 'ambiguous' END, x.old_start, x.new_start
FROM (
    SELECT h.host_id, h.ambiguous, h.old_start,
           pg_temp.manual_start(o.settings -> 'schedule', p.settings -> 'schedule', d.settings -> 'schedule') AS new_start,
           CASE WHEN o.settings -> 'schedule' ->> 'patch_delay_type' IS NOT NULL THEN NULL
                WHEN p.settings -> 'schedule' ->> 'patch_delay_type' IS NOT NULL THEN p.id ELSE d.id END AS source_id,
           CASE WHEN o.settings -> 'schedule' ->> 'patch_delay_type' IS NOT NULL THEN NULL
                WHEN p.settings -> 'schedule' ->> 'patch_delay_type' IS NOT NULL THEN p.name ELSE d.name END AS source_name
    FROM manual_hosts h
    LEFT JOIN host_policy_overrides o ON o.host_id = h.host_id
    LEFT JOIN policies p ON p.id = h.policy_id
    LEFT JOIN policies d ON d.is_default
) x
WHERE x.ambiguous OR x.new_start <> x.old_start
ON CONFLICT (host_id, kind) DO NOTHING;

DROP TABLE pg_temp.repaired_policies;
DROP TABLE pg_temp.manual_hosts;
DROP FUNCTION pg_temp.manual_start(JSONB, JSONB, JSONB);
DROP FUNCTION pg_temp.legacy_start(TEXT, INTEGER, TEXT);
DROP FUNCTION pg_temp.start_time(TEXT);
