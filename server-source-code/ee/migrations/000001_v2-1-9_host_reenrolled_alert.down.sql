DELETE FROM notification_routes WHERE destination_id = 'internal-alerts' AND event_types = '["host_reenrolled"]'::jsonb;
DELETE FROM alert_config WHERE alert_type = 'host_reenrolled';
