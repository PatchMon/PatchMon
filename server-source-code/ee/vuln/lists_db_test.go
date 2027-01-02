package vuln

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const seedVulnList = `INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source_package, installed_version, candidate_version, source, status, exposed) VALUES
	('a', 'CVE-1', 'libx', 'x', '1', '1.9', 'package', 'fixable', FALSE), ('b', 'CVE-1', 'libx', 'x', '1', NULL, 'package', 'no_fix', FALSE), ('c', 'CVE-1', 'libx', 'x', '1', NULL, 'package', 'no_fix', FALSE),
	('a', 'CVE-2', 'ab', '', '1', NULL, 'package', 'no_fix', TRUE), ('b', 'CVE-2', 'ab', '', '1', NULL, 'package', 'no_fix', FALSE),
	('a', 'CVE-3', 'libx', 'x', '1', '1.9', 'package', 'fixable', FALSE), ('a', 'CVE-3', 'x-utils', 'x', '1', '1.9', 'package', 'fixable', FALSE)`

func TestCVEsSortFilterAndPage(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, seedVulnList,
		`INSERT INTO vuln_cves (id, severity, cvss, epss, kev, has_exploit, doc) VALUES ('CVE-1', 'low', 2, 0.9, FALSE, TRUE, '{}'), ('CVE-2', 'high', 8, NULL, FALSE, FALSE, '{}'), ('CVE-3', 'critical', 9, 0.1, FALSE, TRUE, '{}')`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'Group', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'b', 'g')`)
	for query, want := range map[string]string{
		"":                                "CVE-3 CVE-2 CVE-1",
		"sort=unknown":                    "CVE-3 CVE-2 CVE-1",
		"sort=cve&order=asc":              "CVE-1 CVE-2 CVE-3",
		"sort=cvss&order=asc":             "CVE-1 CVE-2 CVE-3",
		"sort=epss&order=asc":             "CVE-3 CVE-1 CVE-2",
		"sort=epss":                       "CVE-1 CVE-3 CVE-2",
		"sort=hosts":                      "CVE-1 CVE-2 CVE-3",
		"sort=hosts&group_id=g":           "CVE-2 CVE-1",
		"sort=package&order=asc":          "CVE-2 CVE-3 CVE-1",
		"sort=severity&order=asc":         "CVE-1 CVE-2 CVE-3",
		"sort=fix&order=asc":              "CVE-2 CVE-3 CVE-1",
		"exploit=true":                    "CVE-3 CVE-1",
		"exposed=true":                    "CVE-2",
		"exposed=true&host_id=b":          "",
		"package=x":                       "CVE-3 CVE-1",
		"package=libx":                    "",
		"ids=CVE-1,CVE-2":                 "CVE-2 CVE-1",
		"group_id=g":                      "CVE-2 CVE-1",
		"group_id=none":                   "",
		"ids=%00":                         "",
		"sort=hosts&page=2&page_size=2":   "CVE-3",
		"sort=published&page_size=2":      "CVE-3 CVE-2",
		"severity=high,low&sort=severity": "CVE-2 CVE-1",
	} {
		var out struct {
			Items []struct {
				ID    string
				Hosts []hostRef
			}
			Total int
		}
		getJSON(t, pages, "/cves?"+query, &out)
		var got []string
		for _, c := range out.Items {
			got = append(got, c.ID)
			if strings.Contains(query, "group_id=g") && (len(c.Hosts) != 1 || c.Hosts[0].ID != "b") {
				t.Errorf("%s: %s has hosts %v, want only b", query, c.ID, c.Hosts)
			}
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
		if !strings.Contains(query, "page") && out.Total != len(got) {
			t.Errorf("%q: total %d, want %d", query, out.Total, len(got))
		}
	}
}

func TestPagesOfEqualCVEsDoNotOverlap(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, `INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) SELECT 'a', 'CVE-' || n, 'p', 'package', 'fixable' FROM generate_series(1, 300) n`)
	for sort := range cveSorts {
		seen := map[string]bool{}
		for page := 1; page <= 30; page++ {
			var out struct{ Items []struct{ ID string } }
			getJSON(t, pages, fmt.Sprintf("/cves?sort=%s&page_size=10&page=%d", sort, page), &out)
			for _, c := range out.Items {
				seen[c.ID] = true
			}
		}
		if len(seen) != 300 {
			t.Errorf("sort %s: %d different CVEs, want 300", sort, len(seen))
		}
	}
}

func TestInstallsNameThePackagesOfEachHost(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, seedVulnList)
	for query, want := range map[string][]string{
		"?name=x":               {"alpha x libx 1 1.9 fixable 2", "alpha x x-utils 1 1.9 fixable 1", "beta x libx 1  no_fix 1", "Gamma prod x libx 1  no_fix 1"},
		"?name=ab&name=nothing": {"alpha ab ab 1  no_fix 1", "beta ab ab 1  no_fix 1"},
	} {
		var out struct{ Items []install }
		getJSON(t, pages, "/installs"+query, &out)
		var got []string
		for _, i := range out.Items {
			candidate := ""
			if i.Candidate != nil {
				candidate = *i.Candidate
			}
			got = append(got, fmt.Sprintf("%s %s %s %s %s %s %d", i.Hostname, i.Name, i.Package, i.Installed, candidate, i.Status, i.CVEs))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", query, got, want)
		}
	}
	for query, want := range map[string]int{"": 400, "?name=%00": 400, "?" + strings.Repeat("name=x&", 100): 200, "?" + strings.Repeat("name=x&", 101): 400} {
		rec := httptest.NewRecorder()
		pages.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/installs"+query, nil))
		if rec.Code != want {
			t.Errorf("%d names: %d, want %d", strings.Count(query, "name="), rec.Code, want)
		}
	}
}

func TestScansSortFilterAndPage(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'Group', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'b', 'g')`,
		`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, cves_found) VALUES
			('1', 'a', 'agent', 'completed', '2026-01-01 10:00Z', '2026-01-01 10:05Z', 9), ('2', 'b', 'manual', 'failed', '2026-01-02 10:00Z', '2026-01-02 10:01Z', 0),
			('3', 'c', 'agent', 'partial', '2026-01-03 10:00Z', NULL, 4), ('4', 'c', 'agent', 'completed', '2026-01-03 10:00Z', '2026-01-03 10:02Z', 4)`)
	for query, want := range map[string]string{
		"":                               "3 4 2 1",
		"sort=unknown":                   "3 4 2 1",
		"sort=started&order=asc":         "1 2 3 4",
		"sort=host&order=asc":            "1 2 3 4",
		"sort=duration":                  "1 4 2 3",
		"sort=cves":                      "1 3 4 2",
		"status=failed,partial":          "3 2",
		"trigger=manual":                 "2",
		"search=GAMMA":                   "3 4",
		"group_id=g":                     "2",
		"host_id=a":                      "1",
		"search=%00":                     "",
		"page=2&page_size=3":             "1",
		"sort=cves&page=2&page_size=2":   "4 2",
		"status=completed&search=nobody": "",
	} {
		var out struct {
			Items []struct{ ID string }
			Total int
		}
		getJSON(t, pages, "/scans?"+query, &out)
		var got []string
		for _, s := range out.Items {
			got = append(got, s.ID)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %q, want %q", query, got, want)
		}
		if strings.Contains(query, "page") && out.Total != 4 || !strings.Contains(query, "page") && out.Total != len(got) {
			t.Errorf("%q: total %d for %q", query, out.Total, got)
		}
	}
}

