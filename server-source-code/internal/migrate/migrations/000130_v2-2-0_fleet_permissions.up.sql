ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_view_fleet BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_manage_fleet BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions SET can_view_fleet = true, can_manage_fleet = true WHERE role IN ('superadmin', 'admin');
