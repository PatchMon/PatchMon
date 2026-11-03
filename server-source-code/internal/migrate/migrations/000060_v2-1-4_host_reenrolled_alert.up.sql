INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES (gen_random_uuid()::TEXT, 'host_reenrolled', true, 'warning', false, true, 'host', NOW())
ON CONFLICT (alert_type) DO NOTHING;

INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT gen_random_uuid()::TEXT, 'internal-alerts', '["host_reenrolled"]'::jsonb, 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes
    WHERE destination_id = 'internal-alerts' AND event_types = '["host_reenrolled"]'::jsonb
  );