func TestAPageFarBehindTheLastIsEmpty(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, seedVulnList, `INSERT INTO vuln_scans (id, host_id, trigger, status, started_at) VALUES ('1', 'a', 'agent', 'completed', NOW())`)
	for path, total := range map[string]int{"/cves": 3, "/scans": 1} {
		for _, page := range []string{"50", "9223372036854775807"} {
			var out struct {
				Items []any
				Total int
			}
			if getJSON(t, pages, path+"?page_size=500&page="+page, &out); len(out.Items) != 0 || out.Total != total {
				t.Errorf("%s page %s: %d rows of %d, want 0 of %d", path, page, len(out.Items), out.Total, total)
			}
		}
	}
}

func TestActionsAndACVEKeepToTheHostsAskedFor(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, seedVulnList,
		`INSERT INTO vuln_cves (id, severity, doc) VALUES ('CVE-1', 'critical', '{}'), ('CVE-2', 'high', '{}'), ('CVE-3', 'low', '{}')`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'Group', NOW()), ('empty', 'Empty', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'b', 'g'), ('n', 'c', 'g')`,
		`INSERT INTO vuln_host_state (host_id, reboot_required, matched_at) VALUES ('a', TRUE, NOW()), ('b', TRUE, NOW())`,
		`INSERT INTO host_security_findings (host_id, kind, ref, severity, title) VALUES ('a', 'firewall', 'inactive', 'high', 'Off'), ('c', 'firewall', 'inactive', 'high', 'Off')`)
	for query, want := range map[string]string{
		"":                      "enable_firewall:inactive 0 [a c], mitigate_no_fix:ab 1 [a b], mitigate_no_fix:x 1 [b c], reboot 0 [a b], upgrade_package:x 2 [a]",
		"?host_id=a":            "enable_firewall:inactive 0 [a], mitigate_no_fix:ab 1 [a], reboot 0 [a], upgrade_package:x 2 [a]",
		"?group_id=g":           "enable_firewall:inactive 0 [c], mitigate_no_fix:ab 1 [b], mitigate_no_fix:x 1 [b c], reboot 0 [b]",
		"?group_id=g&host_id=c": "enable_firewall:inactive 0 [c], mitigate_no_fix:x 1 [c]",
		"?group_id=empty":       "",
		"?host_id=none":         "",
	} {
		var out struct{ Items []action }
		getJSON(t, pages, "/actions"+query, &out)
		var got []string
		for _, a := range out.Items {
			var ids []string
			for _, h := range a.Hosts {
				ids = append(ids, h.ID)
			}
			slices.Sort(ids)
			got = append(got, fmt.Sprintf("%s %d %v", a.ID, a.Impact.CVEs, ids))
		}
		slices.Sort(got)
		if strings.Join(got, ", ") != want {
			t.Errorf("%q: %s, want %s", query, strings.Join(got, ", "), want)
		}
	}
	for query, want := range map[string]string{"": "3 3 1 [a b c]", "?host_id=a": "1 1 1 [a]", "?group_id=g": "2 2 0 [b c]", "?group_id=empty": "0 0 0 []"} {
		var out struct {
			Affected []struct {
				Host string `json:"host_id"`
			}
			Total, Hosts int
			Fixable      int `json:"fixable_hosts"`
		}
		getJSON(t, pages, "/cves/CVE-1"+query, &out)
		ids := []string{}
		for _, a := range out.Affected {
			ids = append(ids, a.Host)
		}
		slices.Sort(ids)
		if got := fmt.Sprintf("%d %d %d %v", out.Total, out.Hosts, out.Fixable, ids); got != want {
			t.Errorf("CVE-1%s: %s, want %s", query, got, want)
		}
	}
}

func TestOnlyPackagesThatAPackageManagerUpdatesCanBePatched(t *testing.T) {
	pages := vulnPages(t, seedVulnHosts, `INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) VALUES
		('a', 'CVE-1', 'deb', 'package', 'fixable'), ('a', 'CVE-1', 'app', 'application', 'fixable'), ('a', 'CVE-1', 'later', 'package', 'reboot_required')`)
	var out struct{ Items []packageAgg }
	getJSON(t, pages, "/packages", &out)
	for _, p := range out.Items {
		if p.CanPatch != (p.Name == "deb") {
			t.Errorf("%s can be patched: %v", p.Name, p.CanPatch)
		}
	}
	if len(out.Items) != 3 {
		t.Errorf("%d packages, want 3", len(out.Items))
	}
}

func TestScansAreFilteredByTheStatusTheyShow(t *testing.T) {
	const scan = `INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, items_total, items_unanswered, error) VALUES ('`
	notes := map[string]string{
		"cut":      "10, 5, 'cve_list_cut 3'",
		"cut list": "10, 0, 'cve_list_cut 1; cve_cut_lists linux=200/5845,a%3Bb=200/0'",
		"old cut":  "10, 0, '3 items had more than 200 CVEs and list only the newest 200; cve_system debian:13'",
		"gap":      "10, 0, 'cve_source_gap nvd,osv; cve_list_cut 1; cve_results_kept'",
		"no cut":   "10, 0, 'cve_list_cut 0'",
		"silent":   "10, 6, 'cve_list_cut 3'",
		"no data":  "10, 0, 'cve_no_data 4; cve_list_cut 3'",
		"unknown":  "10, 0, 'cve_list_cut 3; cve_unrecognised 2'",
		"limit":    "10, 0, '" + limitMark + "; cve_list_cut 3'",
		"text":     "10, 0, 'cve_list_cut 3; something else'",
		"no notes": "10, 0, NULL",
	}
	seed := []string{seedVulnHosts}
	for id, n := range notes {
		seed = append(seed, scan+id+`', 'a', 'agent', 'partial', NOW(), `+n+`)`)
	}
	pages := vulnPages(t, seed...)
	shown := func(query string) map[string]string {
		var out struct{ Items []struct{ ID, Status string } }
		getJSON(t, pages, "/scans?page_size=100"+query, &out)
		by := map[string]string{}
		for _, s := range out.Items {
			by[s.ID] = s.Status
		}
		return by
	}
	all, completed := shown(""), shown("&status=completed")
	if len(all) != len(notes) || len(completed) != 4 {
		t.Errorf("%d scans, %v completed", len(all), completed)
	}
	for id, status := range all {
		if _, listed := completed[id]; listed != (status == "completed") {
			t.Errorf("%s shows %s, listed as completed: %v", id, status, listed)
		}
	}
	if n := len(shown("&status=partial")); n != len(notes)-4 {
		t.Errorf("%d partial scans", n)
	}
}
