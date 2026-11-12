DELETE FROM alert_config WHERE alert_type IN ('host_reboot_completed', 'host_reboot_failed');
DROP TABLE IF EXISTS host_reboots;
ALTER TABLE patch_runs DROP CONSTRAINT IF EXISTS patch_runs_reboot_policy_check;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS reboot_policy;
ALTER TABLE hosts DROP COLUMN IF EXISTS agent_permissions_updated_at;
ALTER TABLE hosts DROP COLUMN IF EXISTS agent_permissions;
ALTER TABLE role_permissions DROP COLUMN IF EXISTS can_reboot_hosts;
