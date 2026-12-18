ALTER TABLE settings DROP COLUMN IF EXISTS portal_signin_enabled;
DROP INDEX IF EXISTS users_portal_subject_key;
ALTER TABLE users DROP COLUMN IF EXISTS portal_subject;
