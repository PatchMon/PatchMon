package store

import (
	"context"
	"net/url"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
)

// The reads of the scoped API. Each keeps its rows, counts and totals to the host groups of the credential in ctx.

const (
	apiHostColumns = `h.friendly_name, h.hostname`
	// A URL can hold the credentials of a private repository.
	apiRepoURL = `regexp_replace(regexp_replace(%s, '(://)[^/]*@', '\1'), '([?&][^=&]*(token|key|pass|secret|auth|sig)[^=&]*=)[^&]*', '\1***', 'gi')`
	// Alerts about a sign-in can name a user by email address.
	apiNoEmail = `regexp_replace(%s, '[^\s@<>"''(),;:]+@[^\s@<>"''(),;:]+\.[^\s@<>"''(),;:]+', '[email address]', 'g')`

	resultFailed = `('fail', 'failed', 'failure')`
	resultPassed = `('pass', 'passed')`
	resultWarned = `('warn', 'warning', 'warned')`
	// apiResultStatus is normalizeResultStatus for a column.
	apiResultStatus = `(CASE WHEN cr.status IN ` + resultFailed + ` THEN 'fail' WHEN cr.status IN ` + resultPassed + ` THEN 'pass' WHEN cr.status IN ` + resultWarned + ` THEN 'warn'
		WHEN cr.status IN ('skip', 'skipped') THEN 'skip' WHEN cr.status IN ('notapplicable', 'not_applicable', 'na') THEN 'notapplicable' ELSE cr.status END)`
)

func onColumn(sql, column string) string { return strings.ReplaceAll(sql, "%s", column) }

// APIHost is a host as the writes of the scoped API answer with it.
func APIHost(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts("h.id")).Where("h.id = "+q.Arg(id)).Select("h.id, h.friendly_name, h.hostname, h.ip, h.status, h.notes, h.created_at, h.updated_at", "hosts h", "h.id")
}

// APIHostExists finds a host.
func APIHostExists(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts("h.id")).Where("h.id = "+q.Arg(id)).Select("h.id", "hosts h", "h.id")
}

// APIGroupsOfHost is the host's groups that the credential reaches.
func APIGroupsOfHost(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Groups("g.id")).Where("m.host_id = "+q.Arg(id)).Select("g.id, g.name", "host_group_memberships m JOIN host_groups g ON g.id = m.host_group_id", "g.name, g.id")
}

const apiHostGroupColumns = `g.id, g.name, g.description, g.color, g.created_at, g.updated_at,
	(SELECT COUNT(*) FROM host_group_memberships m WHERE m.host_group_id = g.id) AS hosts_count`

// APIHostGroups lists host groups.
func APIHostGroups(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Groups("g.id")).Filter("search", "g.name ILIKE '%' || %s || '%'").Select(apiHostGroupColumns, "host_groups g", "g.name, g.id")
}

// APIHostGroup finds a host group.
func APIHostGroup(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Groups("g.id")).Where("g.id = "+q.Arg(id)).Select(apiHostGroupColumns, "host_groups g", "g.id")
}

// APIGroupsNamed finds the other host groups with a name.
func APIGroupsNamed(ctx context.Context, name, except string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Groups("g.id")).Where("g.name = "+q.Arg(name)).Where("g.id <> "+q.Arg(except)).Select("g.id", "host_groups g", "g.id")
}

// APIHostGroupHosts lists the hosts in a host group.
func APIHostGroupHosts(ctx context.Context, p url.Values, id string) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Groups("m.host_group_id")).Where("m.host_group_id = "+q.Arg(id)).
		Select("h.id AS host_id, "+apiHostColumns+", h.ip, h.os_type, h.os_version, h.status, h.last_update", "host_group_memberships m JOIN hosts h ON h.id = m.host_id", "h.friendly_name, h.id")
}

