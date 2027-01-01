package msp_test

import (
	"regexp"
	"testing"
)

func TestAClientSeesNoMarksOfAnotherClientsHosts(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`UPDATE vuln_scans SET status = 'completed', error = NULL, items_unanswered = 0`)
	marks := regexp.MustCompile(`"(counts_incomplete|service_total|not_checked|last_scan_incomplete|results_incomplete|results_from|hosts_from_earlier_scan|hosts_incomplete|hosts_not_checked|hosts_scanned|items_cut|version_changed|cut_moved|cut_lists)":[^,}]*`)
	see := func() map[string][]string {
		out := map[string][]string{}
		for _, p := range []string{"summary", "packages", "cves", "hosts"} {
			out[p] = marks.FindAllString(r.do(r.login(r.alpha.userName), "GET", "/api/v1/vulnerabilities/"+p, "").Body.String(), -1)
		}
		return out
	}
	before := see()
	if len(before["summary"]) < 4 || len(before["hosts"]) < 7 {
		t.Fatalf("the pages show too few marks: %v", before)
	}
	for name, scan := range map[string][2]string{
		"cut lists":    {"completed", "cve_list_cut 2; cve_cut_lists linux=200/5845,alphamark-pkg=200/4774; cve_cut_moved alphamark-pkg"},
		"no data":      {"partial", "cve_no_data 9"},
		"kept results": {"partial", "cve_no_data 9; cve_results_kept"},
		"a failure":    {"failed", "scan_failed unreachable"},
		"the limit":    {"failed", "cve_limit_reached 2027-02-01T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			r.exec(`DELETE FROM vuln_scans WHERE id LIKE 'other-%'`)
			r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error)
				SELECT 'other-' || id, id, 'agent', $2, NOW() + INTERVAL '1 minute', NOW() + INTERVAL '1 minute', 10, $3 FROM hosts WHERE NOT id = ANY($1)`, r.alpha.hosts, scan[0], scan[1])
			after := see()
			for p := range before {
				if len(before[p]) != len(after[p]) {
					t.Errorf("%s differs", p)
					continue
				}
				for i := range before[p] {
					if before[p][i] != after[p][i] {
						t.Errorf("%s: %s became %s because of another client's host", p, before[p][i], after[p][i])
					}
				}
			}
		})
	}
}
