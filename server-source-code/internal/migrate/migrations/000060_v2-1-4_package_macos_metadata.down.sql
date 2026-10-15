DROP INDEX IF EXISTS idx_packages_deprecated_or_disabled;

ALTER TABLE host_packages DROP COLUMN IF EXISTS installed_on_request;
ALTER TABLE packages DROP COLUMN IF EXISTS auto_updates;
ALTER TABLE packages DROP COLUMN IF EXISTS deprecation_reason;
ALTER TABLE packages DROP COLUMN IF EXISTS disabled;
ALTER TABLE packages DROP COLUMN IF EXISTS deprecated;
ALTER TABLE packages DROP COLUMN IF EXISTS homepage;
