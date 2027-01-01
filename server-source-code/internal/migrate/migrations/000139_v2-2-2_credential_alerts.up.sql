INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES
    ('default-api-credential-created', 'api_credential_created', true, 'warning', false, true, 'security', NOW()),
    ('default-mcp-client-added', 'mcp_client_added', true, 'warning', false, true, 'security', NOW())
ON CONFLICT DO NOTHING;

INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT e.route_id, 'internal-alerts', jsonb_build_array(e.event_type), 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
FROM (VALUES ('default-api-credential-created', 'api_credential_created'), ('default-mcp-client-added', 'mcp_client_added')) AS e(route_id, event_type)
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes r
    WHERE r.destination_id = 'internal-alerts'
      AND (r.event_types @> jsonb_build_array(e.event_type) OR r.event_types @> '["*"]'::jsonb)
  )
ON CONFLICT DO NOTHING;
