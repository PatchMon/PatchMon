ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_manage_approval_rules BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions SET can_manage_approval_rules = true WHERE role = 'superadmin';
