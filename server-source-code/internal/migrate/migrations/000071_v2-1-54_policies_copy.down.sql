DELETE FROM host_policy_overrides WHERE legacy_copy;
DELETE FROM policies WHERE id = 'policy-default' OR id IN (SELECT id FROM patch_policies);
