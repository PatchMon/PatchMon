UPDATE host_policy_overrides o SET settings = o.settings #- '{schedule,trigger}', updated_at = CURRENT_TIMESTAMP
FROM policy_upgrade_notes n
WHERE n.host_id = o.host_id AND n.kind = 'patch_exclusion' AND n.outcome = 'set_to_manual'
  AND o.legacy_copy AND o.settings -> 'schedule' ->> 'trigger' = 'manual';

DELETE FROM policy_upgrade_notes WHERE kind = 'patch_exclusion';
ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations'));
ALTER TABLE policy_upgrade_notes DROP COLUMN IF EXISTS outcome;
