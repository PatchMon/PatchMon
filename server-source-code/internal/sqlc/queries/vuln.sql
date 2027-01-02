-- name: UpsertVulnInventory :exec
INSERT INTO vuln_inventories (host_id, collected_at, received_at, agent_version, inventory)
VALUES (@host_id, @collected_at, NOW(), @agent_version, @inventory)
ON CONFLICT (host_id) DO UPDATE SET
    collected_at = EXCLUDED.collected_at,
    received_at = NOW(),
    agent_version = EXCLUDED.agent_version,
    inventory = EXCLUDED.inventory;

-- name: GetVulnInventory :one
SELECT host_id, collected_at, received_at, agent_version, inventory
FROM vuln_inventories WHERE host_id = @host_id;

-- name: InsertVulnScan :exec
INSERT INTO vuln_scans (id, host_id, trigger, status, started_at)
VALUES (@id, @host_id, @trigger, @status, clock_timestamp());

-- name: FinishVulnScan :exec
UPDATE vuln_scans SET
    status = @status,
    finished_at = NOW(),
    items_total = @items_total,
    items_sent = @items_sent,
    cache_hits = @cache_hits,
    cves_found = @cves_found,
    items_unanswered = @items_unanswered,
    running_since = NULL,
    error = sqlc.narg(error)
WHERE id = @id;

-- name: FailStaleVulnScans :exec
UPDATE vuln_scans SET status = 'failed', finished_at = NOW(), error = CASE WHEN running_since IS NULL THEN 'Matching did not finish' ELSE @stopped::text END
WHERE status = 'matching' AND COALESCE(touched_at, started_at) < @before;

-- name: TouchVulnScan :exec
UPDATE vuln_scans SET touched_at = NOW(), running_since = NULL WHERE id = @id AND status = 'matching';

-- name: RestartVulnScan :exec
UPDATE vuln_scans SET status = 'matching', finished_at = NULL, error = NULL, touched_at = NOW(), running_since = NOW() WHERE id = @id;

-- name: VulnScanStopped :one
-- Whether the server stopped hard while it ran this scan, or while it ran another one of the same inventory.
SELECT (EXISTS (SELECT 1 FROM vuln_scans s WHERE s.id = @id AND s.running_since IS NOT NULL)
    OR EXISTS (SELECT 1 FROM vuln_scans s JOIN vuln_inventories i ON i.host_id = s.host_id
        WHERE s.host_id = @host_id AND s.id <> @id AND starts_with(s.error, @message::text) AND s.started_at >= i.received_at))::bool;

-- name: GetLastVulnScanResult :one
SELECT status, error, finished_at, items_total, items_unanswered, cves_found FROM vuln_scans WHERE host_id = @host_id AND status IN ('completed', 'partial', 'failed') ORDER BY started_at DESC, id DESC LIMIT 1;

-- name: ListVulnHostsAtCveLimit :many
SELECT l.host_id, l.status, l.error
FROM hosts h
LEFT JOIN vuln_host_state st ON st.host_id = h.id
CROSS JOIN LATERAL (
    SELECT s.host_id, s.status, s.error FROM vuln_scans s
    WHERE s.host_id = h.id
      AND s.started_at > COALESCE(st.matched_at, '-infinity') - INTERVAL '1 day'
      AND s.finished_at > COALESCE(st.matched_at, '-infinity')
      AND s.error LIKE @mark::text || '%'
      AND s.started_at >= COALESCE((
          SELECT g.started_at FROM vuln_scans g
          WHERE g.host_id = h.id
            AND g.started_at > COALESCE(st.matched_at, '-infinity') - INTERVAL '1 day'
            AND g.status IN ('completed', 'partial')
          ORDER BY g.started_at DESC LIMIT 1), '-infinity')
    ORDER BY s.started_at DESC, s.id DESC
    LIMIT 1
) l
WHERE sqlc.narg('host_ids')::text[] IS NULL OR h.id = ANY(sqlc.narg('host_ids')::text[]);

-- name: ListHostIDsInReach :many
-- The hosts that the connection shows, kept to host groups and to some hosts.
SELECT h.id FROM hosts h
WHERE (sqlc.narg('groups')::text[] IS NULL OR h.id IN (SELECT m.host_id FROM host_group_memberships m WHERE m.host_group_id = ANY(sqlc.narg('groups')::text[])))
  AND (sqlc.narg('host_ids')::text[] IS NULL OR h.id = ANY(sqlc.narg('host_ids')::text[]));

-- name: ListVulnHostScanFlags :many
-- How the last scan of a host ended, and what its stored results are: unanswered when no scan of its system brought good ones, earlier
-- when the last scan left them as they were, and stale when that goes on for 7 days. checked_at is when a scan last brought good results.
SELECT x.host_id, x.status, x.error, x.items_total, x.items_unanswered, x.unanswered, x.matched_at, x.checked_at, x.result_status, x.result_error,
       x.left_over AS earlier, (x.left_over AND NOT starts_with(COALESCE(x.error, ''), @limit_mark::text) AND x.matched_at < NOW() - INTERVAL '7 days')::bool AS stale
