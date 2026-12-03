INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT gen_random_uuid()::TEXT, 'internal-alerts', jsonb_build_array(e.event_type), 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
FROM (VALUES ('patch_run_failed'), ('host_reboot_failed'), ('compliance_scan_failed')) AS e(event_type)
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes r
    WHERE r.destination_id = 'internal-alerts'
      AND (r.event_types @> jsonb_build_array(e.event_type) OR r.event_types @> '["*"]'::jsonb)
  );
