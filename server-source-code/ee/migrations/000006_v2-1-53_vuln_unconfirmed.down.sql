DROP TABLE IF EXISTS vuln_manual_requests;
ALTER TABLE vuln_scans DROP COLUMN IF EXISTS items_unanswered;
ALTER TABLE vuln_match_cache DROP COLUMN IF EXISTS truncated;
ALTER TABLE vuln_host_state DROP COLUMN IF EXISTS unconfirmed;
