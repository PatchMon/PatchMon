ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_view_calendar BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS can_subscribe_calendar BOOLEAN NOT NULL DEFAULT false;

UPDATE role_permissions
SET can_view_calendar = true, can_subscribe_calendar = true
WHERE can_view_hosts OR can_view_reports OR can_view_dashboard;
