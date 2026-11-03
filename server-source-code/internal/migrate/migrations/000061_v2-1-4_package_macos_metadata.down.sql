DROP INDEX IF EXISTS idx_host_packages_deprecated_or_disabled;
DROP INDEX IF EXISTS idx_host_packages_category;

ALTER TABLE host_packages DROP COLUMN IF EXISTS category;
ALTER TABLE host_packages DROP COLUMN IF EXISTS installed_on_request;
ALTER TABLE host_packages DROP COLUMN IF EXISTS auto_updates;
ALTER TABLE host_packages DROP COLUMN IF EXISTS deprecation_reason;
ALTER TABLE host_packages DROP COLUMN IF EXISTS disabled;
ALTER TABLE host_packages DROP COLUMN IF EXISTS deprecated;
ALTER TABLE host_packages DROP COLUMN IF EXISTS homepage;
