CREATE TABLE IF NOT EXISTS vuln_inventories (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    collected_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    agent_version TEXT NOT NULL DEFAULT '',
    inventory JSONB NOT NULL
);

CREATE TABLE IF NOT EXISTS vuln_scans (
    id TEXT PRIMARY KEY,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    trigger TEXT NOT NULL DEFAULT 'agent',
    status TEXT NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at TIMESTAMPTZ,
    items_total INTEGER NOT NULL DEFAULT 0,
    items_sent INTEGER NOT NULL DEFAULT 0,
    cache_hits INTEGER NOT NULL DEFAULT 0,
    cves_found INTEGER NOT NULL DEFAULT 0,
    error TEXT
);
CREATE INDEX IF NOT EXISTS vuln_scans_host_started_idx ON vuln_scans (host_id, started_at DESC);
CREATE INDEX IF NOT EXISTS vuln_scans_started_idx ON vuln_scans (started_at DESC);

CREATE TABLE IF NOT EXISTS vuln_scan_requests (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    day DATE NOT NULL,
    count INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (host_id, day)
);

CREATE TABLE IF NOT EXISTS vuln_match_cache (
    item_key TEXT PRIMARY KEY,
    kind TEXT NOT NULL,
    status TEXT NOT NULL,
    hits JSONB NOT NULL,
    total INTEGER NOT NULL DEFAULT 0,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS vuln_match_cache_fetched_idx ON vuln_match_cache (fetched_at);

CREATE TABLE IF NOT EXISTS vuln_cves (
    id TEXT PRIMARY KEY,
    severity TEXT NOT NULL DEFAULT 'unknown',
    cvss REAL,
    cvss_vector TEXT,
    epss REAL,
    epss_percentile REAL,
    kev BOOLEAN NOT NULL DEFAULT FALSE,
    kev_ransomware BOOLEAN NOT NULL DEFAULT FALSE,
    has_exploit BOOLEAN NOT NULL DEFAULT FALSE,
    remote BOOLEAN NOT NULL DEFAULT FALSE,
    published TIMESTAMPTZ,
    summary TEXT,
    doc JSONB NOT NULL,
    full_doc JSONB,
    full_fetched_at TIMESTAMPTZ,
    fetched_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS host_vulnerabilities (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    cve_id TEXT NOT NULL,
    package_name TEXT NOT NULL,
    source_package TEXT NOT NULL DEFAULT '',
    installed_version TEXT NOT NULL DEFAULT '',
    fixed_version TEXT,
    candidate_version TEXT,
    source TEXT NOT NULL,
    status TEXT NOT NULL,
    exposed BOOLEAN NOT NULL DEFAULT FALSE,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (host_id, cve_id, package_name)
);
CREATE INDEX IF NOT EXISTS host_vulnerabilities_cve_idx ON host_vulnerabilities (cve_id);

CREATE TABLE IF NOT EXISTS host_security_findings (
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    kind TEXT NOT NULL,
    ref TEXT NOT NULL,
    severity TEXT NOT NULL,
    title TEXT NOT NULL,
    detail TEXT NOT NULL DEFAULT '',
    data JSONB,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (host_id, kind, ref)
);
CREATE INDEX IF NOT EXISTS host_security_findings_kind_idx ON host_security_findings (kind);

CREATE TABLE IF NOT EXISTS vuln_host_state (
    host_id TEXT PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
    risk REAL NOT NULL DEFAULT 0,
    cves INTEGER NOT NULL DEFAULT 0,
    critical INTEGER NOT NULL DEFAULT 0,
    high INTEGER NOT NULL DEFAULT 0,
    medium INTEGER NOT NULL DEFAULT 0,
    low INTEGER NOT NULL DEFAULT 0,
    kev INTEGER NOT NULL DEFAULT 0,
    fixable INTEGER NOT NULL DEFAULT 0,
    no_fix INTEGER NOT NULL DEFAULT 0,
    reboot INTEGER NOT NULL DEFAULT 0,
    exposed BOOLEAN NOT NULL DEFAULT FALSE,
    firewall_backend TEXT NOT NULL DEFAULT 'none',
    firewall_active BOOLEAN NOT NULL DEFAULT FALSE,
    reboot_required BOOLEAN NOT NULL DEFAULT FALSE,
    findings INTEGER NOT NULL DEFAULT 0,
    kernel_running TEXT NOT NULL DEFAULT '',
    kernel_candidate TEXT NOT NULL DEFAULT '',
    kernel_cves_running INTEGER NOT NULL DEFAULT 0,
    kernel_cves_candidate INTEGER NOT NULL DEFAULT 0,
    last_scan_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS vuln_risk_history (
    day DATE NOT NULL,
    host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
    risk REAL NOT NULL,
    critical INTEGER NOT NULL DEFAULT 0,
    high INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (day, host_id)
);
