ALTER TABLE packages ADD COLUMN IF NOT EXISTS homepage TEXT;
ALTER TABLE packages ADD COLUMN IF NOT EXISTS deprecated BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE packages ADD COLUMN IF NOT EXISTS disabled BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE packages ADD COLUMN IF NOT EXISTS deprecation_reason TEXT;
ALTER TABLE packages ADD COLUMN IF NOT EXISTS auto_updates BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS installed_on_request BOOLEAN;

CREATE INDEX IF NOT EXISTS idx_packages_deprecated_or_disabled ON packages (name) WHERE deprecated OR disabled;
