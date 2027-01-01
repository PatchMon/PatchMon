package vuln

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
)

func TestCountsStayALowerLimitThroughAKernelUpdate(t *testing.T) {
	r, k := newKernelRig(t), debianTrixie
	a, pages := &api{d: server.ModuleDeps{DB: r.dayRig.d}}, chi.NewRouter()
	pages.Mount("/", r.pages)
	pages.Get("/api/hosts", a.scopedHosts)
	pages.Get("/api/packages", a.scopedPackages)
	r.pages = pages
	lowerLimit := func(when string, want bool) {
		t.Helper()
		for path, at := range map[string]func(map[string]any) any{
			"/summary":      func(m map[string]any) any { return m["counts_incomplete"] },
			"/api/summary":  func(m map[string]any) any { return m["counts_incomplete"] },
			"/hosts/h":      func(m map[string]any) any { return m["host"].(map[string]any)["counts_incomplete"] },
			"/hosts":        func(m map[string]any) any { return first(m, "items")["counts_incomplete"] },
			"/api/hosts":    func(m map[string]any) any { return first(m, "hosts")["counts_incomplete"] },
			"/packages":     func(m map[string]any) any { return first(m, "items")["counts_incomplete"] },
			"/api/packages": func(m map[string]any) any { return first(m, "packages")["counts_incomplete"] },
		} {
			var out map[string]any
			getJSON(t, r.pages, path, &out)
			if got := at(out); got != want {
				t.Errorf("%s, %s: counts_incomplete %v, want %v", when, path, got, want)
			}
		}
	}
	cut := serviceList{fixed: map[string]string{}, total: 4774}
	for i := range 20 {
		cut.fixed[fmt.Sprintf("CVE-2026-%d", 1000+i)] = "6.12.120-1"
	}
	cut.fixed["CVE-2026-2000"] = "6.12.130-1"
	r.lists[k.asked(k.images[0])] = cut
	r.scan(k.inventory(0, []int{0}, 2))
	lowerLimit("offered", true)
	r.reportKernels(k, "1 minute", 0, 2)
	r.restate("h")
	r.expectCounts("installed", map[string]int{statusRebootRequired: 20, statusNotOffered: 1})
	lowerLimit("installed, after the report", true)
	r.dayRig.exec(`UPDATE hosts SET kernel_version = $1, boot_time = NOW() + INTERVAL '30 seconds' WHERE id = 'h'`, k.images[2].release)
	r.restate("h")
	r.expectCounts("restarted", map[string]int{statusNotOffered: 1})
	lowerLimit("restarted, after the report", true)
	host := r.page("h")["host"].(map[string]any)
	if len(host["cut_lists"].([]any)) != 0 || fmt.Sprint(host["cut_moved"]) != "[map[kernel:true package:linux-image-"+k.images[0].release+"]]" {
		t.Errorf("after the restart: %v, moved %v", host["cut_lists"], host["cut_moved"])
	}
	r.lists[k.asked(k.images[2])] = serviceList{fixed: map[string]string{"CVE-2026-2000": "6.12.130-1"}}
	r.scan(k.inventory(2, []int{0, 2}, -1))
	lowerLimit("a full list for the new kernel", false)
}

func TestTheLowerLimitFollowsTheFilters(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("cut")
	r.addHost("clean")
	r.exec(`INSERT INTO vuln_host_state (host_id, cves, matched_at) VALUES ('cut', 1, NOW()), ('clean', 1, NOW())`)
	r.exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) VALUES ('cut','CVE-1','linux','package','fixable'), ('clean','CVE-2','curl','package','fixable')`)
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'G', NOW())`)
	r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'clean', 'g')`)
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error) VALUES ('a','cut','agent','completed',NOW(),NOW(),3,'cve_list_cut 1; cve_cut_lists linux=200/5845'), ('b','clean','agent','completed',NOW(),NOW(),3,NULL)`)
	for q, want := range map[string]bool{"": true, "host_id=clean": false, "host_id=cut": true, "group_id=g": false, "package=curl": false, "package=linux": true} {
		if got := r.read("/cves?" + q)["counts_incomplete"]; got != want {
			t.Errorf("/cves?%s: counts_incomplete %v, want %v", q, got, want)
		}
	}
}

