package vuln

import (
	"context"
	"net/url"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const scopedStatusSQL = `CASE v.rank WHEN 6 THEN 'fixable' WHEN 5 THEN 'reboot_required' WHEN 4 THEN 'not_offered' WHEN 3 THEN 'unknown' WHEN 2 THEN 'no_fix' WHEN 1 THEN 'unconfirmed' ELSE '' END`

// scopedCVERows is each CVE once, in its worst state on the credential's hosts, as v, and what is known about it as c.
func scopedCVERows(q *store.APIQuery, only string) *store.APIQuery {
	return q.Select(`v.cve_id AS id, COALESCE(c.severity, 'unknown') AS severity, c.cvss, c.cvss_vector, c.epss, c.epss_percentile, COALESCE(c.kev, FALSE) AS known_exploited,
		COALESCE(c.kev_ransomware, FALSE) AS known_ransomware, COALESCE(c.has_exploit, FALSE) AS has_exploit, COALESCE(c.remote, FALSE) AS remote, c.published, left(c.summary, 2000) AS summary,
		`+scopedStatusSQL+` AS status, v.exposed, v.hosts_count,
		ARRAY(SELECT DISTINCT p.package_name FROM host_vulnerabilities p WHERE p.cve_id = v.cve_id AND `+q.Hosts("p.host_id")+` ORDER BY 1 LIMIT 50) AS packages`,
		`(SELECT cve_id, MAX(rank) AS rank, bool_or(exposed) AS exposed, COUNT(*) AS hosts_count
			FROM (SELECT cve_id, host_id, MAX(`+statusRankSQL+`) AS rank, bool_or(exposed) AS exposed FROM host_vulnerabilities WHERE `+q.Hosts("host_id")+only+` GROUP BY 1, 2) h GROUP BY cve_id) v
			LEFT JOIN vuln_cves c ON c.id = v.cve_id`, `COALESCE(c.kev, FALSE) DESC, `+severityRankSQL+` DESC, COALESCE(c.cvss, 0) DESC, v.cve_id DESC`)
}

func scopedCVEs(ctx context.Context, p url.Values) *store.APIQuery {
	q := scopedCVERows(store.NewAPIQuery(ctx, p), "")
	return q.OneOf("severity", "COALESCE(c.severity, 'unknown') = %s", severityByRank...).OneOf("status", scopedStatusSQL+" = %s", statusByRank[1:]...).
		Filter("search", "(v.cve_id ILIKE '%' || %s || '%' OR c.summary ILIKE '%' || %s || '%')").
		Flag("known_exploited", "COALESCE(c.kev, FALSE)", "NOT COALESCE(c.kev, FALSE)").Flag("fixable", "v.rank = 6", "v.rank <> 6").
		Filter("host_id", "EXISTS (SELECT 1 FROM host_vulnerabilities own WHERE own.cve_id = v.cve_id AND own.host_id = %s AND "+q.Hosts("own.host_id")+")")
}

func scopedCVE(ctx context.Context, id string) *store.APIQuery {
	q := store.NewAPIQuery(ctx, nil)
	return scopedCVERows(q, " AND cve_id = "+q.Arg(id))
}

func scopedCVEExists(ctx context.Context, id string) *store.APIQuery {
	q := store.NewAPIQuery(ctx, nil)
	return q.Select("v.cve_id", "(SELECT cve_id FROM host_vulnerabilities WHERE cve_id = "+q.Arg(id)+" AND "+q.Hosts("host_id")+" LIMIT 1) v", "")
}

const scopedAffected = `v.package_name AS package, v.source_package, v.installed_version, v.fixed_version, v.candidate_version, v.status, v.exposed, v.source, v.first_seen, v.last_seen`

func scopedCVEHosts(ctx context.Context, p url.Values, id string) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("v.host_id")).Where("v.cve_id = "+q.Arg(id)).OneOf("status", "v.status = %s", statusByRank[1:]...).
		Select("v.host_id, h.friendly_name, h.hostname, "+scopedAffected, "host_vulnerabilities v JOIN hosts h ON h.id = v.host_id",
			"h.friendly_name, v.host_id, v.package_name, v.source_package")
}

func scopedHostVulnerabilities(ctx context.Context, p url.Values, hostID string) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p).Large()
	return q.Where(q.Hosts("v.host_id")).Where("v.host_id = "+q.Arg(hostID)).OneOf("status", "v.status = %s", statusByRank[1:]...).
		OneOf("severity", "COALESCE(c.severity, 'unknown') = %s", severityByRank...).
		Select("v.cve_id, COALESCE(c.severity, 'unknown') AS severity, c.cvss, c.epss, COALESCE(c.kev, FALSE) AS known_exploited, c.summary, "+scopedAffected,
			"host_vulnerabilities v LEFT JOIN vuln_cves c ON c.id = v.cve_id", "COALESCE(c.kev, FALSE) DESC, "+severityRankSQL+" DESC, v.cve_id DESC, v.package_name, v.source_package")
}