FROM (
    SELECT h.id AS host_id, l.status, l.error, l.items_total, l.items_unanswered, st.matched_at, good.finished_at AS checked_at,
           COALESCE(src.bad, FALSE)::bool AS unanswered, COALESCE(src.status, '')::text AS result_status, src.error AS result_error,
           (st.matched_at IS NOT NULL AND NOT COALESCE(src.bad, FALSE) AND (l.status = 'failed' OR strpos(COALESCE(l.error, ''), @kept::text) > 0))::bool AS left_over
    FROM hosts h
    CROSS JOIN LATERAL (
        SELECT s.status, s.error, s.items_total, s.items_unanswered FROM vuln_scans s
        WHERE s.host_id = h.id AND s.status IN ('completed', 'partial', 'failed')
        ORDER BY s.started_at DESC, s.id DESC
        LIMIT 1
    ) l
    LEFT JOIN vuln_host_state st ON st.host_id = h.id
    LEFT JOIN LATERAL (
        SELECT (strpos(COALESCE(s.error, ''), @dropped::text) > 0 OR s.status = 'partial' AND (s.items_unanswered * 2 > s.items_total OR strpos(COALESCE(s.error, ''), @no_data::text) > 0)) AS bad, s.status, s.error FROM vuln_scans s
        WHERE s.host_id = h.id AND (s.status IN ('completed', 'partial') AND strpos(COALESCE(s.error, ''), @kept::text) = 0 OR strpos(COALESCE(s.error, ''), @dropped::text) > 0)
        ORDER BY s.started_at DESC, s.id DESC
        LIMIT 1
    ) src ON TRUE
    LEFT JOIN LATERAL (
        SELECT s.finished_at FROM vuln_scans s
        WHERE s.host_id = h.id AND s.status IN ('completed', 'partial') AND strpos(COALESCE(s.error, ''), @kept::text) = 0
          AND NOT (s.status = 'partial' AND (s.items_unanswered * 2 > s.items_total OR strpos(COALESCE(s.error, ''), @no_data::text) > 0))
        ORDER BY s.started_at DESC, s.id DESC
        LIMIT 1
    ) good ON TRUE
    WHERE sqlc.narg('host_ids')::text[] IS NULL OR h.id = ANY(sqlc.narg('host_ids')::text[])
) x;

-- name: GetVulnResult :one
-- Whether the CVE service answered the scan that the stored results of a host are from, the system and release of that scan, and its notes.
SELECT s.id, s.status, s.error, (NOT (strpos(COALESCE(s.error, ''), @dropped::text) > 0 OR s.status = 'partial' AND (s.items_unanswered * 2 > s.items_total OR strpos(COALESCE(s.error, ''), @no_data::text) > 0)))::bool AS good,
       COALESCE(substring(s.error from 'cve_system ([^; ]*)'), '')::text AS system
FROM vuln_scans s JOIN vuln_host_state st ON st.host_id = s.host_id AND st.matched_at IS NOT NULL
WHERE s.host_id = @host_id AND (s.status IN ('completed', 'partial') AND strpos(COALESCE(s.error, ''), @kept::text) = 0 OR strpos(COALESCE(s.error, ''), @dropped::text) > 0)
ORDER BY s.started_at DESC, s.id DESC
LIMIT 1;

-- name: VulnResultLacksSystem :one
-- Whether the last scan with results is from a version that did not note the system.
SELECT COALESCE((SELECT strpos(COALESCE(s.error, ''), 'cve_system ') = 0 FROM vuln_scans s
    WHERE s.host_id = @host_id AND s.status IN ('completed', 'partial') ORDER BY s.started_at DESC, s.id DESC LIMIT 1), FALSE)::bool;

-- name: NameVulnResultSystem :exec
UPDATE vuln_scans SET error = concat_ws('; ', NULLIF(error, ''), 'cve_system ' || @system::text)
WHERE id = (SELECT s.id FROM vuln_scans s WHERE s.host_id = @host_id AND s.status IN ('completed', 'partial') ORDER BY s.started_at DESC, s.id DESC LIMIT 1);

-- name: GetLeftoverVulnSystem :one
-- The system and release of results that only stayed because later scans brought none.
SELECT COALESCE(src.system, '')::text AS system FROM vuln_host_state st
CROSS JOIN LATERAL (
    SELECT s.status, s.error FROM vuln_scans s
    WHERE s.host_id = st.host_id AND s.status IN ('completed', 'partial', 'failed')
    ORDER BY s.started_at DESC, s.id DESC
    LIMIT 1
) l
CROSS JOIN LATERAL (
    SELECT (strpos(COALESCE(s.error, ''), @dropped::text) > 0 OR s.status = 'partial' AND (s.items_unanswered * 2 > s.items_total OR strpos(COALESCE(s.error, ''), @no_data::text) > 0)) AS bad, substring(s.error from 'cve_system ([^; ]*)') AS system FROM vuln_scans s
    WHERE s.host_id = st.host_id AND (s.status IN ('completed', 'partial') AND strpos(COALESCE(s.error, ''), @kept::text) = 0 OR strpos(COALESCE(s.error, ''), @dropped::text) > 0)
    ORDER BY s.started_at DESC, s.id DESC
    LIMIT 1
) src
WHERE st.matched_at IS NOT NULL
  AND st.host_id = @host_id
  AND (l.status = 'failed' OR strpos(COALESCE(l.error, ''), @kept::text) > 0)
  AND NOT src.bad
  AND NOT EXISTS (SELECT 1 FROM vuln_scans s WHERE s.host_id = st.host_id AND s.status = 'matching');

-- name: DropHostVulnerabilities :exec
-- All CVEs of a host but those of the kernel that runs.
DELETE FROM host_vulnerabilities WHERE host_id = @host_id
  AND NOT (source = 'kernel' AND @running::text <> '' AND (package_name = ANY(@images::text[]) OR installed_version <> '' AND starts_with(@running::text, installed_version)));

-- name: DropCveFindings :exec
DELETE FROM host_security_findings WHERE host_id = @host_id AND kind = 'unmanaged' AND jsonb_path_exists(data, '$.cves ? (@ > 0)');

-- name: ClearVulnHostState :exec
UPDATE vuln_host_state st SET risk = 0, cves = 0, critical = 0, high = 0, medium = 0, low = 0, kev = 0, fixable = 0, no_fix = 0, reboot = 0, exposed = FALSE,
    unconfirmed = 0, kernel_cves_running = 0, kernel_cves_candidate = 0,
    findings = (SELECT COUNT(*) FROM host_security_findings f WHERE f.host_id = st.host_id)
