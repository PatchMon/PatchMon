DROP TABLE IF EXISTS auto_patch_hosts;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_patch_last_slot;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_reboot;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_patch_stagger_minutes;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_patch_time;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_patch_days;
ALTER TABLE patch_policies DROP COLUMN IF EXISTS auto_patch_enabled;
