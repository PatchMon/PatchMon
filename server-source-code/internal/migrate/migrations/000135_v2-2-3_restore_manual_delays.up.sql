ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion', 'delay_missing'));

-- delay_minutes is also the delay of the on_available_delay trigger, so nothing is restored where that trigger would use it.
-- Keep the winner's ORDER BY in step with GetAssignedPolicyForHost.
WITH delays AS (
    SELECT pp.id AS policy_id, LEAST(pp.delay_minutes, 525600) AS minutes
    FROM patch_policies pp WHERE pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0
), only_delay AS (
    SELECT min(d.minutes) AS minutes FROM delays d
    WHERE EXISTS (SELECT 1 FROM patch_policy_assignments a WHERE a.patch_policy_id = d.policy_id)
    HAVING count(DISTINCT d.minutes) = 1
), default_policy AS (
    SELECT created_at, settings -> 'schedule' ->> 'trigger' AS trigger FROM policies WHERE is_default
), lost AS (
    SELECT p.id, p.name, d.minutes, COALESCE(p.settings -> 'schedule' ->> 'trigger', (SELECT trigger FROM default_policy), 'manual') AS trigger
    FROM policies p JOIN delays d ON d.policy_id = p.id
    WHERE p.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed' AND p.settings -> 'schedule' ->> 'delay_minutes' IS NULL
), covered AS (
    SELECT DISTINCT a.policy_id, COALESCE(m.host_id, a.target_id) AS host_id
    FROM policy_assignments a
    LEFT JOIN host_group_memberships m ON a.target_type = 'group' AND m.host_group_id = a.target_id
    WHERE a.target_type = 'host' OR m.host_id IS NOT NULL
), unsafe AS (
    SELECT l.id FROM lost l
    WHERE l.trigger = 'on_available_delay'
       OR EXISTS (
           SELECT 1 FROM covered c JOIN host_policy_overrides o ON o.host_id = c.host_id
           WHERE c.policy_id = l.id AND o.settings -> 'schedule' ->> 'trigger' = 'on_available_delay'
             AND o.settings -> 'schedule' ->> 'delay_minutes' IS NULL)
), hosts_now AS (
    SELECT h.id AS host_id, h.created_at, w.id AS policy_id, w.name AS policy_name, o.settings -> 'schedule' ->> 'patch_delay_type' AS own_type,
           o.settings -> 'schedule' ->> 'delay_minutes' AS own_minutes,
           COALESCE(o.settings -> 'schedule' ->> 'trigger', w.settings -> 'schedule' ->> 'trigger', (SELECT trigger FROM default_policy), 'manual') AS trigger
    FROM hosts h
    LEFT JOIN host_policy_overrides o ON o.host_id = h.id
    LEFT JOIN LATERAL (
        SELECT q.id, q.name, q.settings
        FROM policy_assignments pa JOIN policies q ON q.id = pa.policy_id
        WHERE NOT q.is_default
          AND ((pa.target_type = 'host' AND pa.target_id = h.id)
               OR (pa.target_type = 'group' AND EXISTS (
                    SELECT 1 FROM host_group_memberships m WHERE m.host_id = h.id AND m.host_group_id = pa.target_id)))
        ORDER BY (pa.target_type = 'host') DESC, q.priority, q.created_at, q.id
        LIMIT 1
    ) w ON true
), broken AS (
    SELECT n.host_id,
           n.trigger <> 'on_available_delay'
           AND n.created_at <= (SELECT created_at FROM default_policy)
           AND EXISTS (
               SELECT 1 FROM patch_policy_assignments a JOIN delays d ON d.policy_id = a.patch_policy_id
               WHERE (a.target_type = 'host' AND a.target_id = n.host_id)
                  OR (a.target_type = 'host_group'
                      AND EXISTS (SELECT 1 FROM host_group_memberships m WHERE m.host_id = n.host_id AND m.host_group_id = a.target_id)
                      AND NOT EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.host_id = n.host_id AND e.patch_policy_id = d.policy_id))
           ) AS certain
    FROM hosts_now n WHERE n.own_type = 'delayed' AND n.own_minutes IS NULL
), fixed_policies AS (
    UPDATE policies p SET settings = jsonb_set(p.settings, '{schedule,delay_minutes}', to_jsonb(l.minutes)), updated_at = CURRENT_TIMESTAMP
    FROM lost l WHERE l.id = p.id AND l.id NOT IN (SELECT id FROM unsafe)
    RETURNING p.id
), fixed_overrides AS (
    UPDATE host_policy_overrides o SET settings = jsonb_set(o.settings, '{schedule,delay_minutes}', to_jsonb(d.minutes)), updated_at = CURRENT_TIMESTAMP
    FROM broken b CROSS JOIN only_delay d WHERE b.host_id = o.host_id AND b.certain
    RETURNING o.host_id
)
INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, kind)
SELECT b.host_id, NULL, '', 'delay_missing' FROM broken b WHERE b.host_id NOT IN (SELECT host_id FROM fixed_overrides)
UNION ALL
SELECT n.host_id, n.policy_id, n.policy_name, 'delay_missing' FROM hosts_now n
WHERE n.policy_id IN (SELECT id FROM unsafe) AND n.own_type IS NULL AND n.own_minutes IS NULL
ON CONFLICT (host_id, kind) DO NOTHING;