WHERE st.host_id = @host_id;

-- name: MarkVulnResultsDropped :exec
UPDATE vuln_scans SET error = concat_ws('; ', NULLIF(error, ''), @dropped::text)
WHERE id = (SELECT s.id FROM vuln_scans s WHERE s.host_id = @host_id AND s.status IN ('completed', 'partial', 'failed') ORDER BY s.started_at DESC, s.id DESC LIMIT 1);

-- name: ListVulnScans :many
SELECT s.id, s.host_id, h.friendly_name AS hostname, h.os_type, h.os_version, s.trigger, s.status, s.started_at, s.finished_at,
       s.items_total, s.items_sent, s.cache_hits, s.cves_found, s.items_unanswered, s.error
FROM vuln_scans s
JOIN hosts h ON h.id = s.host_id
WHERE (sqlc.narg(host_id)::text IS NULL OR s.host_id = sqlc.narg(host_id)::text)
ORDER BY s.started_at DESC, s.id
LIMIT @lim OFFSET @off;

-- name: LockVulnScanDay :exec
INSERT INTO vuln_scan_requests (host_id, day, count)
VALUES (@host_id, CURRENT_DATE, 0)
ON CONFLICT (host_id, day) DO UPDATE SET count = vuln_scan_requests.count;

-- name: IncrementVulnScanRequest :one
INSERT INTO vuln_scan_requests (host_id, day, count)
VALUES (@host_id, CURRENT_DATE, 1)
ON CONFLICT (host_id, day) DO UPDATE SET count = vuln_scan_requests.count + 1
RETURNING count;

-- name: PruneVulnScanRequests :exec
DELETE FROM vuln_scan_requests WHERE day < CURRENT_DATE - 7;

-- name: GetVulnMatchCache :many
SELECT item_key, status, hits, total, truncated FROM vuln_match_cache
WHERE item_key = ANY(@keys::text[]) AND fetched_at > @fresh_after;

-- name: UpsertVulnMatchCache :exec
INSERT INTO vuln_match_cache (item_key, kind, status, hits, total, truncated, fetched_at)
SELECT unnest(@keys::text[]), unnest(@kinds::text[]), unnest(@statuses::text[]), unnest(@hits::jsonb[]), unnest(@totals::int[]), unnest(@truncated::bool[]), NOW()
ON CONFLICT (item_key) DO UPDATE SET
    kind = EXCLUDED.kind,
    status = EXCLUDED.status,
    hits = EXCLUDED.hits,
    total = EXCLUDED.total,
    truncated = EXCLUDED.truncated,
    fetched_at = NOW();

-- name: PruneVulnMatchCache :exec
DELETE FROM vuln_match_cache WHERE fetched_at < @before;

-- name: ListFreshVulnCveIDs :many
SELECT id FROM vuln_cves WHERE id = ANY(@ids::text[]) AND fetched_at > @fresh_after;

-- name: ListUnscoredVulnCveIDs :many
SELECT id FROM vuln_cves WHERE id = ANY(@ids::text[]) AND severity = 'unknown' AND doc <> '{}'::jsonb AND fetched_at <= @before;

-- name: UpsertVulnCve :one
WITH prev AS (SELECT rejected FROM vuln_cves WHERE id = @id)
INSERT INTO vuln_cves (id, severity, cvss, cvss_vector, epss, epss_percentile, kev, kev_ransomware,
                       has_exploit, remote, published, summary, doc, fetched_at, rejected)
VALUES (@id, @severity, sqlc.narg(cvss), sqlc.narg(cvss_vector), sqlc.narg(epss), sqlc.narg(epss_percentile),
        @kev, @kev_ransomware, @has_exploit, @remote, sqlc.narg(published), sqlc.narg(summary), @doc, NOW(),
        COALESCE(sqlc.narg(rejected)::bool, FALSE))
ON CONFLICT (id) DO UPDATE SET
    severity = EXCLUDED.severity,
    cvss = EXCLUDED.cvss,
    cvss_vector = EXCLUDED.cvss_vector,
    epss = EXCLUDED.epss,
    epss_percentile = EXCLUDED.epss_percentile,
    kev = EXCLUDED.kev,
    kev_ransomware = EXCLUDED.kev_ransomware,
    has_exploit = EXCLUDED.has_exploit,
    remote = EXCLUDED.remote,
    published = EXCLUDED.published,
    summary = COALESCE(EXCLUDED.summary, vuln_cves.summary),
    doc = EXCLUDED.doc,
    fetched_at = NOW(),
    rejected = COALESCE(sqlc.narg(rejected)::bool, vuln_cves.rejected)
RETURNING (vuln_cves.rejected AND NOT COALESCE((SELECT rejected FROM prev), FALSE))::bool AS newly_rejected;

-- name: GetVulnCveSize :one
SELECT (full_doc IS NOT NULL)::bool AS has_full, (COALESCE(octet_length(summary), 0) + COALESCE(octet_length(full_doc::text), 0))::bigint AS text_bytes
FROM vuln_cves WHERE id = @id;

-- name: GetVulnCve :one
SELECT id, severity, cvss, cvss_vector, epss, epss_percentile, kev, kev_ransomware, has_exploit, remote,
       published, summary, full_doc, full_fetched_at, fetched_at
FROM vuln_cves WHERE id = @id;

-- name: SetVulnCveFullDoc :exec
UPDATE vuln_cves SET full_doc = @full_doc, full_fetched_at = NOW() WHERE id = @id;

-- name: PruneOrphanVulnCves :exec
DELETE FROM vuln_cves c
WHERE c.fetched_at < @before
  AND NOT EXISTS (SELECT 1 FROM host_vulnerabilities hv WHERE hv.cve_id = c.id);