func scopedPackages(ctx context.Context, p url.Values) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p)
	return q.Select("s.*, n.hosts_count", `(SELECT p.name, COUNT(*) FILTER (WHERE p.confirmed) AS cves, COUNT(*) FILTER (WHERE p.confirmed AND c.severity = 'critical') AS critical,
			COUNT(*) FILTER (WHERE p.confirmed AND c.severity = 'high') AS high, COUNT(*) FILTER (WHERE p.confirmed AND c.severity = 'medium') AS medium,
			COUNT(*) FILTER (WHERE p.confirmed AND c.severity = 'low') AS low, COUNT(*) FILTER (WHERE p.confirmed AND c.kev) AS known_exploited,
			COUNT(*) FILTER (WHERE p.fixable) AS fixable, COUNT(*) FILTER (WHERE NOT p.confirmed) AS unconfirmed
		FROM (SELECT `+packageKeySQL+` AS name, cve_id, bool_or(status <> 'unconfirmed') AS confirmed, bool_or(status IN ('fixable', 'reboot_required')) AS fixable
			FROM host_vulnerabilities WHERE `+q.Hosts("host_id")+` GROUP BY 1, 2) p LEFT JOIN vuln_cves c ON c.id = p.cve_id GROUP BY p.name) s
		JOIN (SELECT name, COUNT(*) AS hosts_count FROM (SELECT DISTINCT `+packageKeySQL+` AS name, host_id FROM host_vulnerabilities WHERE `+q.Hosts("host_id")+`) d GROUP BY name) n ON n.name = s.name`,
		"s.known_exploited DESC, s.critical DESC, s.cves DESC, s.name").Filter("search", "s.name ILIKE '%' || %s || '%'")
}

func scopedHosts(ctx context.Context, p url.Values) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("h.id")).Filter("host_id", "h.id = %s").Flag("scanned", "s.matched_at IS NOT NULL", "s.matched_at IS NULL").
		Select(`h.id AS host_id, h.friendly_name, h.hostname, h.os_type, h.os_version, s.matched_at IS NOT NULL AS scanned, s.matched_at AS last_scan_at,
		round(COALESCE(s.risk, 0)::numeric, 1)::float8 AS risk, COALESCE(s.cves, 0) AS cves, COALESCE(s.critical, 0) AS critical, COALESCE(s.high, 0) AS high, COALESCE(s.medium, 0) AS medium,
		COALESCE(s.low, 0) AS low, COALESCE(s.kev, 0) AS known_exploited, COALESCE(s.fixable, 0) AS fixable, COALESCE(s.no_fix, 0) AS no_fix, COALESCE(s.unconfirmed, 0) AS unconfirmed,
		COALESCE(s.findings, 0) AS findings, COALESCE(s.exposed, FALSE) AS exposed, COALESCE(s.reboot_required OR s.reboot > 0, FALSE) AS reboot_pending`,
			"hosts h LEFT JOIN vuln_host_state s ON s.host_id = h.id", "CASE WHEN s.matched_at IS NULL THEN -1 ELSE s.risk END DESC, h.friendly_name, h.id")
}

func scopedFindings(ctx context.Context, p url.Values) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p).Large()
	return q.Where(q.Hosts("f.host_id")).Filter("host_id", "f.host_id = %s").Filter("kind", "f.kind = %s").Filter("severity", "f.severity = %s").
		Select("f.host_id, h.friendly_name, h.hostname, f.kind, f.ref, f.severity, f.title, f.detail, f.first_seen, f.last_seen",
			"host_security_findings f JOIN hosts h ON h.id = f.host_id",
			"CASE f.severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END, h.friendly_name, f.kind, f.ref, f.host_id")
}

func scopedScans(ctx context.Context, p url.Values) *store.APIQuery {
	q := store.NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("s.host_id")).Filter("host_id", "s.host_id = %s").Filter("status", "s.status = %s").
		Select("s.id, s.host_id, h.friendly_name, h.hostname, s.trigger, s.status, s.started_at, s.finished_at, s.items_total, s.items_unanswered, s.cves_found",
			"vuln_scans s JOIN hosts h ON h.id = s.host_id", "s.started_at DESC, s.id")
}

func scopedSummary(ctx context.Context) *store.APIQuery {
	q := store.NewAPIQuery(ctx, nil)
	return q.Select("cves.*, hosts.*", `(SELECT COUNT(*) FILTER (WHERE v.rank > 1) AS cves, COUNT(*) FILTER (WHERE v.rank > 1 AND c.severity = 'critical') AS critical, COUNT(*) FILTER (WHERE v.rank > 1 AND c.severity = 'high') AS high,
			COUNT(*) FILTER (WHERE v.rank > 1 AND c.severity = 'medium') AS medium, COUNT(*) FILTER (WHERE v.rank > 1 AND c.severity = 'low') AS low,
			COUNT(*) FILTER (WHERE v.rank > 1 AND COALESCE(c.severity, 'unknown') = 'unknown') AS unknown, COUNT(*) FILTER (WHERE v.rank > 1 AND c.kev) AS known_exploited,
			COUNT(*) FILTER (WHERE v.rank > 1 AND v.exposed) AS exposed, COUNT(*) FILTER (WHERE v.rank = 6) AS fixable, COUNT(*) FILTER (WHERE v.rank = 4) AS not_offered, COUNT(*) FILTER (WHERE v.rank = 3) AS fix_unknown, COUNT(*) FILTER (WHERE v.rank = 2) AS no_fix,
			COUNT(*) FILTER (WHERE v.rank = 5) AS reboot_required, COUNT(*) FILTER (WHERE v.rank = 1) AS unconfirmed
			FROM (SELECT cve_id, MAX(`+statusRankSQL+`) AS rank, bool_or(exposed) AS exposed FROM host_vulnerabilities WHERE `+q.Hosts("host_id")+` GROUP BY 1) v
			LEFT JOIN vuln_cves c ON c.id = v.cve_id) cves,
		(SELECT COUNT(*) AS hosts_total, COUNT(s.matched_at) AS hosts_scanned, COUNT(*) FILTER (WHERE s.matched_at IS NOT NULL AND (s.reboot_required OR s.reboot > 0)) AS hosts_reboot_pending, MAX(s.matched_at) AS last_scan_at
			FROM hosts h LEFT JOIN vuln_host_state s ON s.host_id = h.id WHERE `+q.Hosts("h.id")+`) hosts`, "")
}
