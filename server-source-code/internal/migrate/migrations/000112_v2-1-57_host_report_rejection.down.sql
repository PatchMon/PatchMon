DELETE FROM alert_config WHERE alert_type = 'host_report_rejected';

ALTER TABLE hosts DROP COLUMN IF EXISTS report_rejected_message;
ALTER TABLE hosts DROP COLUMN IF EXISTS report_rejected_reason;
ALTER TABLE hosts DROP COLUMN IF EXISTS report_rejected_at;
