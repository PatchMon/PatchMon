ALTER TABLE users ADD COLUMN IF NOT EXISTS oidc_relink_allowed_until TIMESTAMP(3);
ALTER TABLE users ADD COLUMN IF NOT EXISTS oidc_relink_email TEXT;
