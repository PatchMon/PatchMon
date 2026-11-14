DELETE FROM notification_routes WHERE destination_id = 'internal-alerts' AND event_types = '["rollout_halted"]'::jsonb;