// apiPackages is packages p with the counts of the credential's hosts as s. Every host writes to the same package row, so a
// limited credential gets the version that its own hosts report.
func apiPackages(q *APIQuery) *APIQuery {
	const shared = `p.id, p.name, left(p.description, 1000) AS description, p.category, `
	const order = "p.name, p.id"
	if !q.Limited() {
		return q.Select(shared+`p.latest_version, COALESCE(s.total_installs, 0) AS hosts_count, COALESCE(s.updates_needed, 0) AS hosts_needing_update,
			COALESCE(s.security_updates, 0) AS hosts_needing_security_update`, "packages p LEFT JOIN mv_package_stats s ON s.package_id = p.id", order)
	}
	return q.Select(shared+`(SELECT COALESCE(NULLIF(hp.available_version, ''), hp.current_version) FROM host_packages hp WHERE hp.package_id = p.id AND `+q.Hosts("hp.host_id")+`
			ORDER BY hp.needs_update DESC, hp.last_checked DESC, hp.id LIMIT 1) AS latest_version,
			s.total_installs AS hosts_count, s.updates_needed AS hosts_needing_update, s.security_updates AS hosts_needing_security_update`,
		`packages p JOIN (SELECT hp.package_id, COUNT(*)::int AS total_installs, COUNT(*) FILTER (WHERE hp.needs_update)::int AS updates_needed,
			COUNT(*) FILTER (WHERE hp.needs_update AND hp.is_security_update)::int AS security_updates
			FROM host_packages hp WHERE `+q.Hosts("hp.host_id")+` GROUP BY hp.package_id) s ON s.package_id = p.id`, order)
}

// APIPackages lists packages.
func APIPackages(ctx context.Context, p url.Values) *APIQuery {
	return apiPackages(NewAPIQuery(ctx, p)).Filter("search", "p.name ILIKE '%' || %s || '%'").Filter("category", "p.category = %s").
		Flag("needs_update", "s.updates_needed > 0", "COALESCE(s.updates_needed, 0) = 0").
		Flag("security_update", "s.security_updates > 0", "COALESCE(s.security_updates, 0) = 0")
}

// APIPackage finds a package that the credential's hosts have.
func APIPackage(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiPackages(q.Where("p.id = " + q.Arg(id)))
}

// APIPackageExists finds a package without counting its hosts.
func APIPackageExists(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	q.Where("p.id = " + q.Arg(id))
	if q.Limited() {
		q.Where("EXISTS (SELECT 1 FROM host_packages hp WHERE hp.package_id = p.id AND " + q.Hosts("hp.host_id") + ")")
	}
	return q.Select("p.id", "packages p", "p.id")
}

// APIPackageHosts lists the hosts that have a package.
func APIPackageHosts(ctx context.Context, p url.Values, id string) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("hp.host_id")).Where("hp.package_id = "+q.Arg(id)).
		Flag("needs_update", "hp.needs_update", "NOT hp.needs_update").Flag("security_update", "hp.needs_update AND hp.is_security_update", "NOT (hp.needs_update AND hp.is_security_update)").
		Select("hp.host_id, "+apiHostColumns+", h.os_type, h.os_version, hp.current_version, hp.available_version, hp.needs_update, hp.is_security_update, hp.last_checked",
			"host_packages hp JOIN hosts h ON h.id = hp.host_id", "h.friendly_name, h.id")
}

func apiRepositories(q *APIQuery) *APIQuery {
	if q.Limited() {
		q.Where("EXISTS (SELECT 1 FROM host_repositories own WHERE own.repository_id = r.id AND " + q.Hosts("own.host_id") + ")")
	}
	return q.Select(`r.id, `+onColumn(apiRepoURL, "r.name")+` AS name, `+onColumn(apiRepoURL, "r.url")+` AS url, r.distribution, r.components, r.repo_type, r.is_active, r.is_secure, r.priority, r.description,
		(SELECT COUNT(*) FROM host_repositories hr WHERE hr.repository_id = r.id AND `+q.Hosts("hr.host_id")+`) AS hosts_count`, "repositories r", "r.name, r.id")
}

