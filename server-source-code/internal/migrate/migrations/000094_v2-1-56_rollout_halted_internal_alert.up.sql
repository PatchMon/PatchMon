INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT gen_random_uuid()::TEXT, 'internal-alerts', '["rollout_halted"]'::jsonb, 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes
    WHERE destination_id = 'internal-alerts'
      AND (event_types @> '["rollout_halted"]'::jsonb OR event_types @> '["*"]'::jsonb)
  );
