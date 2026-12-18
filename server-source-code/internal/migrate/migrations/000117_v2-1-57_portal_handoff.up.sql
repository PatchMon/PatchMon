ALTER TABLE users ADD COLUMN IF NOT EXISTS portal_subject TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS users_portal_subject_key ON users (portal_subject) WHERE portal_subject IS NOT NULL;
ALTER TABLE settings ADD COLUMN IF NOT EXISTS portal_signin_enabled BOOLEAN NOT NULL DEFAULT true;