// APIRepositories lists repositories.
func APIRepositories(ctx context.Context, p url.Values) *APIQuery {
	return apiRepositories(NewAPIQuery(ctx, p)).
		Filter("search", "("+onColumn(apiRepoURL, "r.name")+" ILIKE '%' || %s || '%' OR "+onColumn(apiRepoURL, "r.url")+" ILIKE '%' || %s || '%')").
		Filter("type", "r.repo_type = %s").Flag("secure", "r.is_secure", "NOT r.is_secure").Flag("active", "r.is_active", "NOT r.is_active")
}

// APIRepository finds a repository that the credential's hosts use.
func APIRepository(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiRepositories(q.Where("r.id = " + q.Arg(id)))
}

// APIRepositoryHosts lists the hosts that use a repository.
func APIRepositoryHosts(ctx context.Context, p url.Values, id string) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("hr.host_id")).Where("hr.repository_id = "+q.Arg(id)).
		Select("hr.host_id, "+apiHostColumns+", h.os_type, h.os_version, hr.is_enabled, hr.last_checked", "host_repositories hr JOIN hosts h ON h.id = hr.host_id", "h.friendly_name, h.id")
}

const (
	apiRunColumns = `pr.id, pr.host_id, ` + apiHostColumns + `, pr.patch_type,
		COALESCE(pr.package_names, CASE WHEN pr.package_name IS NOT NULL THEN jsonb_build_array(pr.package_name) END) AS package_names,
		pr.status, pr.dry_run, pr.reboot_policy, pr.reboot_required, pr.policy_name, pr.batch_id, pr.validation_run_id, pr.retried_as_run_id,
		(SELECT x.id FROM patch_runs x WHERE pr.dry_run AND pr.status = 'approved' AND x.validation_run_id = pr.id ORDER BY x.created_at DESC, x.id DESC LIMIT 1) AS used_by_run_id,
		COALESCE(pr.policy_snapshot ? 'used_without_approval', FALSE) AS used_without_approval,
		left(pr.error_message, 1024) AS error_message, pr.failure_cause, pr.decline_reason, pr.scheduled_at, pr.started_at, pr.completed_at, pr.created_at, pr.updated_at,
		split_part(COALESCE(u.username, pr.requested_by_username_snapshot), '@', 1) AS requested_by, split_part(au.username, '@', 1) AS approved_by,
		pr.api_credential_id, pr.api_credential_name`
	apiRunTables = `patch_runs pr JOIN hosts h ON h.id = pr.host_id LEFT JOIN users u ON u.id = pr.triggered_by_user_id LEFT JOIN users au ON au.id = pr.approved_by_user_id`

	// The same runs that the web page calls active.
	apiRunActive = `pr.status IN ('scheduled', 'queued', 'running', 'pending_validation', 'pending_approval', 'validated')
		AND (NOT pr.dry_run OR pr.status IN ('pending_validation', 'pending_approval', 'validated'))`
)

// APIPatchRuns lists patch runs.
func APIPatchRuns(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	credential, _ := apiscope.CredentialOf(ctx)
	own := q.Arg(credential) + "::text"
	return q.Where(q.Hosts("pr.host_id")).Filter("host_id", "pr.host_id = %s").Filter("status", "pr.status = %s").
		OneOf("patch_type", "pr.patch_type = %s", "patch_all", "patch_package").Flag("dry_run", "pr.dry_run", "NOT pr.dry_run").Filter("batch_id", "pr.batch_id = %s").
		Flag("started_by_this_credential", "pr.api_credential_id = "+own, "pr.api_credential_id IS DISTINCT FROM "+own).
		Select(apiRunColumns, apiRunTables, "pr.created_at DESC, pr.id")
}

// APIActivePatchRuns lists the patch runs that have not ended.
func APIActivePatchRuns(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("pr.host_id")).Where(apiRunActive).Filter("host_id", "pr.host_id = %s").Select(apiRunColumns, apiRunTables, "pr.created_at, pr.id")
}

// APIPatchRun finds a patch run with its output.
func APIPatchRun(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil).Large()
	return q.Where(q.Hosts("pr.host_id")).Where("pr.id = "+q.Arg(id)).Select(apiRunColumns+", pr.packages_affected, pr.shell_output AS output", apiRunTables, "pr.id")
}

