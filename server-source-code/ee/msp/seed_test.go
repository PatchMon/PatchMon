package msp_test

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	private = "privatemark"
	staff   = "staffmark"
)

// owner is one side of the seeded data. Every name it has contains mark.
type owner struct {
	mark, clientID, groupID string
	userName, token         string
	hosts, apis, runs       []string
	pkgID, repoID, cve      string
	sessionID, userID       string
}

type world struct {
	common, straySide string
	staffID           string
	seq               int
}

func newWorld(r *rig) *world {
	w := &world{common: uuid.NewString(), straySide: uuid.NewString()}
	now := time.Now().UTC().Add(-time.Hour)
	w.staffID = r.user(staff+"-admin", "superadmin", "")
	r.insert("packages", map[string]any{"id": w.common, "name": "common-pkg", "description": "common", "category": "common", "latest_version": "2.0", "created_at": now, "updated_at": now})
	r.insert("host_groups", map[string]any{"id": w.straySide, "name": staff + "-group", "description": private, "created_at": now, "updated_at": now})
	r.exec(`UPDATE policies SET name = $1, description = $1, settings = settings || '{"approval": {"approver_must_differ": true}}'::jsonb`, staff+"-policy")
	r.exec(`UPDATE settings SET github_repo_url = $1, ssh_key_path = $1, ai_api_key = $1, oidc_client_secret = $1, discord_client_secret = $1, update_interval = 45`, private)
	return w
}

// client seeds a client with one mapped group and a user who may view everything a client user can.
func (w *world) client(r *rig, mark string) *owner {
	r.t.Helper()
	o := &owner{mark: mark, clientID: uuid.NewString()}
	r.insert("msp_clients", map[string]any{"id": o.clientID, "name": mark + "-client"})
	w.group(r, o)
	r.insert("msp_client_groups", map[string]any{"host_group_id": o.groupID, "client_id": o.clientID})
	o.userName = mark + "-user"
	o.userID = r.user(o.userName, "readonly", o.clientID)
	o.token = r.login(o.userName)
	if err := r.d.RawQueryRow(context.Background(), `SELECT id FROM user_sessions WHERE user_id = $1`, o.userID).Scan(&o.sessionID); err != nil {
		r.t.Fatal(err)
	}
	return o
}

func (w *world) group(r *rig, o *owner) {
	now := time.Now().UTC()
	o.groupID = uuid.NewString()
	r.insert("host_groups", map[string]any{"id": o.groupID, "name": o.mark + "-group", "description": private, "color": "#123456", "created_at": now, "updated_at": now})
}

func (w *world) join(r *rig, hostID, groupID string) {
	r.insert("host_group_memberships", map[string]any{"id": uuid.NewString(), "host_id": hostID, "host_group_id": groupID, "created_at": time.Now().UTC()})
}

