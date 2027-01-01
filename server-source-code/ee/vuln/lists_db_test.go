package vuln

import (
	"fmt"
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
		"?name=%00":             nil,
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
	var all struct{ Items []install }
	if getJSON(t, pages, "/installs", &all); len(all.Items) != 6 {
		t.Errorf("%d installs in all, want 6", len(all.Items))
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