func cutAnswer(ids ...string) func(matchItem) map[string]any {
	return func(it matchItem) map[string]any {
		vulns := []any{}
		if !strings.Contains(it.Ref, "/p0@") {
			return map[string]any{"status": "ok", "vulnerabilities": vulns}
		}
		for i, id := range ids {
			vulns = append(vulns, map[string]any{"vuln_id": id, "version_check": "range", "fixed_versions": []string{[]string{"1.5", "3.0"}[i%2]}, "summary": map[string]any{"cvss": map[string]any{"score": 9.8, "severity": "critical"}}})
		}
		return map[string]any{"status": "ok", "truncated": true, "total_vulnerabilities": 5845, "vulnerabilities": vulns}
	}
}

func TestTheLowerLimitStaysUntilTheNewVersionIsScanned(t *testing.T) {
	for name, tc := range map[string]struct {
		ids  []string
		left float64
	}{"all listed ones fixed": {[]string{"CVE-2026-000001"}, 0}, "one stays": {[]string{"CVE-2026-000001", "CVE-2026-000002"}, 1}} {
		t.Run(name, func(t *testing.T) {
			r := newDayRig(t, 9)
			r.addHost("h")
			r.answer = cutAnswer(tc.ids...)
			r.run("h")
			pages := &fixRig{t: t, d: r.d}
			report := func(versions ...string) {
				rows := [][3]string{{"p1", "1.0", ""}, {"p2", "1.0", ""}}
				for _, v := range versions {
					rows = append(rows, [3]string{"p0", v, ""})
				}
				pages.report("h", "1 hour", rows...)
				r.restateNow("h")
			}
			expect := func(when string, cves float64, plus bool, lists, moved string) {
				t.Helper()
				host, sum := r.page("h")["host"].(map[string]any), r.read("/summary")
				if host["cves"] != cves || host["counts_incomplete"] != plus || fmt.Sprint(host["cut_lists"]) != lists || fmt.Sprint(host["cut_moved"]) != moved || host["not_checked"] != false {
					t.Errorf("%s: %v CVEs, plus %v, lists %v, moved %v", when, host["cves"], host["counts_incomplete"], host["cut_lists"], host["cut_moved"])
				}
				api, apiSum := first(r.scoped("/s/hosts"), "hosts"), r.scoped("/s/summary")
				for place, got := range map[string]any{"dashboard": sum["counts_incomplete"], "hosts": first(r.read("/hosts"), "items")["counts_incomplete"], "CVEs": r.read("/cves")["counts_incomplete"],
					"CVEs of the package": r.read("/cves?package=p0")["counts_incomplete"], "API summary": apiSum["counts_incomplete"], "API hosts": api["counts_incomplete"]} {
					if got != plus {
						t.Errorf("%s, %s: plus %v, want %v", when, place, got, plus)
					}
				}
				if r.read("/cves?package=p1")["counts_incomplete"] != false {
					t.Errorf("%s: a plus for a package whose list is complete", when)
				}
				if sum["totals"].(map[string]any)["cves"] != cves || apiSum["cves"] != cves || api["cves"] != cves {
					t.Errorf("%s: the counts differ: %v, %v, %v", when, sum["totals"], apiSum["cves"], api["cves"])
				}
				if cves > 0 {
					page, scoped := first(r.read("/packages"), "items"), first(r.scoped("/s/packages"), "packages")
					total := map[bool]float64{true: 5845}[lists != "[]"]
					if page["counts_incomplete"] != plus || scoped["counts_incomplete"] != plus || page["service_total"] != total || page["version_changed"] != (moved != "[]") {
						t.Errorf("%s: package %v, API %v", when, page, scoped)
					}
				}
			}
			cut := func(listed int) string { return fmt.Sprintf("[map[listed:%d package:p0 total:5845]]", listed) }
			all := len(tc.ids)
			expect("scanned", float64(all), true, cut(all), "[]")
			report("1.0")
			expect("the same version", float64(all), true, cut(all), "[]")
			report("2.0")
			expect("updated", tc.left, true, "[]", "[map[kernel:false package:p0]]")
			report("2.1")
			expect("updated again", tc.left, true, "[]", "[map[kernel:false package:p0]]")
			report("1.0")
			expect("back to the scanned version", tc.left, true, cut(all), "[]")
			report("2.0")
			r.answer = noDataFor
			r.exec(`DELETE FROM vuln_match_cache`)
			r.run("h")
			expect("a scan without data", tc.left, true, "[]", "[map[kernel:false package:p0]]")
			report()
			expect("removed", tc.left, false, "[]", "[]")
			report("2.0")
			r.answer = nil
			r.exec(`DELETE FROM vuln_match_cache`)
			r.waited()
			r.run("h")
			expect("a full answer", 0, false, "[]", "[]")
		})
	}
}

