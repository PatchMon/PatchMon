DELETE FROM host_vulnerabilities a USING host_vulnerabilities b
WHERE a.host_id = b.host_id AND a.cve_id = b.cve_id AND a.package_name = b.package_name AND a.source_package > b.source_package;
ALTER TABLE host_vulnerabilities DROP CONSTRAINT IF EXISTS host_vulnerabilities_pkey;
ALTER TABLE host_vulnerabilities ADD CONSTRAINT host_vulnerabilities_pkey PRIMARY KEY (host_id, cve_id, package_name);
DROP TABLE IF EXISTS vuln_lookup_log;
ALTER TABLE vuln_host_state DROP COLUMN IF EXISTS matched_at;
ALTER TABLE vuln_scans DROP COLUMN IF EXISTS touched_at;
