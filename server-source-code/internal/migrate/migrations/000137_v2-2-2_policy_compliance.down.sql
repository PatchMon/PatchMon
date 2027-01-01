-- The previous version refuses to save a document with this key.
UPDATE policies SET settings = settings #- '{integrations,compliance_scan_interval_minutes}'
WHERE settings -> 'integrations' ? 'compliance_scan_interval_minutes';
UPDATE host_policy_overrides SET settings = settings #- '{integrations,compliance_scan_interval_minutes}'
WHERE settings -> 'integrations' ? 'compliance_scan_interval_minutes';

ALTER TABLE hosts DROP COLUMN IF EXISTS compliance_interval_sent;
ALTER TABLE hosts DROP COLUMN IF EXISTS compliance_interval_sent_at;
ALTER TABLE hosts DROP COLUMN IF EXISTS compliance_interval_recheck_at;
ALTER TABLE hosts DROP COLUMN IF EXISTS compliance_interval_sending_at;
ALTER TABLE hosts DROP COLUMN IF EXISTS compliance_interval_resent;
