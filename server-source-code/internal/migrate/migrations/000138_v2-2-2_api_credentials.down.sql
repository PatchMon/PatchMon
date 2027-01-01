-- Without the column a limited credential would reach every host.
UPDATE auto_enrollment_tokens SET is_active = false WHERE allowed_host_group_ids IS NOT NULL;
ALTER TABLE auto_enrollment_tokens DROP COLUMN IF EXISTS allowed_host_group_ids;

ALTER TABLE compliance_scans DROP COLUMN IF EXISTS api_credential_name;
ALTER TABLE compliance_scans DROP COLUMN IF EXISTS api_credential_id;
ALTER TABLE host_reboots DROP COLUMN IF EXISTS api_credential_name;
ALTER TABLE host_reboots DROP COLUMN IF EXISTS api_credential_id;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS api_credential_name;
ALTER TABLE patch_runs DROP COLUMN IF EXISTS api_credential_id;