-- name: UpsertHostVulnerabilities :exec
INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source_package, installed_version,
                                  fixed_version, candidate_version, source, status, exposed, first_seen, last_seen)
SELECT @host_id::text, v.cve_id, v.package_name, v.source_package, v.installed_version,
       NULLIF(v.fixed_version, ''), NULLIF(v.candidate_version, ''), v.source, v.status, v.exposed, @seen_at, @seen_at
FROM (SELECT unnest(@cve_ids::text[]) AS cve_id, unnest(@package_names::text[]) AS package_name,
             unnest(@source_packages::text[]) AS source_package, unnest(@installed_versions::text[]) AS installed_version,
             unnest(@fixed_versions::text[]) AS fixed_version, unnest(@candidate_versions::text[]) AS candidate_version,
             unnest(@sources::text[]) AS source, unnest(@statuses::text[]) AS status, unnest(@exposed::bool[]) AS exposed) v
ON CONFLICT (host_id, cve_id, package_name, source_package) DO UPDATE SET
    source_package = EXCLUDED.source_package,
    installed_version = EXCLUDED.installed_version,
    fixed_version = EXCLUDED.fixed_version,
    candidate_version = EXCLUDED.candidate_version,
    source = EXCLUDED.source,
    status = EXCLUDED.status,
    exposed = EXCLUDED.exposed,
    last_seen = EXCLUDED.last_seen;

-- name: DeleteStaleHostVulnerabilities :exec
DELETE FROM host_vulnerabilities WHERE host_id = @host_id AND last_seen < @seen_at;

-- name: ListHostVulnerabilities :many
-- Without the summary of the CVE: a host has the same CVE in many packages.
SELECT hv.cve_id, hv.package_name, hv.source_package, hv.installed_version, hv.fixed_version, hv.candidate_version,
       hv.source, hv.status, hv.exposed,
       COALESCE(c.severity, 'unknown')::text AS severity, c.cvss, c.epss, COALESCE(c.kev, FALSE)::bool AS kev
FROM host_vulnerabilities hv
LEFT JOIN vuln_cves c ON c.id = hv.cve_id
WHERE hv.host_id = @host_id
ORDER BY COALESCE(c.cvss, 0) DESC, hv.cve_id, hv.package_name;

-- name: ListHostCveSummaries :many
SELECT id, summary FROM vuln_cves WHERE summary IS NOT NULL AND id IN (SELECT cve_id FROM host_vulnerabilities WHERE host_id = @host_id);

-- name: GetVulnHostPageSize :one
-- The rows of a host's page, the bytes of its texts, and the bytes of its inventory.
SELECT (v.n + f.n)::bigint AS row_count, (v.bytes + f.bytes)::bigint AS text_bytes,
       COALESCE((SELECT octet_length(inventory::text) FROM vuln_inventories i WHERE i.host_id = @host_id), 0)::bigint AS inventory_bytes
FROM (SELECT COUNT(*) AS n, COALESCE(SUM(COALESCE(octet_length(c.summary), 0) + octet_length(hv.package_name) + octet_length(hv.source_package) + octet_length(hv.installed_version)
             + COALESCE(octet_length(hv.fixed_version), 0) + COALESCE(octet_length(hv.candidate_version), 0)), 0) AS bytes FROM host_vulnerabilities hv LEFT JOIN vuln_cves c ON c.id = hv.cve_id WHERE hv.host_id = @host_id) v,
     (SELECT COUNT(*) AS n, COALESCE(SUM(octet_length(title) + octet_length(detail) + COALESCE(octet_length(data::text), 0)), 0) AS bytes FROM host_security_findings WHERE host_id = @host_id) f;

-- name: ListCveAffected :many
SELECT hv.host_id, h.friendly_name AS hostname, hv.package_name, hv.source_package, hv.installed_version,
       hv.fixed_version, hv.candidate_version, hv.status, hv.exposed, hv.source
FROM host_vulnerabilities hv
JOIN hosts h ON h.id = hv.host_id
WHERE hv.cve_id = @cve_id
  AND (sqlc.narg(host_ids)::text[] IS NULL OR hv.host_id = ANY(sqlc.narg(host_ids)::text[]))
ORDER BY h.friendly_name, hv.package_name, hv.host_id, hv.source_package
LIMIT @lim OFFSET @off;

-- name: CountCveAffected :one
-- All rows of a CVE, its hosts, and how large the texts of one row get.
SELECT COUNT(*) AS total, COUNT(DISTINCT hv.host_id) AS hosts, COUNT(DISTINCT hv.host_id) FILTER (WHERE hv.status = 'fixable' AND hv.source IN ('package', 'kernel')) AS fixable_hosts,
       COALESCE(MAX(octet_length(h.friendly_name) + octet_length(hv.package_name) + octet_length(hv.source_package) + octet_length(hv.installed_version)
           + COALESCE(octet_length(hv.fixed_version), 0) + COALESCE(octet_length(hv.candidate_version), 0)), 0)::bigint AS row_bytes
FROM host_vulnerabilities hv
JOIN hosts h ON h.id = hv.host_id
WHERE hv.cve_id = @cve_id
  AND (sqlc.narg(host_ids)::text[] IS NULL OR hv.host_id = ANY(sqlc.narg(host_ids)::text[]));

-- name: ListCveFixedVersions :many
SELECT DISTINCT fixed_version::text AS fixed_version FROM host_vulnerabilities hv WHERE cve_id = @cve_id AND fixed_version <> ''
  AND (sqlc.narg(host_ids)::text[] IS NULL OR hv.host_id = ANY(sqlc.narg(host_ids)::text[]))
ORDER BY 1 LIMIT @lim;