func TestTheLowerLimitFollowsTheCVEsAndTheListsBeyondTheStoredOnes(t *testing.T) {
	r := newDayRig(t, 5)
	lists := make([]cutList, 60)
	for i := range lists {
		lists[i] = cutList{Package: fmt.Sprintf("p%d", i), Listed: 200, Total: 300, version: "1:2.0~a@b+c", key: "s@rc"}
	}
	for host, note := range map[string]string{"cut": listCutMark + " 1; " + cutListsMark + " " + writeCutLists([]cutList{{Package: "linux", Listed: 200, Total: 5845}}), "many": listCutMark + " 60; " + cutListsMark + " " + writeCutLists(lists[:maxCutLists])} {
		r.addHost(host)
		r.exec(`INSERT INTO vuln_host_state (host_id, cves, matched_at) VALUES ($1, 1, NOW())`, host)
		r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error) VALUES ($1, $1, 'agent', 'completed', NOW(), NOW(), 3, $2)`, host, note)
	}
	r.exec(`INSERT INTO host_vulnerabilities (host_id, cve_id, package_name, source, status) VALUES ('cut', 'CVE-2026-0001', 'linux', 'package', 'fixable'), ('cut', 'CVE-2026-0002', 'curl', 'package', 'fixable'), ('many', 'CVE-2026-0003', 'p7', 'package', 'fixable')`)
	for q, want := range map[string]bool{"host_id=cut&ids=CVE-2026-0001,CVE-2026-0002": true, "host_id=cut&ids=CVE-2026-0002": false, "host_id=cut&search=cve-2026-0001": false, "host_id=cut&search=linux": true,
		"host_id=cut&package=curl": false, "host_id=many&package=other": true, "host_id=many&ids=CVE-2026-0003": true, "host_id=nobody": false, "search=%00": false} {
		if got := r.read("/cves?" + q)["counts_incomplete"]; got != want {
			t.Errorf("%s: counts_incomplete %v, want %v", q, got, want)
		}
	}
	if got := readCutLists(writeCutLists(lists)); !slices.Equal(got, lists) {
		t.Errorf("read back %v", got[:1])
	}
	many := r.page("many")["host"].(map[string]any)
	if many["items_cut"] != 60.0 || len(many["cut_lists"].([]any)) != maxCutLists || many["counts_incomplete"] != true || many["results_incomplete"] != false {
		t.Errorf("host with 60 cut lists: %v, %v named", many["items_cut"], len(many["cut_lists"].([]any)))
	}
	var gone []string
	for _, l := range lists[:maxCutLists] {
		gone = append(gone, l.Package)
	}
	r.exec(`UPDATE vuln_scans SET error = error || '; `+cutRemovedMark+` ' || $1 WHERE id = 'many'`, strings.Join(gone, ","))
	many = r.page("many")["host"].(map[string]any)
	if many["items_cut"] != 10.0 || len(many["cut_lists"].([]any)) != 0 || many["counts_incomplete"] != true {
		t.Errorf("after the named ones are gone: %v", many["items_cut"])
	}
	for _, s := range r.read("/scans")["items"].([]any) {
		if scan := s.(map[string]any); scan["id"] == "many" && (scan["items_cut"] != 60.0 || len(scan["cut_lists"].([]any)) != maxCutLists || scan["status"] != "completed") {
			t.Errorf("the history of the scan changed: %v", scan["items_cut"])
		}
	}
}

func TestScanMarksStayInReach(t *testing.T) {
	r := newDayRig(t, 5)
	for _, h := range []string{"in", "out"} {
		r.addHost(h)
		r.exec(`INSERT INTO vuln_host_state (host_id, matched_at) VALUES ($1, NOW())`, h)
		r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error) VALUES ($1, $1, 'agent', 'completed', NOW(), NOW(), 3, 'cve_list_cut 1; cve_cut_lists pkg-' || $1 || '=1/300')`, h)
	}
	r.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'G', NOW())`)
	r.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'in', 'g')`)
	limited := apiscope.WithGroups(t.Context(), []string{"g"})
	for name, tc := range map[string]struct {
		ctx   context.Context
		hosts []string
		want  []string
	}{"everything": {t.Context(), nil, []string{"in", "out"}}, "some hosts": {t.Context(), []string{"out"}, []string{"out"}}, "no host": {t.Context(), []string{}, nil},
		"a limited credential": {limited, nil, []string{"in"}}, "a limited credential asks for more": {limited, []string{"in", "out"}, []string{"in"}}, "a limited credential asks for another": {limited, []string{"out"}, nil}} {
		got, err := hostsAtLimit(tc.ctx, r.d.Queries, tc.hosts)
		if ids := slices.Sorted(maps.Keys(got)); err != nil || !slices.Equal(ids, tc.want) {
			t.Errorf("%s: %v %v, want %v", name, ids, err, tc.want)
		}
	}
	rec := httptest.NewRecorder()
	(&api{d: server.ModuleDeps{DB: r.d}}).scopedHosts(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(hostctx.WithDB(limited, r.d)))
	if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, `"pkg-in"`) || strings.Contains(body, "out") {
		t.Errorf("the hosts of a limited credential: %d %s", rec.Code, body)
	}
}

