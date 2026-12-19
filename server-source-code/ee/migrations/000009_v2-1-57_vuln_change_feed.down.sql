DELETE FROM notification_routes WHERE destination_id = 'internal-alerts'
  AND event_types IN ('["vuln_cve_escalated"]'::jsonb, '["vuln_fix_available"]'::jsonb);
DELETE FROM alert_config WHERE alert_type IN ('vuln_cve_escalated', 'vuln_fix_available');
ALTER TABLE vuln_cves DROP COLUMN IF EXISTS windows_fixes_count;
ALTER TABLE vuln_cves DROP COLUMN IF EXISTS fixed_in_count;
ALTER TABLE vuln_cves DROP COLUMN IF EXISTS exploit_sources;
ALTER TABLE vuln_cves DROP COLUMN IF EXISTS rejected;
DROP TABLE IF EXISTS vuln_feed_state;
