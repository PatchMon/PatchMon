package vuln

import "testing"

func TestAFirstScanCutShortByTheLimitCountsWhenMostOfItWasAnswered(t *testing.T) {
	for unanswered, checked := range map[int]bool{4: true, 5: true, 6: false, 10: false} {
		r := newFixRig(t)
		r.host("h", &Inventory{})
		r.exec(`UPDATE vuln_host_state SET cves = 0, no_fix = 0, matched_at = NOW() - INTERVAL '1 minute'`)
		r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, items_unanswered, error)
			VALUES ('s', 'h', 'agent', 'partial', NOW() - INTERVAL '1 minute', NOW(), 10, $1, $2)`, unanswered, limitMark+" "+limitReset)
		var page struct {
			Host struct {
				NotChecked bool           `json:"not_checked"`
				Incomplete bool           `json:"last_scan_incomplete"`
				Limit      map[string]any `json:"cve_limit"`
			}
		}
		getJSON(t, r.pages, "/hosts/h", &page)
		if page.Host.NotChecked == checked || !page.Host.Incomplete || page.Host.Limit == nil {
			t.Errorf("%d of 10 unanswered: %+v, want checked %v", unanswered, page.Host, checked)
		}
		var api, sum struct {
			Scanned int            `json:"hosts_scanned"`
			Totals  map[string]int `json:"totals"`
		}
		getJSON(t, r.pages, "/api/summary", &api)
		getJSON(t, r.pages, "/summary", &sum)
		if want := map[bool]int{true: 1}[checked]; api.Scanned != want || sum.Totals["hosts_scanned"] != want {
			t.Errorf("%d of 10 unanswered: the API counts %d scanned hosts, the page %d, want %d", unanswered, api.Scanned, sum.Totals["hosts_scanned"], want)
		}
	}
}
