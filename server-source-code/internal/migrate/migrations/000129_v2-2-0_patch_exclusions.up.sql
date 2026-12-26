ALTER TABLE policy_upgrade_notes ADD COLUMN IF NOT EXISTS outcome TEXT;
ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion'));

-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost. Exclusions never applied to a host assigned to the policy itself.
WITH excluded AS (
    SELECT e.host_id, p.id AS policy_id, p.name AS policy_name, p.priority, COALESCE(w.policy_id = p.id, false) AS wins
    FROM patch_policy_exclusions e
    JOIN policies p ON p.id = e.patch_policy_id AND NOT p.is_default
    LEFT JOIN LATERAL (
        SELECT q.id AS policy_id
        FROM policy_assignments pa
        JOIN policies q ON q.id = pa.policy_id
        WHERE NOT q.is_default
          AND ((pa.target_type = 'host' AND pa.target_id = e.host_id)
               OR (pa.target_type = 'group' AND EXISTS (
                    SELECT 1 FROM host_group_memberships m WHERE m.host_id = e.host_id AND m.host_group_id = pa.target_id)))
        ORDER BY (pa.target_type = 'host') DESC, q.priority, q.created_at, q.id
        LIMIT 1
    ) w ON true
    WHERE NOT EXISTS (SELECT 1 FROM policy_assignments d WHERE d.target_type = 'host' AND d.target_id = e.host_id AND d.policy_id = p.id)
), per_host AS (
    SELECT host_id, bool_or(wins) AS wins,
           (array_agg(policy_id ORDER BY wins DESC, priority, policy_id))[1] AS policy_id,
           CASE WHEN bool_or(wins) THEN (array_agg(policy_name ORDER BY wins DESC, priority, policy_id))[1]
                ELSE string_agg(policy_name, ', ' ORDER BY priority, policy_id) END AS policy_name
    FROM excluded
    GROUP BY host_id
), current_schedule AS (
    SELECT host_id, legacy_copy, CASE jsonb_typeof(settings -> 'schedule') WHEN 'object' THEN settings -> 'schedule' ELSE '{}'::jsonb END AS schedule
    FROM host_policy_overrides
), decided AS (
    SELECT x.host_id, x.policy_id, x.policy_name, s.schedule ->> 'trigger' AS own_trigger,
           CASE WHEN NOT x.wins THEN 'not_applied'
                WHEN s.schedule ->> 'trigger' = 'manual' THEN 'set_to_manual'
                WHEN s.schedule ->> 'trigger' IS NOT NULL
                     OR (NOT s.legacy_copy AND s.schedule - ARRAY['trigger', 'patch_delay_type', 'delay_minutes', 'fixed_time_utc'] <> '{}'::jsonb) THEN 'own_schedule'
                WHEN EXISTS (SELECT 1 FROM rollout_rings r WHERE r.policy_id = x.policy_id
                             AND r.targets @> jsonb_build_array(jsonb_build_object('type', 'host', 'id', x.host_id))) THEN 'ring'
                ELSE 'set_to_manual' END AS outcome
    FROM per_host x
    LEFT JOIN current_schedule s ON s.host_id = x.host_id
), pinned AS (
    INSERT INTO host_policy_overrides AS o (host_id, settings, legacy_copy)
    SELECT host_id, '{"version": 1, "schedule": {"trigger": "manual"}}'::jsonb, true
    FROM decided WHERE outcome = 'set_to_manual' AND own_trigger IS NULL
    ON CONFLICT (host_id) DO UPDATE
    SET settings = o.settings || jsonb_build_object('schedule',
            CASE jsonb_typeof(o.settings -> 'schedule') WHEN 'object' THEN o.settings -> 'schedule' ELSE '{}'::jsonb END || '{"trigger": "manual"}'::jsonb),
        updated_at = CURRENT_TIMESTAMP
)
INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, kind, outcome)
SELECT host_id, policy_id, policy_name, 'patch_exclusion', outcome FROM decided
WHERE NOT (outcome = 'not_applied' AND own_trigger IS NOT DISTINCT FROM 'manual')
ON CONFLICT (host_id, kind) DO NOTHING;

-- From 2.2.0 a succeeded ring host without a waiting reason counts as passed, so open rollouts get their hosts checked once more.
UPDATE rollout_ring_hosts rh SET waiting_reason = 'waiting for the check after its patch run'
FROM rollouts ro
WHERE ro.id = rh.rollout_id AND ro.status IN ('running', 'soaking', 'halted') AND rh.ring_ordinal = ro.current_ring
  AND rh.status = 'succeeded' AND rh.patch_run_id IS NOT NULL AND rh.waiting_reason IS NULL;
