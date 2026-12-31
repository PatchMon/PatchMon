ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion', 'delay_missing'));

UPDATE policies p
SET settings = jsonb_set(p.settings, '{schedule,delay_minutes}', to_jsonb(LEAST(pp.delay_minutes, 525600))), updated_at = CURRENT_TIMESTAMP
FROM patch_policies pp
WHERE pp.id = p.id AND pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0
  AND p.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed'
  AND p.settings -> 'schedule' ->> 'delay_minutes' IS NULL;

-- An override is only repaired when the upgrade could have given it one number and no other; the rest are listed.
WITH delays AS (
    SELECT a.target_type, a.target_id, a.patch_policy_id, LEAST(pp.delay_minutes, 525600) AS minutes
    FROM patch_policy_assignments a JOIN patch_policies pp ON pp.id = a.patch_policy_id
    WHERE pp.patch_delay_type = 'delayed' AND pp.delay_minutes > 0
), only_delay AS (
    SELECT min(minutes) AS minutes FROM delays HAVING count(DISTINCT minutes) = 1
), broken AS (
    SELECT o.host_id,
           h.created_at <= (SELECT created_at FROM policies WHERE is_default)
           AND EXISTS (
               SELECT 1 FROM delays d
               WHERE (d.target_type = 'host' AND d.target_id = o.host_id)
                  OR (d.target_type = 'host_group'
                      AND EXISTS (SELECT 1 FROM host_group_memberships m WHERE m.host_id = o.host_id AND m.host_group_id = d.target_id)
                      AND NOT EXISTS (SELECT 1 FROM patch_policy_exclusions e WHERE e.host_id = o.host_id AND e.patch_policy_id = d.patch_policy_id))
           ) AS from_upgrade
    FROM host_policy_overrides o JOIN hosts h ON h.id = o.host_id
    WHERE o.settings -> 'schedule' ->> 'patch_delay_type' = 'delayed'
      AND o.settings -> 'schedule' ->> 'delay_minutes' IS NULL
), repaired AS (
    UPDATE host_policy_overrides o
    SET settings = jsonb_set(o.settings, '{schedule,delay_minutes}', to_jsonb(d.minutes)), updated_at = CURRENT_TIMESTAMP
    FROM broken b CROSS JOIN only_delay d
    WHERE b.host_id = o.host_id AND b.from_upgrade
    RETURNING o.host_id
)
INSERT INTO policy_upgrade_notes (host_id, policy_name, kind)
SELECT b.host_id, '', 'delay_missing' FROM broken b
WHERE NOT EXISTS (SELECT 1 FROM repaired r WHERE r.host_id = b.host_id)
ON CONFLICT (host_id, kind) DO NOTHING;
