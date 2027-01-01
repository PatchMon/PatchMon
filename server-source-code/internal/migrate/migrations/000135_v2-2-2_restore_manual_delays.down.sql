DELETE FROM policy_upgrade_notes WHERE kind IN ('delay_missing', 'start_changed');
ALTER TABLE policy_upgrade_notes DROP CONSTRAINT IF EXISTS policy_upgrade_notes_kind_check;
ALTER TABLE policy_upgrade_notes ADD CONSTRAINT policy_upgrade_notes_kind_check CHECK (kind IN ('multi_group', 'legacy_integrations', 'patch_exclusion'));
ALTER TABLE policy_upgrade_notes DROP COLUMN IF EXISTS new_start;
ALTER TABLE policy_upgrade_notes DROP COLUMN IF EXISTS old_start;