// APIPatchRunItems lists what a patch run did to each update.
func APIPatchRunItems(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts("i.host_id")).Where("i.patch_run_id = "+q.Arg(id)).
		Select(`i.id, i.kind, i.identifier, i.version, i.title, i.kb, i.status, i.result_code, i.hresult, i.exit_code, i.reboot_required, i.message, i.started_at, i.completed_at`,
			"patch_run_items i", "i.created_at, i.id")
}

// APIReboots lists reboots.
func APIReboots(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("hr.host_id")).Filter("host_id", "hr.host_id = %s").Filter("status", "hr.status = %s").
		OneOf("source", "hr.source = %s", "manual", "patch_run", "policy").
		Select(`hr.id, hr.host_id, `+apiHostColumns+`, hr.status, hr.source, hr.reason, hr.patch_run_id, hr.delay_seconds, hr.scheduled_at, hr.sent_at,
			hr.rebooting_at, hr.completed_at, hr.boot_time_before, hr.boot_time_after, hr.error_message, hr.created_at, split_part(u.username, '@', 1) AS requested_by,
			hr.api_credential_id, hr.api_credential_name`,
			`host_reboots hr JOIN hosts h ON h.id = hr.host_id LEFT JOIN users u ON u.id = hr.requested_by_user_id`, "hr.created_at DESC, hr.id")
}

const (
	apiScanColumns = `cs.id, cs.host_id, ` + apiHostColumns + `, cs.profile_id, cp.name AS profile_name, cp.type AS profile_type, cs.status, cs.score, cs.total_rules,
		cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable, left(cs.error_message, 1024) AS error_message, cs.started_at, cs.completed_at,
		cs.api_credential_id, cs.api_credential_name`
	apiScanTables = `compliance_scans cs JOIN hosts h ON h.id = cs.host_id JOIN compliance_profiles cp ON cp.id = cs.profile_id`
)

func latestScans(q *APIQuery) string {
	return `SELECT DISTINCT ON (cs.host_id, cs.profile_id) cs.id, cs.host_id, cs.profile_id, cs.score, cs.passed, cs.failed, cs.warnings, cs.skipped, cs.not_applicable, cs.completed_at
		FROM compliance_scans cs WHERE cs.status = 'completed' AND ` + q.Hosts("cs.host_id") + ` ORDER BY cs.host_id, cs.profile_id, cs.completed_at DESC`
}

// APIComplianceSummary adds up the latest scan of each profile on each host.
func APIComplianceSummary(ctx context.Context) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Select("hosts.*, scans.*", `(SELECT COUNT(*) AS hosts_total, COUNT(*) FILTER (WHERE h.compliance_enabled) AS hosts_enabled FROM hosts h WHERE `+q.Hosts("h.id")+`) hosts,
		(SELECT COUNT(DISTINCT l.host_id) AS hosts_scanned, COALESCE(SUM(l.passed), 0)::bigint AS passed, COALESCE(SUM(l.failed), 0)::bigint AS failed,
			COALESCE(SUM(l.warnings), 0)::bigint AS warnings, COALESCE(SUM(l.skipped), 0)::bigint AS skipped, COALESCE(SUM(l.not_applicable), 0)::bigint AS not_applicable,
			AVG(l.score) AS average_score, MAX(l.completed_at) AS last_scan_at FROM (`+latestScans(q)+`) l) scans`, "")
}

// APIComplianceProfiles adds up the latest scans by profile.
func APIComplianceProfiles(ctx context.Context) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Select(`cp.id, cp.name, cp.type, s.hosts_scanned, s.average_score, s.passed, s.failed`,
		`compliance_profiles cp JOIN (SELECT l.profile_id, COUNT(*) AS hosts_scanned, AVG(l.score) AS average_score, SUM(l.passed)::bigint AS passed, SUM(l.failed)::bigint AS failed
			FROM (`+latestScans(q)+`) l GROUP BY l.profile_id) s ON s.profile_id = cp.id`, "cp.name")
}

