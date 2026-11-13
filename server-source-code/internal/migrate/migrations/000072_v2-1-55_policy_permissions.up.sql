ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_manage_policies BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions SET can_manage_policies = true WHERE can_manage_patching = true;

DELETE FROM policy_assignments pa
WHERE (pa.target_type = 'host' AND NOT EXISTS (SELECT 1 FROM hosts h WHERE h.id = pa.target_id))
   OR (pa.target_type = 'group' AND NOT EXISTS (SELECT 1 FROM host_groups g WHERE g.id = pa.target_id));

DELETE FROM coordination_rule_targets t
WHERE (t.target_type = 'host' AND NOT EXISTS (SELECT 1 FROM hosts h WHERE h.id = t.target_id))
   OR (t.target_type = 'group' AND NOT EXISTS (SELECT 1 FROM host_groups g WHERE g.id = t.target_id));

-- policy_assignments and coordination_rule_targets point at hosts or groups by type, so no foreign key can clean them up.
CREATE OR REPLACE FUNCTION policies_forget_deleted_hosts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM policy_assignments WHERE target_type = 'host' AND target_id IN (SELECT id FROM gone);
    DELETE FROM coordination_rule_targets WHERE target_type = 'host' AND target_id IN (SELECT id FROM gone);
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION policies_forget_deleted_groups() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM policy_assignments WHERE target_type = 'group' AND target_id IN (SELECT id FROM gone);
    DELETE FROM coordination_rule_targets WHERE target_type = 'group' AND target_id IN (SELECT id FROM gone);
    RETURN NULL;
END $$;

DROP TRIGGER IF EXISTS hosts_forget_policy_targets ON hosts;
CREATE TRIGGER hosts_forget_policy_targets AFTER DELETE ON hosts
    REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION policies_forget_deleted_hosts();

DROP TRIGGER IF EXISTS host_groups_forget_policy_targets ON host_groups;
CREATE TRIGGER host_groups_forget_policy_targets AFTER DELETE ON host_groups
    REFERENCING OLD TABLE AS gone FOR EACH STATEMENT EXECUTE FUNCTION policies_forget_deleted_groups();
