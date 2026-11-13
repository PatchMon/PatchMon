ALTER TABLE role_permissions DROP COLUMN IF EXISTS can_manage_license;
DROP TABLE IF EXISTS license_seat_ledger;
DROP TABLE IF EXISTS license_documents;
DROP TABLE IF EXISTS license_state;
-- install_identity is kept: a new install ID would orphan every licence bound to this one.