// APIHostCompliance is the latest scan of each profile on the given hosts.
func APIHostCompliance(ctx context.Context, ids []string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where("l.host_id = ANY("+q.Arg(ids)+"::text[])").
		Select("l.host_id, l.id AS scan_id, l.profile_id, cp.name AS profile_name, cp.type AS profile_type, l.score, l.passed, l.failed, l.warnings, l.completed_at",
			"("+latestScans(q)+") l JOIN compliance_profiles cp ON cp.id = l.profile_id", "cp.name")
}

// APIComplianceScans lists compliance scans.
func APIComplianceScans(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("cs.host_id")).Filter("host_id", "cs.host_id = %s").Filter("status", "cs.status = %s").
		Filter("profile_id", "cs.profile_id = %s").Filter("profile_type", "cp.type = %s").Select(apiScanColumns, apiScanTables, "cs.started_at DESC, cs.id")
}

// APIComplianceScan finds a compliance scan.
func APIComplianceScan(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts("cs.host_id")).Where("cs.id = "+q.Arg(id)).Select(apiScanColumns, apiScanTables, "cs.id")
}

// APIComplianceResults lists the results of a scan, with the status words of the web page.
func APIComplianceResults(ctx context.Context, p url.Values, scanID string) *APIQuery {
	q := NewAPIQuery(ctx, p).Large()
	return q.Where(q.Hosts("cs.host_id")).Where("cr.scan_id = "+q.Arg(scanID)).Filter("status", apiResultStatus+" = %s").Filter("severity", "ru.severity = %s").
		Select(`cr.id, cr.rule_id, ru.rule_ref, ru.title, ru.severity, ru.section, `+apiResultStatus+` AS status, cr.finding, cr.actual, cr.expected, COALESCE(cr.remediation, ru.remediation) AS remediation`,
			"compliance_results cr JOIN compliance_scans cs ON cs.id = cr.scan_id JOIN compliance_rules ru ON ru.id = cr.rule_id", "ru.rule_ref, cr.id")
}

// apiRules is the rules with what the latest scans of the credential's hosts found.
func apiRules(q *APIQuery, ruleID, more string) *APIQuery {
	return q.Select(`ru.id, ru.rule_ref, ru.title, ru.severity, ru.section, cp.id AS profile_id, cp.name AS profile_name, cp.type AS profile_type, s.hosts_passed, s.hosts_failed, s.hosts_warned`+more,
		`compliance_rules ru JOIN compliance_profiles cp ON cp.id = ru.profile_id JOIN (SELECT cr.rule_id, COUNT(*) FILTER (WHERE cr.status IN `+resultPassed+`) AS hosts_passed,
			COUNT(*) FILTER (WHERE cr.status IN `+resultFailed+`) AS hosts_failed, COUNT(*) FILTER (WHERE cr.status IN `+resultWarned+`) AS hosts_warned
			FROM (`+latestScans(q)+`) l JOIN compliance_results cr ON cr.scan_id = l.id`+ruleID+` GROUP BY cr.rule_id) s ON s.rule_id = ru.id`, "s.hosts_failed DESC, ru.rule_ref, ru.id")
}

// APIComplianceRules lists rules, the most failures first.
func APIComplianceRules(ctx context.Context, p url.Values) *APIQuery {
	return apiRules(NewAPIQuery(ctx, p), "", "").Filter("search", "(ru.title ILIKE '%' || %s || '%' OR ru.rule_ref ILIKE '%' || %s || '%')").Filter("severity", "ru.severity = %s").
		Filter("profile_id", "ru.profile_id = %s").Flag("failing", "s.hosts_failed > 0", "s.hosts_failed = 0")
}

// APIComplianceRule finds a rule with its text.
func APIComplianceRule(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil).Large()
	rule := q.Arg(id)
	return apiRules(q.Where("ru.id = "+rule), " AND cr.rule_id = "+rule, ", ru.description, ru.rationale, ru.remediation")
}