func TestTheHostListGivesAClientNoLicenceLimit(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("waiting")
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status)
		SELECT 'h' || n, 'h' || n, 'Debian GNU/Linux', '13 (trixie)', NOW(), NOW(), 'h' || n, 'key' || n, 'active' FROM generate_series(1, 25) n`)
	r.exec(`INSERT INTO vuln_host_state (host_id, matched_at) SELECT 'h' || n, NOW() FROM generate_series(1, 25) n`)
	for name, client := range map[string]bool{"staff": false, "client": true} {
		ctx := hostctx.WithDB(t.Context(), r.d)
		want := []any{skipHostLimit, 25.0}
		if client {
			ctx, want = clientscope.With(ctx, clientscope.Scope{ClientID: "c", UserID: "u"}), []any{nil, nil}
		}
		rec := httptest.NewRecorder()
		r.a.listHosts(rec, httptest.NewRequest(http.MethodGet, "/hosts", nil).WithContext(ctx))
		var out struct{ Items []map[string]any }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Items) != 26 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body)
		}
		for _, h := range out.Items {
			if h["host_id"] == "waiting" && (h["limit_reason"] != want[0] || h["limit_value"] != want[1] || h["scanned"] != false) {
				t.Errorf("%s: reason %v, value %v, scanned %v", name, h["limit_reason"], h["limit_value"], h["scanned"])
			}
		}
	}
}