// host seeds one host in groups with a row in every table a client page reads.
func (w *world) host(r *rig, o *owner, groups ...string) {
	r.t.Helper()
	w.seq++
	now := time.Now().UTC().Truncate(time.Second)
	m := o.mark
	id, api := uuid.NewString(), "api-"+uuid.NewString()
	o.hosts, o.apis = append(o.hosts, id), append(o.apis, api)
	json := `{"k": "` + m + `"}`
	hidden := `{"k": "` + private + `", "allow_reboot": true}`
	r.insert("hosts", map[string]any{
		"id": id, "friendly_name": m + "-host", "hostname": m + ".example", "ip": "10.0.0.1", "os_type": "ubuntu", "os_version": "24.04-" + m,
		"status": "active", "last_update": now, "created_at": now, "updated_at": now, "api_id": api, "api_key": private + id, "agent_version": "2.2.0",
		"notes": private, "machine_id": private + id, "identity_fingerprint": private, "identity_prev_fingerprint": private, "reported_host_id": private,
		"enrolment_machine_id": private, "report_rejected_reason": private, "report_rejected_message": private, "report_rejected_at": now,
		"license_refused_platform": private, "install_warning": private, "compliance_default_profile_id": private, "compliance_scanner_status": hidden,
		"dns_servers": `["` + m + `"]`, "disk_details": json, "network_interfaces": `[` + json + `]`, "gateway_ip": "10.0.0.254", "needs_reboot": true,
		"reboot_reason": m + " kernel", "agent_permissions": `{"allow_reboot": true}`, "identity_conflict_at": now,
	})
	for _, g := range groups {
		w.join(r, id, g)
	}
	r.reg.Register(api, true, "")

	if o.pkgID == "" {
		o.pkgID, o.repoID, o.cve = uuid.NewString(), uuid.NewString(), "CVE-2026-"+m
		r.insert("packages", map[string]any{"id": o.pkgID, "name": m + "-pkg", "description": m, "category": m + "-cat", "latest_version": "2-" + m, "created_at": now, "updated_at": now})
		r.insert("repositories", map[string]any{"id": o.repoID, "name": m + "-repo", "url": "https://" + private + ":x@repo.example/" + m, "distribution": "noble", "components": "main",
			"repo_type": "deb", "is_active": true, "is_secure": true, "description": private, "created_at": now, "updated_at": now})
		r.insert("vuln_cves", map[string]any{"id": strings.ToUpper(o.cve), "severity": "high", "summary": m, "doc": json, "fetched_at": now, "full_doc": json, "cvss": 7.5})
	}
	r.insert("host_repositories", map[string]any{"id": uuid.NewString(), "host_id": id, "repository_id": o.repoID, "is_enabled": true, "last_checked": now})
	for _, p := range []string{o.pkgID, w.common} {
		r.insert("host_packages", map[string]any{"id": uuid.NewString(), "host_id": id, "package_id": p, "current_version": "1-" + m, "available_version": "2-" + m, "needs_update": p == o.pkgID || w.seq%2 == 1,
			"is_security_update": p == o.pkgID, "last_checked": now, "source_repository_id": o.repoID, "category": m + "-hpcat", "wua_guid": m, "wua_kb": m, "homepage": m, "deprecated": true})
	}
	by := w.staffID
	if len(o.runs) == 0 && o.userID != "" {
		by = o.userID
	}
	for i, status := range []string{"completed", "failed", "running", "pending_approval"} {
		run := uuid.NewString()
		o.runs = append(o.runs, run)
		at := now.Add(-time.Duration(w.seq*10+i) * time.Minute)
		r.insert("patch_runs", map[string]any{"id": run, "host_id": id, "job_id": "job-" + run, "patch_type": "patch_package", "package_name": m + "-pkg", "package_names": `["` + m + `-pkg", "common-pkg"]`,
			"packages_affected": `["` + m + `-pkg"]`, "status": status, "shell_output": private, "error_message": private, "created_at": at, "updated_at": at, "started_at": at, "completed_at": at,
			"triggered_by_user_id": by, "approved_by_user_id": w.staffID, "policy_name": private, "policy_snapshot": hidden, "run_options": hidden, "declined_by_user_id": w.staffID,
			"decline_reason": private, "failure_cause": "network", "failure_evidence": private, "requested_by_user_id_snapshot": w.staffID, "requested_by_username_snapshot": staff + "-admin",
			"dry_run": false, "reboot_policy": "never"})
		r.insert("patch_run_items", map[string]any{"id": uuid.NewString(), "patch_run_id": run, "host_id": id, "kind": "winget", "identifier": m, "title": m, "status": "installed", "message": private,
			"created_at": at, "updated_at": at})
	}
	r.insert("update_history", map[string]any{"id": uuid.NewString(), "host_id": id, "packages_count": 2, "security_count": 1, "total_packages": 5, "timestamp": now, "status": "success", "error_message": private})
	r.insert("host_vulnerabilities", map[string]any{"host_id": id, "cve_id": strings.ToUpper(o.cve), "package_name": m + "-pkg", "source_package": m, "installed_version": "1", "source": "osv",
		"status": "fixable", "exposed": true, "first_seen": now, "last_seen": now})
	for _, kind := range []string{"firewall", "port", "unmanaged"} {
		r.insert("host_security_findings", map[string]any{"host_id": id, "kind": kind, "ref": m, "severity": "high", "title": m, "detail": m, "data": `{"user": "` + private + `", "port": 1}`, "first_seen": now, "last_seen": now})
	}
	r.insert("host_security_findings", map[string]any{"host_id": id, "kind": "user", "ref": private, "severity": "high", "title": private, "detail": private, "first_seen": now, "last_seen": now})
	r.insert("vuln_host_state", map[string]any{"host_id": id, "risk": 5, "cves": 1, "high": 1, "firewall_backend": m, "kernel_running": m, "last_scan_at": now, "matched_at": now, "findings": 4})
	r.insert("vuln_inventories", map[string]any{"host_id": id, "collected_at": now, "agent_version": "2.2.0", "inventory": `{"schema": 1, "os": {"id": "` + m + `"}, "kernel": {"running": "` + m + `"},
		"listening": [{"proto": "tcp", "port": 22, "process": "` + m + `"}], "firewall": {"backend": "ufw", "active": true, "rules": [{"raw": "` + private + `"}]}, "users": [{"name": "` + private + `"}],
		"collector_errors": [{"collector": "x", "error": "` + private + `"}], "unmanaged": [{"path": "/x", "user": "` + private + `"}]}`})
	r.insert("vuln_scan_requests", map[string]any{"host_id": id, "day": now, "count": 1})
	r.insert("vuln_risk_history", map[string]any{"day": now, "host_id": id, "risk": float64(10 * w.seq), "critical": 1, "high": w.seq})
}

func (w *world) stats(r *rig) {
	r.insert("system_statistics", map[string]any{"id": uuid.NewString(), "unique_packages_count": 777, "unique_security_count": 77, "total_packages": 7777, "total_hosts": 77, "hosts_needing_updates": 7,
		"timestamp": time.Now().UTC()})
	r.exec("REFRESH MATERIALIZED VIEW mv_package_stats")
}

// seedAll gives r two clients, a host in the groups of both, and a host in no mapped group.
func seedAll(r *rig) (w *world, shared, unmapped *owner) {
	w = newWorld(r)
	r.alpha = w.client(r, "alphamark")
	w.host(r, r.alpha, r.alpha.groupID, w.straySide)
	w.host(r, r.alpha, r.alpha.groupID)
	shared, unmapped = seedOthers(r, w)
	w.stats(r)
	return w, shared, unmapped
}

func seedOthers(r *rig, w *world) (shared, unmapped *owner) {
	r.beta = w.client(r, "betamark")
	w.host(r, r.beta, r.beta.groupID)
	w.host(r, r.beta, r.beta.groupID)
	shared = &owner{mark: "sharedmark"}
	w.host(r, shared, r.alpha.groupID, r.beta.groupID)
	shared.groupID = r.beta.groupID
	unmapped = &owner{mark: "unmappedmark"}
	w.group(r, unmapped)
	w.host(r, unmapped, unmapped.groupID)
	r.exec(`UPDATE packages SET latest_version = '2-betamark', description = 'betamark', category = 'betamark', created_at = '2025-01-02' WHERE id = $1`, w.common)
	return shared, unmapped
}