// APIComplianceTrends lists the scores of a host.
func APIComplianceTrends(ctx context.Context, p url.Values, hostID string) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("cs.host_id")).Where("cs.host_id = "+q.Arg(hostID)).Where("cs.status = 'completed'").Filter("profile_type", "cp.type = %s").
		Select("cs.id AS scan_id, cp.id AS profile_id, cp.name AS profile_name, cp.type AS profile_type, cs.score, cs.passed, cs.failed, cs.completed_at",
			"compliance_scans cs JOIN compliance_profiles cp ON cp.id = cs.profile_id", "cs.completed_at DESC, cs.id")
}

const (
	apiAlertHost   = `(CASE WHEN jsonb_typeof(a.metadata -> 'host_id') = 'string' THEN a.metadata ->> 'host_id' END)`
	apiAlertTables = `alerts a LEFT JOIN hosts h ON h.id = ` + apiAlertHost + ` LEFT JOIN users u ON u.id = a.assigned_to_user_id LEFT JOIN users ru ON ru.id = a.resolved_by_user_id`
)

func apiAlerts(q *APIQuery) *APIQuery {
	title, message := onColumn(apiNoEmail, "a.title"), onColumn(apiNoEmail, "a.message")
	if q.Limited() {
		// These alerts name both the node and the guest, and only one of them is known to be in the credential's host groups.
		title = `(CASE a.type WHEN 'guest_snapshot_overdue' THEN 'Snapshot not removed' WHEN 'guest_storage_high' THEN 'Storage almost full' WHEN 'guest_snapshot_stuck' THEN 'Guest stuck after a snapshot' ELSE ` + title + ` END)`
		message = `(CASE WHEN a.type IN ('guest_snapshot_overdue', 'guest_storage_high', 'guest_snapshot_stuck') THEN 'The details name other hosts, so this API key does not show them.' ELSE ` + message + ` END)`
	}
	return q.Large().Where(q.Hosts(apiAlertHost)).Select(`a.id, a.type, a.severity, `+title+` AS title, `+message+` AS message, a.is_active, `+apiAlertHost+` AS host_id, `+apiHostColumns+`,
		a.assigned_to_user_id, split_part(u.username, '@', 1) AS assigned_to, a.resolved_at, split_part(ru.username, '@', 1) AS resolved_by, a.created_at, a.updated_at,
		(SELECT ah.action FROM alert_history ah WHERE ah.alert_id = a.id ORDER BY ah.created_at DESC, ah.id DESC LIMIT 1) AS last_action`, apiAlertTables, "a.created_at DESC, a.id")
}

// APIAlerts lists alerts. A limited credential does not see the alerts that belong to no host.
func APIAlerts(ctx context.Context, p url.Values) *APIQuery {
	return apiAlerts(NewAPIQuery(ctx, p)).Filter("type", "a.type = %s").Filter("severity", "lower(a.severity) = lower(%s)").Filter("host_id", apiAlertHost+" = %s").
		Flag("active", "a.is_active", "NOT a.is_active").Flag("assigned", "a.assigned_to_user_id IS NOT NULL", "a.assigned_to_user_id IS NULL")
}

// APIAlert finds an alert.
func APIAlert(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiAlerts(q.Where("a.id = " + q.Arg(id)))
}

// APIAlertExists finds an alert without its texts.
func APIAlertExists(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts(apiAlertHost)).Where("a.id = "+q.Arg(id)).Select("a.id", "alerts a", "a.id")
}

// APIAlertCounts counts alerts.
func APIAlertCounts(ctx context.Context) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Select("c.*", `(SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE a.is_active) AS active, COUNT(*) FILTER (WHERE a.is_active AND a.assigned_to_user_id IS NULL) AS active_unassigned,
		COUNT(*) FILTER (WHERE a.is_active AND lower(a.severity) = 'critical') AS active_critical, COUNT(*) FILTER (WHERE a.is_active AND lower(a.severity) = 'error') AS active_error,
		COUNT(*) FILTER (WHERE a.is_active AND lower(a.severity) = 'warning') AS active_warning, COUNT(*) FILTER (WHERE a.is_active AND lower(a.severity) = 'informational') AS active_informational
		FROM alerts a WHERE `+q.Hosts(apiAlertHost)+`) c`, "")
}

