-- hosts.host_down_alerts_enabled stays for older servers and API clients; the server writes both from now on.
INSERT INTO host_policy_overrides AS o (host_id, settings, legacy_copy)
SELECT id, jsonb_build_object('version', 1, 'reporting', jsonb_build_object('host_down_alerts', host_down_alerts_enabled)), true
FROM hosts WHERE host_down_alerts_enabled IS NOT NULL
ON CONFLICT (host_id) DO UPDATE
SET settings = o.settings || jsonb_build_object('reporting',
        CASE jsonb_typeof(o.settings -> 'reporting') WHEN 'object' THEN o.settings -> 'reporting' ELSE '{}'::jsonb END || (EXCLUDED.settings -> 'reporting'))
WHERE o.settings -> 'reporting' -> 'host_down_alerts' IS DISTINCT FROM EXCLUDED.settings -> 'reporting' -> 'host_down_alerts';
