DELETE FROM policies WHERE id = 'policy-default' OR id IN (SELECT id FROM patch_policies);
UPDATE host_policy_overrides SET trigger = NULL
WHERE trigger = 'manual' AND host_id IN (SELECT host_id FROM patch_policy_exclusions);