-- name: UpsertHostFinding :exec
INSERT INTO host_security_findings (host_id, kind, ref, severity, title, detail, data, first_seen, last_seen)
VALUES (@host_id, @kind, @ref, @severity, @title, @detail, @data, @seen_at, @seen_at)
ON CONFLICT (host_id, kind, ref) DO UPDATE SET
    severity = EXCLUDED.severity,
    title = EXCLUDED.title,
    detail = EXCLUDED.detail,
    data = EXCLUDED.data,
    last_seen = EXCLUDED.last_seen;

-- name: DeleteStaleHostFindings :exec
DELETE FROM host_security_findings WHERE host_id = @host_id AND last_seen < @seen_at;

-- name: ListFindings :many
-- A website shows its first 50 names, and how many it has.
SELECT f.host_id, h.friendly_name AS hostname, f.kind, f.ref, f.severity, f.title, f.detail,
       (CASE WHEN jsonb_path_exists(f.data, '$.server_names[50]')
           THEN f.data || jsonb_build_object('server_names', jsonb_path_query_array(f.data, '$.server_names[0 to 49]'),
               'server_names_total', COALESCE(f.data->'server_names_total', jsonb_path_query_first(f.data, '$.server_names.size()')))
           ELSE f.data END)::jsonb AS data,
       f.first_seen, f.last_seen
FROM host_security_findings f
JOIN hosts h ON h.id = f.host_id
WHERE (sqlc.narg(kind)::text IS NULL OR f.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(host_id)::text IS NULL OR f.host_id = sqlc.narg(host_id)::text)
  AND (sqlc.narg(after_rank)::int IS NULL OR ((CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END), h.friendly_name, f.kind, f.ref, f.host_id)
      > (sqlc.narg(after_rank)::int, sqlc.arg(after_name)::text, sqlc.arg(after_kind)::text, sqlc.arg(after_ref)::text, sqlc.arg(after_host)::text))
ORDER BY CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END,
         h.friendly_name, f.kind, f.ref, f.host_id
LIMIT sqlc.narg('row_limit')::int;

-- name: GetFindingsPageSize :one
-- The rows of the page that ListFindings returns, and the bytes of their texts.
SELECT COUNT(*) AS row_count, COALESCE(SUM(p.bytes), 0)::bigint AS text_bytes FROM (
SELECT octet_length(h.friendly_name) + octet_length(f.ref) + octet_length(f.title) + octet_length(f.detail)
       + COALESCE(octet_length((CASE WHEN jsonb_path_exists(f.data, '$.server_names[50]')
           THEN f.data || jsonb_build_object('server_names', jsonb_path_query_array(f.data, '$.server_names[0 to 49]'),
               'server_names_total', COALESCE(f.data->'server_names_total', jsonb_path_query_first(f.data, '$.server_names.size()')))
           ELSE f.data END)::text), 0) AS bytes
FROM host_security_findings f
JOIN hosts h ON h.id = f.host_id
WHERE (sqlc.narg(kind)::text IS NULL OR f.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(host_id)::text IS NULL OR f.host_id = sqlc.narg(host_id)::text)
  AND (sqlc.narg(after_rank)::int IS NULL OR ((CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END), h.friendly_name, f.kind, f.ref, f.host_id)
      > (sqlc.narg(after_rank)::int, sqlc.arg(after_name)::text, sqlc.arg(after_kind)::text, sqlc.arg(after_ref)::text, sqlc.arg(after_host)::text))
ORDER BY CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END,
         h.friendly_name, f.kind, f.ref, f.host_id
LIMIT sqlc.narg('row_limit')::int
) p;

-- name: ListFindingServerNames :many
SELECT n.name::text AS name FROM host_security_findings f, jsonb_path_query_array(f.data, '$.server_names[*]') a(names),
     jsonb_array_elements_text(a.names) WITH ORDINALITY AS n(name, place)
WHERE f.host_id = @host_id AND f.kind = 'website' AND f.ref = @ref
ORDER BY n.place LIMIT @lim OFFSET @off;

-- name: CountFindingServerNames :one
SELECT COALESCE(jsonb_path_query_first(f.data, '$.server_names.size()'), '0')::int AS stored
FROM host_security_findings f WHERE f.host_id = @host_id AND f.kind = 'website' AND f.ref = @ref;

-- name: CountFindings :one
SELECT COUNT(*)::int FROM host_security_findings f
WHERE (sqlc.narg(kind)::text IS NULL OR f.kind = sqlc.narg(kind)::text)
  AND (sqlc.narg(host_id)::text IS NULL OR f.host_id = sqlc.narg(host_id)::text);

-- name: UpsertVulnHostState :exec
INSERT INTO vuln_host_state (host_id, risk, cves, critical, high, medium, low, kev, fixable, no_fix, reboot,
                             exposed, firewall_backend, firewall_active, reboot_required, findings, unconfirmed,
                             kernel_running, kernel_candidate, kernel_cves_running, kernel_cves_candidate, last_scan_at, matched_at)
VALUES (@host_id, @risk, @cves, @critical, @high, @medium, @low, @kev, @fixable, @no_fix, @reboot,
        @exposed, @firewall_backend, @firewall_active, @reboot_required, @findings, @unconfirmed,
        @kernel_running, @kernel_candidate, @kernel_cves_running, @kernel_cves_candidate, NOW(), NOW())