// APIAlertTypes counts active alerts by type.
func APIAlertTypes(ctx context.Context) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Select("c.type, c.active", "(SELECT a.type, COUNT(*) AS active FROM alerts a WHERE a.is_active AND "+q.Hosts(apiAlertHost)+" GROUP BY a.type) c", "c.type")
}

// APIAlertHistory lists what happened to an alert.
func APIAlertHistory(ctx context.Context, p url.Values, id string) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts(apiAlertHost)).Where("ah.alert_id = "+q.Arg(id)).Select("ah.id, ah.action, ah.created_at, split_part(u.username, '@', 1) AS by",
		"alert_history ah JOIN alerts a ON a.id = ah.alert_id LEFT JOIN users u ON u.id = ah.user_id", "ah.created_at DESC, ah.id")
}

// APIDockerHosts lists the hosts with Docker.
func APIDockerHosts(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("h.id")).
		Where("h.id IN (SELECT host_id FROM docker_containers UNION SELECT host_id FROM docker_host_images UNION SELECT host_id FROM docker_volumes UNION SELECT host_id FROM docker_networks)").
		Select(`h.id AS host_id, `+apiHostColumns+`, h.ip,
			(SELECT COUNT(*) FROM docker_containers c WHERE c.host_id = h.id) AS containers_count, (SELECT COUNT(*) FROM docker_containers c WHERE c.host_id = h.id AND c.status = 'running') AS containers_running,
			(SELECT COUNT(*) FROM docker_host_images i WHERE i.host_id = h.id) AS images_count, (SELECT COUNT(*) FROM docker_volumes v WHERE v.host_id = h.id) AS volumes_count,
			(SELECT COUNT(*) FROM docker_networks n WHERE n.host_id = h.id) AS networks_count`, "hosts h", "h.friendly_name, h.id")
}

func apiContainers(q *APIQuery) *APIQuery {
	return q.Large().Where(q.Hosts("c.host_id")).
		Select(`c.id, c.host_id, `+apiHostColumns+`, c.container_id, c.name, c.image_id, c.image_name, c.image_tag, c.image_stale, c.status, c.state, c.ports, c.restart_count, c.created_at, c.started_at, c.last_checked`,
			"docker_containers c JOIN hosts h ON h.id = c.host_id", "c.name, c.id")
}

// APIDockerContainers lists containers.
func APIDockerContainers(ctx context.Context, p url.Values) *APIQuery {
	return apiContainers(NewAPIQuery(ctx, p)).Filter("host_id", "c.host_id = %s").Filter("status", "c.status = %s").Filter("image_id", "c.image_id = %s").
		Filter("search", "(c.name ILIKE '%' || %s || '%' OR c.image_name ILIKE '%' || %s || '%')")
}

// APIDockerContainer finds a container.
func APIDockerContainer(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiContainers(q.Where("c.id = " + q.Arg(id)))
}

// apiImages is images i. Every host writes to the same image row, so a limited credential gets when its own hosts saw the image.
func apiImages(q *APIQuery) *APIQuery {
	seen, join := "i.last_checked", "LEFT JOIN"
	if q.Limited() {
		seen, join = "o.last_seen", "JOIN"
	}
	columns := `i.id, i.repository, i.tag, i.image_id, i.digest, i.size_bytes, i.source, `
	if !q.Limited() {
		columns += `i.created_at, `
	}
	return q.Select(columns+seen+` AS last_checked, COALESCE(o.hosts_count, 0) AS hosts_count, COALESCE(o.containers_count, 0) AS containers_count, `+apiImageUpdate(q)+` AS update_available`,
		`docker_images i `+join+` (SELECT s.image_id, COUNT(DISTINCT s.host_id) AS hosts_count, SUM(s.containers)::bigint AS containers_count, MAX(s.seen) AS last_seen FROM (
			SELECT hi.image_id, hi.host_id, 0 AS containers, hi.last_seen AS seen FROM docker_host_images hi WHERE `+q.Hosts("hi.host_id")+`
			UNION ALL SELECT c.image_id, c.host_id, 1, c.last_checked FROM docker_containers c WHERE c.image_id IS NOT NULL AND `+q.Hosts("c.host_id")+`) s GROUP BY s.image_id) o ON o.image_id = i.id`,
		"i.repository, i.tag, i.id")
}

