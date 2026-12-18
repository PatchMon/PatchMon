ALTER TABLE users ADD COLUMN IF NOT EXISTS portal_relink_allowed_until TIMESTAMP(3);
ALTER TABLE users ADD COLUMN IF NOT EXISTS portal_relink_email TEXT;
