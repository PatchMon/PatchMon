-- 000066: automated patching schedule on patch_policies.
--
--   auto_patch_days             csv of weekday numbers, 0=Sunday .. 6=Saturday
--   auto_patch_time             HH:MM in the organization timezone
--   auto_patch_stagger_minutes  gap between the start of one host and the next
--   auto_patch_last_slot        UTC. Slots at or before it never fire. Set to the
--                               slot when one is claimed, and to the current time
--                               when the schedule is saved.
--
-- auto_patch_hosts lists the hosts that may be patched without an operator. A
-- host that is not in it is never patched automatically, whatever its policy says.

ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_patch_enabled BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_patch_days TEXT;
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_patch_time TEXT;
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_patch_stagger_minutes INTEGER NOT NULL DEFAULT 10;
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_reboot BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE patch_policies ADD COLUMN IF NOT EXISTS auto_patch_last_slot TIMESTAMP(3);

CREATE TABLE IF NOT EXISTS auto_patch_hosts (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    enabled_by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMP(3) NOT NULL
);
