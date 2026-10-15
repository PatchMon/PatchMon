ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS homepage TEXT;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS deprecated BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS disabled BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS deprecation_reason TEXT;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS auto_updates BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS installed_on_request BOOLEAN;
ALTER TABLE host_packages ADD COLUMN IF NOT EXISTS category TEXT;

CREATE INDEX IF NOT EXISTS idx_host_packages_category ON host_packages (package_id, category) WHERE category IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_host_packages_deprecated_or_disabled ON host_packages (package_id) WHERE deprecated OR disabled;
