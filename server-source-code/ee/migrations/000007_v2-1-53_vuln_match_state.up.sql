ALTER TABLE vuln_scans ADD COLUMN IF NOT EXISTS touched_at TIMESTAMPTZ;

ALTER TABLE vuln_host_state ADD COLUMN IF NOT EXISTS matched_at TIMESTAMPTZ;
UPDATE vuln_host_state s SET matched_at = s.last_scan_at
WHERE s.matched_at IS NULL
  AND EXISTS (SELECT 1 FROM vuln_scans v WHERE v.host_id = s.host_id AND v.status IN ('completed', 'partial'));

CREATE TABLE IF NOT EXISTS vuln_lookup_log (
    id BIGSERIAL PRIMARY KEY,
    cve_id TEXT NOT NULL,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS vuln_lookup_log_fetched_idx ON vuln_lookup_log (fetched_at);
INSERT INTO vuln_lookup_log (cve_id, fetched_at)
SELECT id, full_fetched_at FROM vuln_cves
WHERE full_fetched_at >= date_trunc('month', NOW())
  AND NOT EXISTS (SELECT 1 FROM vuln_lookup_log);

ALTER TABLE host_vulnerabilities DROP CONSTRAINT IF EXISTS host_vulnerabilities_pkey;
ALTER TABLE host_vulnerabilities ADD CONSTRAINT host_vulnerabilities_pkey PRIMARY KEY (host_id, cve_id, package_name, source_package);
