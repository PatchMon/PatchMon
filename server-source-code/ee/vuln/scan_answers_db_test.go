package vuln

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func (r *dayRig) scoped(path string) map[string]any {
	r.t.Helper()
	mux := chi.NewRouter()
	mux.Get("/s/summary", r.a.scopedSummary)
	mux.Get("/s/hosts", r.a.scopedHosts)
	mux.Get("/s/packages", r.a.scopedPackages)
	mux.Get("/s/scans", r.a.scopedScans)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil).WithContext(hostctx.WithDB(r.t.Context(), r.d)))
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 {
		r.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	return out
}

func first(m map[string]any, list string) map[string]any { return m[list].([]any)[0].(map[string]any) }

func TestPatchingAHostWithKeptResultsAtTheMonthlyLimit(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = hitsOf("critical")
	r.run("h")
	r.aged(2)
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, error) VALUES ('lim', 'h', 'agent', 'failed', NOW(), NOW(), '` + limitMark + " " + limitReset + `')`)
	if err := settle(t.Context(), r.d, "h"); err != nil {
		t.Fatal(err)
	}
	pages := &fixRig{t: t, d: r.d}
	pages.report("h", "1 hour", [3]string{"p0", "2.0", ""}, [3]string{"p1", "2.0", ""}, [3]string{"p2", "2.0", ""})
	if err := restateHost(t.Context(), r.d, "h"); err != nil {
		t.Fatal(err)
	}
	if h := r.page("h")["host"].(map[string]any); h["not_checked"] != false || h["cves"] != 0.0 {
		t.Errorf("patched host: not_checked %v, cves %v", h["not_checked"], h["cves"])
	}
	if s := r.read("/summary")["totals"].(map[string]any); s["hosts_scanned"] != 1.0 {
		t.Errorf("hosts_scanned %v, want 1", s["hosts_scanned"])
	}
	if n := r.count(`SELECT count(*) FROM vuln_risk_history WHERE day = CURRENT_DATE AND critical > 0`); n != 0 {
		t.Error("today's trend keeps the risk from before the patch")
	}
}

func TestTheCredentialAPICountsAnUncheckedHostLikeThePage(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = noDataFor
	r.run("h")
	page := r.read("/summary")["totals"].(map[string]any)
	if got := r.scoped("/s/summary"); got["hosts_scanned"] != page["hosts_scanned"] {
		t.Errorf("hosts_scanned: API %v, page %v", got["hosts_scanned"], page["hosts_scanned"])
	}
	if h := first(r.scoped("/s/hosts"), "hosts"); h["scanned"] != false {
		t.Errorf("a host that was not checked is scanned: %v", h["scanned"])
	}
	r.exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) VALUES ('h', 'CVE-1', 'later', 'package', 'reboot_required')`)
	if a, p := first(r.scoped("/s/packages"), "packages"), first(r.read("/packages"), "items"); a["fixable"] != p["fixable"] {
		t.Errorf("fixable: API %v, page %v", a["fixable"], p["fixable"])
	}
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error) VALUES ('x', 'h', 'agent', 'partial', NOW() + INTERVAL '1 minute', NOW() + INTERVAL '1 minute', 10, 'cve_list_cut 3; cve_system debian:13')`)
	if a, p := first(r.scoped("/s/scans"), "scans"), first(r.read("/scans"), "items"); a["status"] != p["status"] {
		t.Errorf("scan status: API %v, page %v", a["status"], p["status"])
	}
}
