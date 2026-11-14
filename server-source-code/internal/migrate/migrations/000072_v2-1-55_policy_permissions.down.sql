DROP TRIGGER IF EXISTS host_groups_forget_policy_targets ON host_groups;
DROP TRIGGER IF EXISTS hosts_forget_policy_targets ON hosts;
DROP FUNCTION IF EXISTS policies_forget_deleted_groups();
DROP FUNCTION IF EXISTS policies_forget_deleted_hosts();
ALTER TABLE role_permissions DROP COLUMN IF EXISTS can_manage_policies;
