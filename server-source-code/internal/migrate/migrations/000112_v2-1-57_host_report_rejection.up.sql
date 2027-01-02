ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_at TIMESTAMP(3);
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_reason TEXT;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS report_rejected_message TEXT;

INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES (gen_random_uuid()::TEXT, 'host_report_rejected', true, 'warning', false, true, 'host', NOW())
ON CONFLICT (alert_type) DO NOTHING;