ON CONFLICT (host_id) DO UPDATE SET
    risk = EXCLUDED.risk,
    cves = EXCLUDED.cves,
    critical = EXCLUDED.critical,
    high = EXCLUDED.high,
    medium = EXCLUDED.medium,
    low = EXCLUDED.low,
    kev = EXCLUDED.kev,
    fixable = EXCLUDED.fixable,
    no_fix = EXCLUDED.no_fix,
    reboot = EXCLUDED.reboot,
    exposed = EXCLUDED.exposed,
    firewall_backend = EXCLUDED.firewall_backend,
    firewall_active = EXCLUDED.firewall_active,
    reboot_required = EXCLUDED.reboot_required,
    findings = EXCLUDED.findings,
    unconfirmed = EXCLUDED.unconfirmed,
    kernel_running = EXCLUDED.kernel_running,
    kernel_candidate = EXCLUDED.kernel_candidate,
    kernel_cves_running = EXCLUDED.kernel_cves_running,
    kernel_cves_candidate = EXCLUDED.kernel_cves_candidate,
    last_scan_at = NOW(),
    matched_at = NOW();

-- name: ListVulnHostStates :many
SELECT h.id AS host_id, h.friendly_name AS hostname, h.os_type, h.os_version, h.api_id, h.status AS host_status,
       (s.matched_at IS NOT NULL)::bool AS scanned, (s.host_id IS NOT NULL)::bool AS has_slot,
       COALESCE(s.risk, 0)::real AS risk, COALESCE(s.cves, 0)::int AS cves, COALESCE(s.critical, 0)::int AS critical,
       COALESCE(s.high, 0)::int AS high, COALESCE(s.medium, 0)::int AS medium, COALESCE(s.low, 0)::int AS low,
       COALESCE(s.kev, 0)::int AS kev, COALESCE(s.fixable, 0)::int AS fixable, COALESCE(s.no_fix, 0)::int AS no_fix,
       COALESCE(s.reboot, 0)::int AS reboot, COALESCE(s.exposed, FALSE)::bool AS exposed,
       COALESCE(s.firewall_backend, '')::text AS firewall_backend, COALESCE(s.firewall_active, FALSE)::bool AS firewall_active,
       COALESCE(s.reboot_required, FALSE)::bool AS reboot_required, COALESCE(s.findings, 0)::int AS findings,
       COALESCE(s.unconfirmed, 0)::int AS unconfirmed,
       COALESCE(s.kernel_running, '')::text AS kernel_running, COALESCE(s.kernel_candidate, '')::text AS kernel_candidate,
       COALESCE(s.kernel_cves_running, 0)::int AS kernel_cves_running, COALESCE(s.kernel_cves_candidate, 0)::int AS kernel_cves_candidate,
       s.matched_at AS last_scan_at,
       COALESCE(((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
          OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
          OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
        AND (h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos')), FALSE)::bool AS counted_mac
FROM hosts h
LEFT JOIN vuln_host_state s ON s.host_id = h.id
WHERE sqlc.narg('host_id')::text IS NULL OR h.id = sqlc.narg('host_id')::text
ORDER BY CASE WHEN s.matched_at IS NULL THEN -1 ELSE s.risk END DESC, h.friendly_name;

-- name: CountVulnScannedHosts :one
SELECT COUNT(*) FROM vuln_host_state;

-- name: IsVulnHostScanned :one
SELECT EXISTS (SELECT 1 FROM vuln_host_state WHERE host_id = @host_id)::bool;

-- name: UpsertVulnRiskHistory :exec
INSERT INTO vuln_risk_history (day, host_id, risk, critical, high)
VALUES (CURRENT_DATE, @host_id, @risk, @critical, @high)
ON CONFLICT (day, host_id) DO UPDATE SET risk = EXCLUDED.risk, critical = EXCLUDED.critical, high = EXCLUDED.high;

-- name: CarryVulnRisk :exec
-- Keeps a host in today's trend with its last known risk.
INSERT INTO vuln_risk_history (day, host_id, risk, critical, high)
SELECT CURRENT_DATE, st.host_id, st.risk, st.critical, st.high FROM vuln_host_state st WHERE st.host_id = @host_id AND st.matched_at IS NOT NULL
ON CONFLICT (day, host_id) DO NOTHING;

-- name: ListVulnRiskTrend :many
SELECT day, AVG(risk)::real AS avg_risk, MAX(risk)::real AS max_risk,
       SUM(critical)::int AS critical, SUM(high)::int AS high
FROM vuln_risk_history
WHERE day >= @since
GROUP BY day
ORDER BY day;

-- name: PruneVulnRiskHistory :exec
DELETE FROM vuln_risk_history WHERE day < CURRENT_DATE - 365;

-- name: ListVulnCveInfo :many
SELECT id, severity, epss, kev FROM vuln_cves WHERE id = ANY(@ids::text[]);

-- name: GetVulnScanDay :one
-- The scans of a host today, and how many of them brought no result through no fault of the user. A scan of the change feed uses no
-- allowance; one that replaces a scan of the day and brings no result either gives that scan back. turn is a scan of the day with the
-- scans of the feed up to the next one.
WITH today AS (
    SELECT s.id, s.status, s.trigger, s.started_at, COALESCE(s.finished_at, s.touched_at, s.started_at) AS ended,
           COUNT(*) FILTER (WHERE s.trigger <> 'feed') OVER (ORDER BY s.started_at, s.id) AS turn,
           (CASE s.status
               WHEN 'failed' THEN NOT starts_with(COALESCE(s.error, ''), @limit_mark::text)
               WHEN 'partial' THEN NOT starts_with(COALESCE(s.error, ''), @limit_mark::text)
                   AND (s.items_unanswered * 2 > s.items_total OR strpos(COALESCE(s.error, ''), @no_data::text) > 0)
               WHEN 'matching' THEN COALESCE(s.touched_at, s.started_at) < @stale_before::timestamptz
               ELSE FALSE
           END) AS empty
    FROM vuln_scans s
    WHERE s.host_id = @host_id AND s.started_at >= CURRENT_DATE
), judged AS (
    SELECT t.status, t.empty, t.trigger <> 'feed' AND (t.empty OR t.status = 'superseded' AND f.scans > 0 AND f.useful = 0) AS lost, GREATEST(t.ended, f.ended) AS ended
    FROM today t
    CROSS JOIN LATERAL (
        SELECT COUNT(*) AS scans, COUNT(*) FILTER (WHERE n.status <> 'superseded' AND NOT n.empty) AS useful, MAX(n.ended) AS ended
        FROM today n WHERE n.turn = t.turn AND n.trigger = 'feed'
    ) f
)
SELECT COALESCE((SELECT r.count FROM vuln_scan_requests r WHERE r.host_id = @host_id AND r.day = CURRENT_DATE), 0)::int AS used,
       COUNT(*) FILTER (WHERE j.lost)::int AS returned,
       COALESCE(MAX(j.ended) FILTER (WHERE j.lost), '-infinity')::timestamptz AS returned_at,
       COALESCE(BOOL_OR(j.status = 'matching' AND NOT j.empty), FALSE)::bool AS running,
       NOW()::timestamptz AS checked_at,
       (CURRENT_DATE + 1)::timestamptz AS next_day
FROM judged j;

-- name: GetVulnScanProgress :one
-- Whether a scan of the host runs, and whether its agent was asked for one in the last 5 minutes and has not sent it yet.
SELECT EXISTS (SELECT 1 FROM vuln_scans s WHERE s.host_id = h.id AND s.status = 'matching' AND COALESCE(s.touched_at, s.started_at) >= @stale_before)::bool AS running,
       COALESCE(a.at > NOW() - INTERVAL '5 minutes' AND NOT EXISTS (SELECT 1 FROM vuln_scans s WHERE s.host_id = h.id AND s.trigger <> 'feed' AND s.started_at >= a.at), FALSE)::bool AS requested
FROM hosts h
LEFT JOIN vuln_manual_requests m ON m.host_id = h.id
CROSS JOIN LATERAL (SELECT GREATEST(h.vuln_scan_enabled_at, m.requested_at) AS at) a
WHERE h.id = @host_id;

-- name: TouchVulnCveStubs :exec
INSERT INTO vuln_cves (id, doc, fetched_at)
SELECT unnest(@ids::text[]), '{}'::jsonb, NOW()
ON CONFLICT (id) DO UPDATE SET fetched_at = NOW() WHERE vuln_cves.doc = '{}'::jsonb OR vuln_cves.severity = 'unknown';

-- name: LockVulnHostSlots :exec
SELECT pg_advisory_xact_lock(7243150917204552);

-- name: ClaimVulnHostSlot :one
WITH ins AS (
    INSERT INTO vuln_host_state (host_id, last_scan_at)
    SELECT @host_id::text, NOW()
    WHERE EXISTS (
        SELECT 1 FROM hosts h
        WHERE h.id = @host_id::text
          AND ((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
          OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
          OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
          AND (h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos')))
       OR (SELECT count(*) FROM hosts h
           WHERE (((h.status = 'pending' AND h.created_at >= CURRENT_TIMESTAMP - interval '30 days')
          OR (h.status <> 'pending' AND h.last_update >= CURRENT_TIMESTAMP - interval '30 days')
          OR h.read_only_released_at >= CURRENT_TIMESTAMP - interval '30 days')
                  AND (h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos')))
              OR (NOT COALESCE(h.package_manager = 'macos'
          OR lower(h.os_type) LIKE '%darwin%' OR lower(h.os_type) LIKE '%macos%' OR lower(h.os_type) LIKE '%mac os%'
          OR lower(COALESCE(h.expected_platform, '')) IN ('darwin', 'macos'), FALSE)
                  AND EXISTS (SELECT 1 FROM vuln_host_state v WHERE v.host_id = h.id))) < @lim::bigint
    ON CONFLICT (host_id) DO NOTHING
    RETURNING host_id
)
SELECT COUNT(*) FROM ins;

-- name: PruneVulnScans :exec
-- The scan that the stored results of a host come from stays, because it says when and for which system.
DELETE FROM vuln_scans o WHERE o.started_at < NOW() - INTERVAL '90 days'
  AND (NOT (o.status IN ('completed', 'partial') AND strpos(COALESCE(o.error, ''), @kept::text) = 0 OR strpos(COALESCE(o.error, ''), @dropped::text) > 0)
      OR EXISTS (SELECT 1 FROM vuln_scans s WHERE s.host_id = o.host_id AND (s.started_at, s.id) > (o.started_at, o.id) AND (s.status IN ('completed', 'partial') AND strpos(COALESCE(s.error, ''), @kept::text) = 0 OR strpos(COALESCE(s.error, ''), @dropped::text) > 0)));

-- name: GetLatestVulnScanID :one
SELECT id FROM vuln_scans WHERE host_id = @host_id ORDER BY started_at DESC, id DESC LIMIT 1;

-- name: LockVulnHost :exec
SELECT pg_advisory_xact_lock(hashtext('vuln-host:' || @host_id::text));

-- name: TryLockVulnFetch :one
SELECT pg_try_advisory_xact_lock(7243150917204553)::bool;

-- name: TryLockVulnEnrich :one
SELECT pg_try_advisory_xact_lock(7243150917204555)::bool;

-- name: SetVulnManualRequest :exec
INSERT INTO vuln_manual_requests (host_id, requested_at) VALUES (@host_id, NOW())
ON CONFLICT (host_id) DO UPDATE SET requested_at = NOW();

-- name: TakeVulnManualRequest :one
WITH d AS (DELETE FROM vuln_manual_requests WHERE host_id = @host_id RETURNING requested_at)
SELECT EXISTS (SELECT 1 FROM d WHERE requested_at > NOW() - INTERVAL '2 hours')::bool;

-- name: LockVulnLookups :exec
SELECT pg_advisory_xact_lock(7243150917204554);

-- name: CountVulnLookupsThisMonth :one
SELECT COUNT(*) FROM vuln_lookup_log WHERE fetched_at >= date_trunc('month', NOW());

-- name: InsertVulnLookup :one
INSERT INTO vuln_lookup_log (cve_id) VALUES (@cve_id) RETURNING id;

-- name: DeleteVulnLookup :exec
DELETE FROM vuln_lookup_log WHERE id = @id;

-- name: PruneVulnLookupLog :exec
DELETE FROM vuln_lookup_log WHERE fetched_at < date_trunc('month', NOW()) - INTERVAL '1 month';


-- name: ListKnownVulnCveIDs :many
SELECT id FROM vuln_cves WHERE id = ANY(@ids::text[]) AND doc <> '{}'::jsonb;

-- name: ListRecentVulnManualRequests :many
SELECT host_id FROM vuln_manual_requests
WHERE host_id = ANY(@host_ids::text[]) AND requested_at > NOW() - INTERVAL '60 minutes';

-- name: GetVulnFeedState :one
SELECT cursor, next_poll_at, status, stopped_licence, failures, last_error, last_polled_at, last_success_at,
       resync_active, resync_after, resync_cursor
FROM vuln_feed_state WHERE id = 1;

-- name: SetVulnFeedResync :exec
INSERT INTO vuln_feed_state (id, resync_active, resync_after, resync_cursor, updated_at)
VALUES (1, @resync_active, @resync_after, sqlc.narg(resync_cursor), NOW())
ON CONFLICT (id) DO UPDATE SET
    resync_active = EXCLUDED.resync_active,
    resync_after = EXCLUDED.resync_after,
    resync_cursor = EXCLUDED.resync_cursor,
    updated_at = NOW();

-- name: SaveVulnFeedState :exec
INSERT INTO vuln_feed_state (id, next_poll_at, status, stopped_licence, failures, last_error, last_polled_at, last_success_at, updated_at)
VALUES (1, @next_poll_at, @status, sqlc.narg(stopped_licence), @failures, sqlc.narg(last_error), sqlc.narg(last_polled_at), sqlc.narg(last_success_at), NOW())
ON CONFLICT (id) DO UPDATE SET
    next_poll_at = EXCLUDED.next_poll_at,
    status = EXCLUDED.status,
    stopped_licence = EXCLUDED.stopped_licence,
    failures = EXCLUDED.failures,
    last_error = EXCLUDED.last_error,
    last_polled_at = EXCLUDED.last_polled_at,
    last_success_at = EXCLUDED.last_success_at,
    updated_at = NOW();

-- name: SetVulnFeedCursor :exec
INSERT INTO vuln_feed_state (id, cursor, updated_at) VALUES (1, sqlc.narg(cursor), NOW())
ON CONFLICT (id) DO UPDATE SET cursor = EXCLUDED.cursor, updated_at = NOW();

-- name: ListHeldVulnCves :many
SELECT id, severity, cvss, kev, kev_ransomware, has_exploit, rejected, exploit_sources,
       fixed_in_count, windows_fixes_count, doc
FROM vuln_cves WHERE id = ANY(@ids::text[]);

-- name: ApplyVulnCveChange :exec
UPDATE vuln_cves SET
    severity = @severity,
    cvss = sqlc.narg(cvss),
    kev = @kev,
    kev_ransomware = @kev_ransomware,
    has_exploit = @has_exploit,
    rejected = @rejected,
    exploit_sources = sqlc.narg(exploit_sources)::text[],
    fixed_in_count = sqlc.narg(fixed_in_count)::int,
    windows_fixes_count = sqlc.narg(windows_fixes_count)::int
WHERE id = @id;

-- name: ListVulnCveHostSample :many
SELECT s.cve_id, s.host_id, s.hostname, s.total::int AS total
FROM (
    SELECT hv.cve_id, hv.host_id, h.friendly_name AS hostname,
           COUNT(*) OVER (PARTITION BY hv.cve_id) AS total,
           ROW_NUMBER() OVER (PARTITION BY hv.cve_id ORDER BY h.friendly_name, hv.host_id) AS rn
    FROM (SELECT DISTINCT cve_id, host_id FROM host_vulnerabilities WHERE cve_id = ANY(@ids::text[])) hv
    JOIN hosts h ON h.id = hv.host_id
) s
WHERE s.rn <= @per_cve::bigint
ORDER BY s.cve_id, s.rn;

-- name: ListVulnHostsForCves :many
SELECT DISTINCT host_id FROM host_vulnerabilities WHERE cve_id = ANY(@ids::text[]);

-- name: DeleteHostVulnerabilitiesForCves :exec
DELETE FROM host_vulnerabilities WHERE cve_id = ANY(@ids::text[]);

-- name: InvalidateVulnMatchCacheForCves :exec
DELETE FROM vuln_match_cache c
WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(c.hits) h WHERE h->>'id' = ANY(@ids::text[]));

-- name: ListVulnCveIDsAfter :many
SELECT id FROM vuln_cves WHERE id > @after ORDER BY id LIMIT @lim;

-- name: ListRejectedVulnCveIDs :many
SELECT id FROM vuln_cves WHERE id = ANY(@ids::text[]) AND rejected;

-- name: ListVulnRescanHosts :many
SELECT vi.host_id FROM vuln_inventories vi
WHERE vi.host_id = ANY(@host_ids::text[])
  AND NOT EXISTS (SELECT 1 FROM vuln_scans s WHERE s.host_id = vi.host_id AND s.status = 'matching')
ORDER BY vi.host_id;

-- name: ResetVulnCveFeedLists :exec
UPDATE vuln_cves SET exploit_sources = NULL, fixed_in_count = NULL, windows_fixes_count = NULL
WHERE id = ANY(@ids::text[]);
