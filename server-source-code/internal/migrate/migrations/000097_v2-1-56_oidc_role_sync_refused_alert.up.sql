INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES
    (gen_random_uuid()::TEXT, 'oidc_role_sync_refused', true, 'warning', false, true, 'security', NOW())
ON CONFLICT (alert_type) DO NOTHING;
