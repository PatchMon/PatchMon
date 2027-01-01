-- Only false is copied: true was the column's default in 1.4.x and changes nothing, so as an override it would only stop policies.
INSERT INTO host_policy_overrides AS o (host_id, settings, legacy_copy)
SELECT id, '{"version": 1, "reporting": {"host_down_alerts": false}}'::jsonb, true
FROM hosts WHERE NOT host_down_alerts_enabled
ON CONFLICT (host_id) DO UPDATE
SET settings = o.settings || jsonb_build_object('reporting',
        CASE jsonb_typeof(o.settings -> 'reporting') WHEN 'object' THEN o.settings -> 'reporting' ELSE '{}'::jsonb END || '{"host_down_alerts": false}'::jsonb)
WHERE o.settings -> 'reporting' -> 'host_down_alerts' IS DISTINCT FROM 'false'::jsonb;
