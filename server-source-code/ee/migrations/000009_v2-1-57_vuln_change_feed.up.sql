CREATE TABLE IF NOT EXISTS vuln_feed_state (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    cursor TEXT,
    next_poll_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    status TEXT NOT NULL DEFAULT 'new',
    stopped_licence TEXT,
    failures INTEGER NOT NULL DEFAULT 0,
    last_error TEXT,
    last_polled_at TIMESTAMPTZ,
    last_success_at TIMESTAMPTZ,
    resync_active BOOLEAN NOT NULL DEFAULT FALSE,
    resync_after TEXT NOT NULL DEFAULT '',
    resync_cursor TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE vuln_cves ADD COLUMN IF NOT EXISTS rejected BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE vuln_cves ADD COLUMN IF NOT EXISTS exploit_sources TEXT[];
ALTER TABLE vuln_cves ADD COLUMN IF NOT EXISTS fixed_in_count INTEGER;
ALTER TABLE vuln_cves ADD COLUMN IF NOT EXISTS windows_fixes_count INTEGER;

INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, auto_assign_enabled, notification_enabled, category, updated_at)
VALUES (gen_random_uuid()::TEXT, 'vuln_cve_escalated', true, 'critical', false, true, 'security', NOW()),
       (gen_random_uuid()::TEXT, 'vuln_fix_available', true, 'informational', false, true, 'security', NOW())
ON CONFLICT (alert_type) DO NOTHING;

INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, match_rules, enabled, created_at, updated_at)
SELECT gen_random_uuid()::TEXT, 'internal-alerts', t.types, 'informational', '[]'::jsonb, '[]'::jsonb, NULL, true, NOW(), NOW()
FROM (VALUES ('["vuln_cve_escalated"]'::jsonb), ('["vuln_fix_available"]'::jsonb)) AS t(types)
WHERE EXISTS (SELECT 1 FROM notification_destinations WHERE id = 'internal-alerts')
  AND NOT EXISTS (
    SELECT 1 FROM notification_routes r
    WHERE r.destination_id = 'internal-alerts' AND r.event_types = t.types
  );
