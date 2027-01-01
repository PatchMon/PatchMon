package vuln

import (
	"cmp"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

// answers reads one field set per row of a list, by the row's key.
func answers(t *testing.T, r *fixRig, path, list, key string, fields map[string]string) map[string]map[string]any {
	t.Helper()
	var out map[string]any
	getJSON(t, r.pages, path, &out)
	rows, ok := out[list].([]any)
	if !ok {
		t.Fatalf("%s has no %s: %v", path, list, out)
	}
	by := map[string]map[string]any{}
	for _, row := range rows {
		m, got := row.(map[string]any), map[string]any{}
		for name, field := range fields {
			v, has := m[field]
			if !has {
				t.Fatalf("%s has no %s", path, field)
			}
			got[name] = v
		}
		by[m[key].(string)] = got
	}
	return by
}

func sameRows(t *testing.T, what string, page, api map[string]map[string]any) {
	t.Helper()
	if len(page) == 0 || len(page) != len(api) {
		t.Fatalf("%s: the page has %d, the API %d", what, len(page), len(api))
	}
	for id, want := range page {
		if !reflect.DeepEqual(api[id], want) {
			t.Errorf("%s %s: the API says %v, the page %v", what, id, api[id], want)
		}
	}
}

func TestPagesAndTheCredentialAPISayTheSame(t *testing.T) {
	r := newFixRig(t)
	a, api := &api{d: server.ModuleDeps{DB: r.d}}, chi.NewRouter()
	api.Mount("/", r.pages)
	api.Get("/scans", a.listScans)
	api.Get("/api/hosts", a.scopedHosts)
	api.Get("/api/packages", a.scopedPackages)
	api.Get("/api/scans", a.scopedScans)
	api.Get("/api/cves/{cveId}/hosts", a.scopedCVEHosts)
	r.pages = api

	scan := func(host, age, status string, unanswered int, note string) {
		r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, items_unanswered, error)
			VALUES ($1 || $2, $1, 'agent', $3, NOW() - $2::interval, NOW() - $2::interval, 10, $4, NULLIF($5, ''))`, host, age, status, unanswered, note)
	}
	seed := func(host, status, pkg string, held bool) {
		r.host(host, &Inventory{Packages: []Package{{Name: pkg, Version: "1", PURL: "pkg:rpm/rocky/" + pkg + "@1", Held: held}}})
		r.exec(`UPDATE vuln_host_state SET cves = 0, no_fix = 0, matched_at = NOW() - INTERVAL '1 hour' WHERE host_id = $1`, host)
		if status == "" {
			return
		}
		cve := "CVE-2026-" + strings.ToUpper(host)
		r.cve(cve, "critical")
		r.row(host, cve, pkg, pkg, "1", "2", "package", status)
		r.exec(`UPDATE vuln_host_state SET cves = 1, critical = 1, risk = 9.5, fixable = $2::int, reboot = $3::int WHERE host_id = $1`,
			host, map[bool]int{true: 1}[status == statusFixable], map[bool]int{true: 1}[status == statusRebootRequired])
	}
	seed("fixed", statusFixable, "curl", false)
	scan("fixed", "1 hour", "completed", 0, "")
	seed("restart", statusRebootRequired, "glibc", false)
	scan("restart", "1 hour", "completed", 0, "")
	seed("held", statusNotOffered, "openssh", true)
	scan("held", "1 hour", "completed", 0, "")
	seed("unchecked", "", "zlib", false)
	scan("unchecked", "1 hour", "partial", 10, noDataMark+" 10")
	scan("unchecked", "3 days", "completed", 0, "")
	seed("cut", statusNoFix, "linux", false)
	scan("cut", "1 hour", "partial", 0, listCutMark+" 1; "+cutListsMark+" linux=1/5845")
	seed("limit", "", "gawk", false)
	scan("limit", "1 hour", "completed", 0, "")
	scan("limit", "1 minute", "failed", 0, limitMark)

	counts := map[string]string{"cves": "cves", "critical": "critical", "fixable": "fixable", "unconfirmed": "unconfirmed"}
	with := func(more map[string]string) map[string]string {
		out := maps.Clone(counts)
		maps.Copy(out, more)
		return out
	}
	state := with(map[string]string{"scanned": "scanned", "not_checked": "not_checked", "incomplete": "last_scan_incomplete", "lower limit": "counts_incomplete", "risk": "risk", "no_fix": "no_fix", "reboot": "reboot_pending", "cut": "cut_lists", "since": "not_checked_since"})
	page, answer := answers(t, r, "/hosts", "items", "host_id", state), answers(t, r, "/api/hosts", "hosts", "host_id", state)
	for _, h := range page {
		h["scanned"] = h["scanned"] == true && h["not_checked"] == false
	}
	sameRows(t, "host", page, answer)
	for host, want := range map[string][3]bool{"fixed": {true, false, false}, "unchecked": {false, true, true}, "cut": {true, false, false}, "limit": {true, false, true}} {
		h := page[host]
		if got := [3]bool{h["scanned"].(bool), h["not_checked"].(bool), h["incomplete"].(bool)}; got != want {
			t.Errorf("%s: scanned, not checked, incomplete %v, want %v", host, got, want)
		}
	}
	if answer["unchecked"]["since"] == nil || answer["fixed"]["since"] != nil {
		t.Errorf("not checked since: %v and %v", answer["unchecked"]["since"], answer["fixed"]["since"])
	}
	if lists, _ := answer["cut"]["cut"].([]any); len(lists) != 1 || !reflect.DeepEqual(lists[0], map[string]any{"package": "linux", "listed": 1.0, "total": 5845.0}) {
		t.Errorf("cut lists %v", answer["cut"]["cut"])
	}
	for filter, n := range map[string]int{"true": 5, "false": 1} {
		if got := answers(t, r, "/api/hosts?scanned="+filter, "hosts", "host_id", nil); len(got) != n {
			t.Errorf("scanned=%s lists %v", filter, got)
		}
	}

	ofPackage := with(map[string]string{"lower limit": "counts_incomplete"})
	packages := answers(t, r, "/packages", "items", "name", ofPackage)
	sameRows(t, "package", packages, answers(t, r, "/api/packages", "packages", "name", ofPackage))
	for name, p := range packages {
		if p["lower limit"] != (name == "linux") {
			t.Errorf("%s: %v", name, p)
		}
	}
	for host, h := range page {
		if h["lower limit"] != (host == "cut" || host == "unchecked") {
			t.Errorf("%s: %v", host, h)
		}
	}
	if packages["curl"]["fixable"] != 1.0 || packages["glibc"]["fixable"] != 0.0 {
		t.Errorf("fixable: %v", packages)
	}
	sameRows(t, "CVE", answers(t, r, "/cves", "items", "id", map[string]string{"fix_state": "fix_state"}), answers(t, r, "/api/cves", "cves", "id", map[string]string{"fix_state": "fix_state"}))
	for state, want := range map[string]string{FixAvailable: "CVE-2026-FIXED", FixRestartRequired: "CVE-2026-RESTART", FixNotInRepositories: "CVE-2026-HELD", FixNone: "CVE-2026-CUT"} {
		if got := answers(t, r, "/api/cves?fix_state="+state, "cves", "id", nil); len(got) != 1 || got[want] == nil {
			t.Errorf("fix_state=%s lists %v, want %s", state, got, want)
		}
		if got := answers(t, r, "/api/cves/"+want+"/hosts?fix_state="+state+"&confirmed=true", "hosts", "host_id", nil); len(got) != 1 {
			t.Errorf("hosts of %s with fix_state=%s: %v", want, state, got)
		}
	}
	if got := answers(t, r, "/api/cves?confirmed=false", "cves", "id", nil); len(got) != 0 {
		t.Errorf("confirmed=false lists %v", got)
	}

	status := map[string]string{"status": "status"}
	scans := answers(t, r, "/scans", "items", "id", status)
	sameRows(t, "scan", scans, answers(t, r, "/api/scans", "scans", "id", status))
	for s := range map[string]bool{"completed": true, "partial": true, "failed": true} {
		sameRows(t, s+" scan", answers(t, r, "/scans?status="+s, "items", "id", status), answers(t, r, "/api/scans?status="+s, "scans", "id", status))
	}

	var pages struct {
		Totals     map[string]any
		Fixability map[string]any
		Incomplete any              `json:"counts_incomplete"`
		Hosts      []map[string]any `json:"severity_by_host"`
		Top        []map[string]any `json:"top_packages"`
	}
	var all map[string]any
	getJSON(t, r.pages, "/summary", &pages)
	getJSON(t, r.pages, "/api/summary", &all)
	pages.Totals["reboot_required"] = pages.Fixability["reboot"]
	for name, onPage := range map[string]string{"cves": "", "critical": "", "fixable": "", "not_offered": "", "fix_unknown": "", "no_fix": "", "reboot_required": "", "unconfirmed": "", "hosts_total": "", "hosts_scanned": "", "hosts_not_checked": "", "hosts_incomplete": "", "hosts_reboot_pending": "reboot_pending"} {
		want := pages.Totals[cmp.Or(onPage, name)]
		if all[name] != want || want == nil {
			t.Errorf("%s: the API says %v, the page %v", name, all[name], want)
		}
	}
	if pages.Totals["hosts_scanned"] != 5.0 || pages.Totals["hosts_not_checked"] != 1.0 {
		t.Errorf("totals %v", pages.Totals)
	}

	if pages.Incomplete != true || all["counts_incomplete"] != true {
		t.Errorf("counts_incomplete: the page says %v, the API %v", pages.Incomplete, all["counts_incomplete"])
	}
	for _, h := range pages.Hosts {
		if h["counts_incomplete"] != (h["host_id"] == "cut") {
			t.Errorf("host of the dashboard: %v", h)
		}
	}
	for _, p := range pages.Top {
		if want := map[bool]float64{true: 5845}[p["name"] == "linux"]; p["service_total"] != want || p["counts_incomplete"] != (want > 0) {
			t.Errorf("package of the dashboard: %v", p)
		}
	}

	for host, note := range map[string]any{"held": "Held on this host.", "fixed": nil} {
		var cve struct{ Affected []map[string]any }
		getJSON(t, r.pages, "/cves/CVE-2026-"+strings.ToUpper(host), &cve)
		if len(cve.Affected) != 1 || cve.Affected[0]["fix_note"] != note {
			t.Errorf("the panel says %v about %s, want %v", cve.Affected, host, note)
		}
	}
}