func apiImageUpdate(q *APIQuery) string {
	return `EXISTS (SELECT 1 FROM docker_image_checks ic WHERE ic.image_id = i.id AND ic.status = 'update_available' AND ` + q.Hosts("ic.host_id") + `)`
}

// APIDockerImages lists images.
func APIDockerImages(ctx context.Context, p url.Values) *APIQuery {
	q := apiImages(NewAPIQuery(ctx, p))
	update := apiImageUpdate(q)
	return q.Filter("search", "i.repository ILIKE '%' || %s || '%'").Filter("source", "i.source = %s").Flag("update_available", update, "NOT "+update)
}

// APIDockerImage finds an image.
func APIDockerImage(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiImages(q.Where("i.id = " + q.Arg(id)))
}

// APIDockerImageChecks lists the update check of an image on each host.
func APIDockerImageChecks(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return q.Where(q.Hosts("ic.host_id")).Where("ic.image_id = "+q.Arg(id)).
		Select("ic.host_id, "+apiHostColumns+", ic.status, ic.reason, ic.registry, ic.local_digest, ic.remote_digest, ic.checked_at, ic.first_seen_update_at",
			"docker_image_checks ic JOIN hosts h ON h.id = ic.host_id", "h.friendly_name, h.id")
}

// APIDockerNetworks lists networks.
func APIDockerNetworks(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("n.host_id")).Filter("host_id", "n.host_id = %s").Filter("driver", "n.driver = %s").Filter("search", "n.name ILIKE '%' || %s || '%'").
		Select("n.id, n.host_id, "+apiHostColumns+", n.network_id, n.name, n.driver, n.scope, n.internal, n.ipv6_enabled, n.container_count, n.created_at, n.last_checked",
			"docker_networks n JOIN hosts h ON h.id = n.host_id", "n.name, n.id")
}

// APIDockerVolumes lists volumes. The options of a volume are left out, because they can hold a password.
func APIDockerVolumes(ctx context.Context, p url.Values) *APIQuery {
	q := NewAPIQuery(ctx, p)
	return q.Where(q.Hosts("v.host_id")).Filter("host_id", "v.host_id = %s").Filter("driver", "v.driver = %s").Filter("search", "v.name ILIKE '%' || %s || '%'").
		Select("v.id, v.host_id, "+apiHostColumns+", v.volume_id, v.name, v.driver, v.scope, v.size_bytes, v.ref_count, v.created_at, v.last_checked",
			"docker_volumes v JOIN hosts h ON h.id = v.host_id", "v.name, v.id")
}

// apiPolicies keeps a limited credential to the default policy and to those assigned to its groups or hosts.
func apiPolicies(q *APIQuery) *APIQuery {
	if q.Limited() {
		q.Where("p.is_default OR EXISTS (SELECT 1 FROM policy_assignments pa WHERE pa.policy_id = p.id AND (pa.target_type = 'group' AND " + q.Groups("pa.target_id") +
			" OR pa.target_type = 'host' AND " + q.Hosts("pa.target_id") + "))")
	}
	return q.Large().Select("p.id, p.name, p.description, p.priority, p.is_default, p.settings, p.created_at, p.updated_at", "policies p", "p.is_default, p.priority, p.name, p.id")
}

// APIPolicies lists Host Policies.
func APIPolicies(ctx context.Context, p url.Values) *APIQuery {
	return apiPolicies(NewAPIQuery(ctx, p))
}

// APIPolicy finds a Host Policy.
func APIPolicy(ctx context.Context, id string) *APIQuery {
	q := NewAPIQuery(ctx, nil)
	return apiPolicies(q.Where("p.id = " + q.Arg(id)))
}
