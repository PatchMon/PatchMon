package vuln

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type dayRig struct {
	*scanRig
	a *api
	// answer is the answer to one item; code is a refusal of the whole request.
	answer func(matchItem) map[string]any
	code   int
	// gap is the answer about the systems the service covers.
	gap     string
	gapAsks atomic.Int32
	os      OSInfo
}

func newDayRig(t *testing.T, perDay int) *dayRig {
	r := &dayRig{scanRig: newScanRig(t)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.code != 0 {
			w.WriteHeader(r.code)
			_, _ = fmt.Fprint(w, `{"error":"secret-internal-text"}`)
			return
		}
		if req.URL.Path == "/v1/match/ecosystems" {
			r.gapAsks.Add(1)
			_, _ = fmt.Fprint(w, r.gap)
			return
		}
		var in struct {
			Items []matchItem `json:"items"`
		}
		_ = json.NewDecoder(req.Body).Decode(&in)
		results := []any{}
		for _, it := range in.Items {
			got := map[string]any{"status": "ok", "vulnerabilities": []any{}}
			if r.answer != nil {
				got = r.answer(it)
			}
			if got != nil {
				got["ref"] = it.Ref
				results = append(results, got)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(srv.Close)
	r.m.api = &cveapiClient{base: srv.URL, apiKey: "k", http: srv.Client()}
	registerCombinedLimits()
	ctx := hostctx.WithDB(t.Context(), r.d)
	svc := uploadLicence(t, ctx, store.NewLicenseStore(r.d), map[string]int{"pmvas": 25, "pmvas_scans_day": perDay}, []string{"core", Module})
	r.a = &api{cve: r.m.api, d: server.ModuleDeps{DB: r.d, License: svc, Hosts: store.NewHostsStore(r.d), Registry: agentregistry.New()}}
	return r
}

func (r *dayRig) addHost(id string) {
	r.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("key"), bcrypt.MinCost)
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, last_update, api_id, api_key, status)
		VALUES ($1, $1, 'Debian GNU/Linux', '13 (trixie)', NOW(), NOW(), $1, $2, 'active')`, id, string(hash))
}

func (r *dayRig) send(host string) map[string]any {
	inv := &Inventory{Schema: 1, OS: r.os}
	for n := range 3 {
		inv.Packages = append(inv.Packages, Package{Name: fmt.Sprint("p", n), Version: "1.0", PURL: fmt.Sprintf("pkg:%s/p%d@1.0?distro=%s", cmp.Or(r.os.Family, "deb/debian"), n, url.QueryEscape(cmp.Or(r.os.Codename, "trixie")))})
	}
	raw, _ := json.Marshal(inv)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(raw))).WithContext(hostctx.WithDB(r.t.Context(), r.d))
	req.Header.Set("X-API-ID", host)
	req.Header.Set("X-API-KEY", "key")
	rec := httptest.NewRecorder()
	r.a.ingest(rec, req)
	out := map[string]any{"code": rec.Code}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

func (r *dayRig) run(host string) (string, map[string]any) {
	r.t.Helper()
	out := r.send(host)
	id, _ := out["scan_id"].(string)
	if id == "" {
		r.t.Fatalf("not admitted: %v", out)
	}
	payload, _ := json.Marshal(matchPayload{HostID: host, ScanID: id})
	_ = r.m.ProcessTask(r.t.Context(), asynq.NewTask(taskMatch, payload))
	return id, r.page(host)
}

func (r *dayRig) refused(host, reason string) map[string]any {
	r.t.Helper()
	out := r.send(host)
	if out["reason"] != reason || out["scan_id"] != nil {
		r.t.Fatalf("want %s, got %v", reason, out)
	}
	return out
}

func (r *dayRig) read(path string) map[string]any {
	r.t.Helper()
	mux := chi.NewRouter()
	mux.Get("/hosts/{hostId}", r.a.getHost)
	mux.Get("/hosts/{hostId}/scan", r.a.hostScan)
	mux.Get("/hosts", r.a.listHosts)
	mux.Get("/scans", r.a.listScans)
	mux.Get("/summary", r.a.summary)
	mux.Get("/cves", r.a.listCVEs)
	mux.Get("/cves/{id}", r.a.getCVE)
	mux.Get("/packages", r.a.listPackages)
	mux.Get("/actions", r.a.actions)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil).WithContext(hostctx.WithDB(r.t.Context(), r.d)))
	var out map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		r.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	for _, internal := range []string{"secret-internal-text", failedMark, noDataMark, unrecognisedMark, listCutMark, cutListsMark, cutMovedMark, cutRemovedMark, gapMark, keptMark, droppedMark, systemMark} {
		if strings.Contains(rec.Body.String(), internal) {
			r.t.Errorf("%s shows %q: %s", path, internal, rec.Body)
		}
	}
	return out
}

func (r *dayRig) page(host string) map[string]any { return r.read("/hosts/" + host) }

func (r *dayRig) waited() {
	r.t.Helper()
	r.exec(`UPDATE vuln_scans SET finished_at = finished_at - INTERVAL '11 minutes' WHERE finished_at IS NOT NULL`)
}

func nextMidnight(t *testing.T, got any) {
	t.Helper()
	now := time.Now().UTC()
	if want := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339); got != want {
		t.Errorf("next scan at %v, want %s", got, want)
	}
}

func block(page map[string]any) map[string]any {
	b, _ := page["host"].(map[string]any)["scan_block"].(map[string]any)
	return b
}

func TestTheDailyLimitIsPerHost(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("a")
	r.addHost("b")
	if _, page := r.run("a"); block(page)["reason"] != skipDailyLimit {
		t.Errorf("after the scan of the day: %v", block(page))
	} else {
		nextMidnight(t, block(page)["next_scan_at"])
	}
	nextMidnight(t, r.refused("a", skipDailyLimit)["next_scan_at"])
	if _, page := r.run("b"); page["last_scan"].(map[string]any)["status"] != "completed" {
		t.Errorf("host b: %v", page["last_scan"])
	}
	if n := r.count(`SELECT count FROM vuln_scan_requests WHERE host_id = 'a'`); n != 1 {
		t.Errorf("a refused upload was counted: %d", n)
	}
	r.exec(`UPDATE vuln_scan_requests SET day = day - 1`)
	r.exec(`UPDATE vuln_scans SET started_at = started_at - INTERVAL '1 day'`)
	r.run("a")
}

func TestAScanWithoutAnswersIsGivenBack(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.answer = func(matchItem) map[string]any {
		return map[string]any{"status": "unsupported_ecosystem", "coverage_gap": []string{"debian"}}
	}
	for try := range maxReturnedScans {
		_, page := r.run("h")
		last, host := page["last_scan"].(map[string]any), page["host"].(map[string]any)
		if last["status"] != "partial" || last["reason"] != problemNoData || last["items_no_data"] != 3.0 || host["not_checked"] != true || last["error"] != nil {
			t.Errorf("try %d: %v, not checked %v", try, last, host["not_checked"])
		}
		if block(page)["reason"] != skipRetryWait || r.refused("h", skipRetryWait)["next_scan_at"] == nil {
			t.Errorf("try %d: %v", try, block(page))
		}
		r.waited()
		if b := block(r.page("h")); b["reason"] != "offline" {
			t.Errorf("after the wait only the agent is missing: %v", b)
		}
	}
	r.run("h")
	r.waited()
	r.refused("h", skipDailyLimit)
	if n := r.count(`SELECT count(*) FROM vuln_scans`); n != 1+maxReturnedScans {
		t.Errorf("%d scans", n)
	}
	totals := r.read("/summary")["totals"].(map[string]any)
	list := r.read("/hosts")["items"].([]any)[0].(map[string]any)
	if totals["hosts_scanned"] != 0.0 || totals["hosts_not_checked"] != 1.0 || list["not_checked"] != true {
		t.Errorf("summary %v, list %v", totals, list)
	}
	r.code = http.StatusBadGateway
	r.exec(`DELETE FROM vuln_scan_requests`)
	if _, page := r.run("h"); page["host"].(map[string]any)["not_checked"] != true || page["last_scan"].(map[string]any)["reason"] != problemUnreachable {
		t.Errorf("a failed scan after one without data: %v", page["last_scan"])
	}
}

func TestWhyAScanBroughtNoCompleteResult(t *testing.T) {
	status := func(byItem map[string]string) func(matchItem) map[string]any {
		return func(it matchItem) map[string]any {
			for name, s := range byItem {
				if strings.Contains(it.PURL, "/"+name+"@") {
					if s == "" {
						return nil
					}
					return map[string]any{"status": s}
				}
			}
			return map[string]any{"status": "ok", "vulnerabilities": []any{}}
		}
	}
	for name, tc := range map[string]struct {
		code       int
		answer     func(matchItem) map[string]any
		problem    any
		returned   bool
		notChecked bool
	}{
		"unreachable":          {code: 502, problem: problemUnreachable, returned: true},
		"busy":                 {code: 429, problem: problemUnreachable, returned: true},
		"licence refused":      {code: 403, problem: problemLicence, returned: true},
		"request refused":      {code: 400, problem: problemError, returned: true},
		"one not recognised":   {answer: status(map[string]string{"p0": "normalisation_failed"}), problem: problemUnrecognised},
		"one without data":     {answer: status(map[string]string{"p0": "unsupported_ecosystem"}), problem: problemUnrecognised},
		"most without answer":  {answer: status(map[string]string{"p0": "", "p1": ""}), problem: problemUnanswered, returned: true, notChecked: true},
		"one without answer":   {answer: status(map[string]string{"p0": ""})},
		"all of them answered": {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDayRig(t, 1)
			r.addHost("h")
			r.code, r.answer = tc.code, tc.answer
			_, page := r.run("h")
			last := page["last_scan"].(map[string]any)
			row := r.read("/scans")["items"].([]any)[0].(map[string]any)
			if last["reason"] != tc.problem || row["reason"] != tc.problem || row["os"] != "Debian GNU/Linux 13 (trixie)" {
				t.Errorf("last %v, row %v", last, row)
			}
			want := skipDailyLimit
			if tc.returned {
				want = skipRetryWait
			}
			if block(page)["reason"] != want || page["host"].(map[string]any)["not_checked"] != tc.notChecked {
				t.Errorf("block %v, not checked %v", block(page), page["host"].(map[string]any)["not_checked"])
			}
		})
	}
}

func TestTheMonthlyLimitIsNotGivenBack(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	out := r.send("h")
	note := limitMark + " " + limitReset
	if err := r.d.Queries.FinishVulnScan(t.Context(), db.FinishVulnScanParams{ID: out["scan_id"].(string), Status: "failed", Error: &note}); err != nil {
		t.Fatal(err)
	}
	r.refused("h", skipDailyLimit)
}

func TestUploadsAtTheSameTimeShareNoScan(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	together := func() (admitted int) {
		var wg sync.WaitGroup
		var mu sync.Mutex
		for range 8 {
			wg.Go(func() {
				out := r.send("h")
				for out["code"] == http.StatusServiceUnavailable {
					time.Sleep(5 * time.Millisecond)
					out = r.send("h")
				}
				mu.Lock()
				defer mu.Unlock()
				if out["scan_id"] != nil {
					admitted++
				} else if out["reason"] != skipRunning {
					t.Errorf("refused with %v", out)
				}
			})
		}
		wg.Wait()
		return admitted
	}
	if n := together(); n != 1 {
		t.Errorf("%d uploads took the scan of the day", n)
	}
	note := failedMark + " " + problemUnreachable
	r.exec(`UPDATE vuln_scans SET status = 'failed', finished_at = NOW() - INTERVAL '11 minutes', error = $1`, note)
	if n := together(); n != 1 {
		t.Errorf("%d uploads took the scan that was given back", n)
	}
}

func TestAScanOfTheFeedGivesNothingBack(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.run("h")
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, finished_at, error) VALUES ('f', 'h', 'feed', 'failed', NOW() - INTERVAL '1 hour', 'scan_failed unreachable')`)
	r.refused("h", skipDailyLimit)
}

func TestAScanTheQueueTriesAgainKeepsItsPlace(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.code = http.StatusBadGateway
	id := r.send("h")["scan_id"].(string)
	opt := asynq.RedisClientOpt{Addr: miniredis.RunT(t).Addr()}
	client := asynq.NewClient(opt)
	defer func() { _ = client.Close() }()
	tried := make(chan string, 5)
	srv := asynq.NewServer(opt, asynq.Config{Concurrency: 1, Queues: map[string]int{queueVuln: 1}, LogLevel: asynq.FatalLevel, DelayedTaskCheckInterval: 20 * time.Millisecond,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Millisecond }})
	mux := asynq.NewServeMux()
	mux.Handle(taskMatch, asynq.HandlerFunc(func(ctx context.Context, task *asynq.Task) error {
		err := r.m.ProcessTask(ctx, task)
		if err == nil {
			err = errors.New("no error")
		}
		status, _ := r.state(id)
		tried <- status + " " + fmt.Sprint(r.send("h")["reason"])
		return err
	}))
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown()
	task, err := newMatchTask(matchPayload{HostID: "h", ScanID: id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"matching " + skipRunning, "matching " + skipRunning, "failed " + skipRetryWait} {
		select {
		case got := <-tried:
			if got != want {
				t.Errorf("try %d: %s, want %s", i+1, got, want)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("try %d did not run", i+1)
		}
	}
}

func TestDayBlock(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 55, 0, 0, time.UTC)
	next := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(used, returned int32, ago time.Duration, running bool) db.GetVulnScanDayRow {
		return db.GetVulnScanDayRow{Used: used, Returned: returned, ReturnedAt: ts(now.Add(-ago)), Running: running, CheckedAt: ts(now), NextDay: ts(next)}
	}
	for name, tc := range map[string]struct {
		d      db.GetVulnScanDayRow
		limit  int
		reason string
		at     time.Time
	}{
		"unused":                 {day(0, 0, 0, false), 1, "", time.Time{}},
		"used":                   {day(1, 0, 0, false), 1, skipDailyLimit, next},
		"running":                {day(1, 0, 0, true), 1, skipRunning, time.Time{}},
		"given back, in 1 min":   {day(1, 1, 9*time.Minute, false), 1, skipRetryWait, now.Add(time.Minute)},
		"given back at midnight": {day(1, 1, 0, false), 1, skipRetryWait, next},
		"given back":             {day(1, 1, 10*time.Minute, false), 1, "", time.Time{}},
		"too often":              {day(3, 3, time.Hour, false), 1, skipDailyLimit, next},
		"room without it":        {day(1, 1, 0, false), 2, "", time.Time{}},
		"no scans in the plan":   {day(0, 0, 0, false), 0, skipDailyLimit, next},
	} {
		reason, at := dayBlock(tc.d, tc.limit)
		if reason != tc.reason || (at == nil) != tc.at.IsZero() || at != nil && !at.Equal(tc.at) {
			t.Errorf("%s: %q at %v", name, reason, at)
		}
	}
}

func TestAListThatIsCutDoesNotMakeAScanPartial(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.answer = func(it matchItem) map[string]any {
		return map[string]any{"status": "ok", "truncated": true, "vulnerabilities": []any{map[string]any{"vuln_id": "CVE-2026-000001", "version_check": "range"}}}
	}
	_, page := r.run("h")
	check := func(where string, last map[string]any) {
		t.Helper()
		if last["status"] != "completed" || last["reason"] != nil || last["error"] != nil || last["items_cut"] != 3.0 {
			t.Errorf("%s: %v", where, last)
		}
	}
	check("new", page["last_scan"].(map[string]any))
	if r.count(`SELECT count(*) FROM vuln_scans WHERE status = 'completed'`) != 1 || block(page)["reason"] != skipDailyLimit {
		t.Errorf("block %v", block(page))
	}
	r.exec(`UPDATE vuln_scans SET status = 'partial', error = '3 items had more than 200 CVEs and list only the newest 200'`)
	check("stored by an older version", r.page("h")["last_scan"].(map[string]any))
	check("in the list", r.read("/scans")["items"].([]any)[0].(map[string]any))
	r.refused("h", skipDailyLimit)
	r.exec(`UPDATE vuln_scans SET error = error || '; 1 items not answered by the CVE service'`)
	if last := r.page("h")["last_scan"].(map[string]any); last["status"] != "partial" {
		t.Errorf("with an item without answer: %v", last)
	}
}

func TestAHostSaysThatItsScanIsOnItsWay(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	scope := hostctx.TenantHostKey(hostctx.WithDB(t.Context(), r.d))
	connectScanAgent(t, r.a.d.Registry, "h", scope)
	progress := func(want any) {
		t.Helper()
		if got := r.read("/hosts/h/scan")["scan_progress"]; got != want {
			t.Errorf("%v, want %v", got, want)
		}
		if got := r.page("h")["host"].(map[string]any)["scan_progress"]; got != want {
			t.Errorf("host page: %v, want %v", got, want)
		}
	}
	progress(nil)
	r.exec(`UPDATE hosts SET vuln_scan_enabled_at = NOW() - INTERVAL '6 minutes'`)
	progress(nil)
	r.exec(`UPDATE hosts SET vuln_scan_enabled_at = NOW()`)
	progress("requested")
	id := r.send("h")["scan_id"].(string)
	progress("running")
	payload, _ := json.Marshal(matchPayload{HostID: "h", ScanID: id})
	if err := r.m.ProcessTask(t.Context(), asynq.NewTask(taskMatch, payload)); err != nil {
		t.Fatal(err)
	}
	progress(nil)
	if last := r.read("/hosts/h/scan")["last_scan"].(map[string]any); last["finished_at"] == nil || last["cves_found"] != 0.0 {
		t.Errorf("last scan %v", last)
	}
	r.exec(`UPDATE hosts SET os_type = 'FreeBSD', vuln_scan_enabled_at = NOW()`)
	progress(nil)
	if b := r.read("/hosts/h/scan")["scan_block"].(map[string]any); b["reason"] != "unsupported_os" {
		t.Errorf("FreeBSD: %v", b)
	}
}

func TestASystemWithoutDataIsNamedBeforeItsFirstScan(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.gap = `{"families":[{"family":"Debian","ecosystems":["Debian:12"],"coverage_gap":["x"]},{"family":"Oracle Linux","ecosystems":[],"coverage_gap":["oracle"]}]}`
	lacks := func() any { return r.read("/hosts/h/scan")["no_coverage"] }
	if lacks() != false {
		t.Error("a system with data")
	}
	r.exec(`UPDATE hosts SET os_type = 'Oracle Linux Server'`)
	for range 2 {
		if lacks() != true || r.gapAsks.Load() != 1 {
			t.Errorf("without data: %d requests", r.gapAsks.Load())
		}
	}
	r.a.cve.coverage.until, r.code = time.Time{}, http.StatusBadGateway
	if lacks() != true {
		t.Error("the older answer is lost when the service is away")
	}
	r.code = 0
	r.run("h")
	if lacks() != false {
		t.Error("after a scan its own result counts")
	}
}

func TestCVEsWithoutASeverityAreAskedForDaily(t *testing.T) {
	r := newLimitRig(t)
	r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) VALUES ('CVE-2026-900001', 'unknown', '{"x": 1}', NOW() - INTERVAL '21 hours'),
		('CVE-2026-900002', 'high', '{"x": 1}', NOW() - INTERVAL '21 hours'), ('CVE-2026-900003', 'unknown', '{"x": 1}', NOW() - INTERVAL '1 hour')`)
	severity := func() (s string) {
		if err := r.d.RawQueryRow(t.Context(), `SELECT severity FROM vuln_cves WHERE id = 'CVE-2026-900001'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	ids := []string{"CVE-2026-900001", "CVE-2026-900002", "CVE-2026-900003"}
	r.search, r.status = "internal", http.StatusInternalServerError
	if err := r.scan("h", "s1", "a", ids...); err != nil {
		t.Fatal(err)
	}
	if status, note := r.state("s1"); status != "completed" || note != "" || severity() != "unknown" {
		t.Errorf("a failed second look: %s, %q", status, note)
	}
	r.search = ""
	for i, want := range []int32{2, 2} {
		if err := r.scan("h", fmt.Sprint("t", i), "a", ids...); err != nil {
			t.Fatal(err)
		}
		if severity() != "high" || r.searches.Load() != want {
			t.Errorf("scan %d: %s, %d searches, want %d", i, severity(), r.searches.Load(), want)
		}
	}
	if n := r.count(`SELECT count(*) FROM vuln_cves WHERE fetched_at < NOW() - INTERVAL '30 minutes'`); n != 2 {
		t.Errorf("%d of the 2 others were left alone", n)
	}
}

func hitsOf(severity string) func(matchItem) map[string]any {
	return func(matchItem) map[string]any {
		return map[string]any{"status": "ok", "vulnerabilities": []any{map[string]any{"vuln_id": "CVE-2026-000001", "version_check": "range", "fixed_versions": []string{"2.0"},
			"summary": map[string]any{"cvss": map[string]any{"score": 9.8, "severity": severity}}}}}
	}
}

func noDataFor(matchItem) map[string]any { return map[string]any{"status": "unsupported_ecosystem"} }

func TestAnEmptyScanKeepsTheEarlierResult(t *testing.T) {
	mostly := func(it matchItem) map[string]any {
		if strings.Contains(it.PURL, "/p0@") {
			return map[string]any{"status": "ok", "vulnerabilities": []any{}}
		}
		return nil
	}
	for name, empty := range map[string]func(matchItem) map[string]any{"no data": noDataFor, "mostly unanswered": mostly} {
		t.Run(name, func(t *testing.T) {
			r := newDayRig(t, 5)
			r.addHost("h")
			r.answer = hitsOf("critical")
			r.run("h")
			r.exec(`UPDATE vuln_host_state SET matched_at = matched_at - INTERVAL '2 days'`)
			r.exec(`UPDATE vuln_scans SET started_at = started_at - INTERVAL '2 days', finished_at = finished_at - INTERVAL '2 days'`)
			r.exec(`UPDATE vuln_risk_history SET day = day - 2`)
			before := r.page("h")
			r.answer = empty
			for range 2 {
				r.exec(`DELETE FROM vuln_match_cache`)
				_, after := r.run("h")
				was, is := before["host"].(map[string]any), after["host"].(map[string]any)
				for _, k := range []string{"risk", "critical", "cves", "last_scan_at", "scanned"} {
					if is[k] != was[k] {
						t.Errorf("%s: %v, was %v", k, is[k], was[k])
					}
				}
				last := after["last_scan"].(map[string]any)
				if is["critical"] != 1.0 || is["not_checked"] != false || is["last_scan_incomplete"] != true || last["results_kept"] != true || len(after["vulnerabilities"].([]any)) != len(before["vulnerabilities"].([]any)) {
					t.Errorf("host %v, last %v", is, last)
				}
			}
			sum := r.read("/summary")
			totals, bars := sum["totals"].(map[string]any), sum["severity_by_host"].([]any)
			list := r.read("/hosts")["items"].([]any)[0].(map[string]any)
			if totals["hosts_scanned"] != 1.0 || totals["hosts_incomplete"] != 1.0 || list["last_scan_incomplete"] != true || bars[0].(map[string]any)["last_scan_incomplete"] != true {
				t.Errorf("summary %v, bars %v, list %v", totals, bars, list)
			}
			if n := r.count(`SELECT count(*) FROM vuln_risk_history t JOIN vuln_risk_history o USING (host_id, risk, critical) WHERE t.day = CURRENT_DATE AND o.day = CURRENT_DATE - 2 AND t.critical = 1`); n != 1 {
				t.Errorf("%d rows of today carry the last risk", n)
			}
			r.answer = nil
			r.exec(`DELETE FROM vuln_match_cache`)
			if _, page := r.run("h"); page["host"].(map[string]any)["cves"] != 0.0 || page["host"].(map[string]any)["last_scan_incomplete"] != false {
				t.Errorf("a complete scan replaces it: %v", page["host"])
			}
		})
	}
}

func (r *dayRig) restateNow(host string) {
	r.t.Helper()
	if err := restateHost(r.t.Context(), r.d, host); err != nil {
		r.t.Fatal(err)
	}
}

func TestAPackageReportChangesKeptResults(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = hitsOf("critical")
	r.run("h")
	r.aged(2)
	r.exec(`DELETE FROM vuln_risk_history`)
	r.answer = noDataFor
	_, before := r.run("h")
	pages := &fixRig{t: t, d: r.d}
	pages.report("h", "1 hour", [3]string{"p0", "2.0", ""}, [3]string{"p1", "1.0", ""}, [3]string{"p2", "1.0", ""})
	r.restateNow("h")
	after := r.page("h")
	left := map[any]bool{}
	for _, v := range after["vulnerabilities"].([]any) {
		left[v.(map[string]any)["package"]] = true
	}
	if len(before["vulnerabilities"].([]any)) != 3 || len(left) != 2 || left["p0"] {
		t.Errorf("left %v of %v", left, before["vulnerabilities"])
	}
	was, is := before["host"].(map[string]any), after["host"].(map[string]any)
	if was["results_from"] == nil || is["results_from"] != was["results_from"] || is["last_scan_at"] != was["last_scan_at"] {
		t.Errorf("the results are from %v and %v, were from %v and %v", is["results_from"], is["last_scan_at"], was["results_from"], was["last_scan_at"])
	}
	if n := r.count(`SELECT count(*) FROM vuln_risk_history t JOIN vuln_host_state s USING (host_id, risk, critical) WHERE t.day = CURRENT_DATE AND t.risk > 0`); n != 1 {
		t.Errorf("%d rows of today have the risk of what is left", n)
	}
}

func TestAHostThatWasNotCheckedGetsNoTrendRowFromAPackageReport(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = noDataFor
	if _, page := r.run("h"); page["host"].(map[string]any)["not_checked"] != true {
		t.Fatalf("checked: %v", page["host"])
	}
	pages := &fixRig{t: t, d: r.d}
	pages.report("h", "1 hour", [3]string{"p0", "2.0", ""})
	r.restateNow("h")
	if n := r.count(`SELECT count(*) FROM vuln_risk_history`); n != 0 {
		t.Errorf("%d rows in the trend", n)
	}
}

func TestAPatchedHostAtTheMonthlyLimitStaysChecked(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = hitsOf("critical")
	r.run("h")
	r.exec(`UPDATE vuln_scans SET started_at = started_at - INTERVAL '1 hour', finished_at = finished_at - INTERVAL '1 hour'`)
	r.exec(`UPDATE vuln_host_state SET matched_at = matched_at - INTERVAL '1 hour'`)
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at, finished_at, items_total, error) VALUES ('limit', 'h', 'agent', 'failed', NOW(), NOW(), 3, $1)`, limitMark)
	pages := &fixRig{t: t, d: r.d}
	pages.report("h", "1 hour", [3]string{"p0", "2.0", ""}, [3]string{"p1", "2.0", ""}, [3]string{"p2", "2.0", ""})
	r.restateNow("h")
	page, sum := r.page("h"), r.read("/summary")
	host, totals := page["host"].(map[string]any), sum["totals"].(map[string]any)
	if host["not_checked"] != false || host["cves"] != 0.0 || host["cve_limit"] == nil || host["results_from"] == nil {
		t.Errorf("host: %v", host)
	}
	if totals["hosts_scanned"] != 1.0 || totals["hosts_not_checked"] != 0.0 || totals["critical"] != 0.0 {
		t.Errorf("totals: %v", totals)
	}
	if n := r.count(`SELECT count(*) FROM vuln_risk_history WHERE day = CURRENT_DATE AND critical = 0 AND risk = (SELECT risk FROM vuln_host_state)`); n != 1 {
		t.Errorf("%d rows of today have the risk after the patch run", n)
	}
}

// aged moves everything about the host's scans into the past.
func (r *dayRig) aged(days int) {
	r.t.Helper()
	r.exec(`UPDATE vuln_host_state SET matched_at = matched_at - make_interval(days => $1)`, days)
	r.exec(`UPDATE vuln_scans SET started_at = started_at - make_interval(days => $1), finished_at = finished_at - make_interval(days => $1)`, days)
	r.exec(`DELETE FROM vuln_match_cache`)
}

func (r *dayRig) noLongerChecked(since any) {
	r.t.Helper()
	page := r.page("h")
	host, list, sum := page["host"].(map[string]any), r.read("/hosts")["items"].([]any)[0].(map[string]any), r.read("/summary")
	for where, h := range map[string]map[string]any{"page": host, "list": list} {
		if h["not_checked"] != true || h["not_checked_since"] != since || h["results_from"] != nil || h["cves"] != 0.0 || h["risk"] != 0.0 {
			r.t.Errorf("%s: %v", where, h)
		}
	}
	if totals := sum["totals"].(map[string]any); totals["hosts_scanned"] != 0.0 || totals["critical"] != 0.0 || len(page["vulnerabilities"].([]any)) != 0 {
		r.t.Errorf("totals %v", totals)
	}
	for _, path := range []string{"/cves", "/packages"} {
		if items := r.read(path)["items"].([]any); len(items) != 0 {
			r.t.Errorf("%s: %v", path, items)
		}
	}
}

func TestEarlierResultsEnd(t *testing.T) {
	debian, oracle := OSInfo{Codename: "trixie"}, OSInfo{Family: "rpm/oracle", Codename: "ol-9.5"}
	for name, tc := range map[string]struct {
		next OSInfo
		days int
		code int
		stay bool
	}{
		"the same system":                 {debian, 6, 0, true},
		"over 7 days old":                 {debian, 100, 0, true},
		"another system":                  {oracle, 1, 0, false},
		"another release":                 {OSInfo{Codename: "forky"}, 1, 0, false},
		"failed, the same system":         {debian, 6, 502, true},
		"failed, over 7 days old":         {debian, 100, 502, true},
		"failed, another system":          {oracle, 1, 502, false},
		"from a version without the name": {oracle, 1, -1, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDayRig(t, 5)
			r.addHost("h")
			r.os, r.answer = debian, hitsOf("critical")
			r.run("h")
			r.aged(tc.days)
			if tc.code < 0 {
				r.exec(`UPDATE vuln_scans SET error = NULL`)
			}
			since := r.read("/scans")["items"].([]any)[0].(map[string]any)["finished_at"]
			r.os, r.answer, r.code = tc.next, noDataFor, max(tc.code, 0)
			for range 2 {
				_, page := r.run("h")
				if !tc.stay {
					r.noLongerChecked(since)
				} else if h := page["host"].(map[string]any); h["critical"] != 1.0 || h["results_from"] != h["last_scan_at"] || h["not_checked"] != false || (h["not_checked_since"] != nil) != (tc.days > 7) {
					t.Errorf("%v", h)
				} else if totals := r.read("/summary")["totals"].(map[string]any); totals["hosts_scanned"] != 1.0 || totals["critical"] != 1.0 || len(r.read("/cves")["items"].([]any)) != 1 {
					t.Errorf("totals %v", totals)
				} else if n := r.count(`SELECT critical FROM vuln_risk_history WHERE day = CURRENT_DATE`); n != 1 {
					t.Errorf("trend: %d critical", n)
				} else if tc.days > 7 && h["not_checked_since"] != since {
					t.Errorf("not checked since %v, want %v", h["not_checked_since"], since)
				}
			}
			r.os, r.answer, r.code = tc.next, hitsOf("critical"), 0
			if _, page := r.run("h"); page["host"].(map[string]any)["critical"] != 1.0 || page["host"].(map[string]any)["not_checked"] != false || page["host"].(map[string]any)["results_from"] != nil {
				t.Errorf("a complete scan: %v", page["host"])
			}
		})
	}
}

func TestACompleteScanStaysWhateverItsAge(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = hitsOf("critical")
	r.run("h")
	r.aged(30)
	if err := settle(t.Context(), r.d, "h"); err != nil {
		t.Fatal(err)
	}
	if h := r.page("h")["host"].(map[string]any); h["critical"] != 1.0 || h["not_checked"] != false || h["results_from"] != nil {
		t.Errorf("%v", h)
	}
}

func TestListsNameResultsOfAnEarlierScan(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.addHost("i")
	r.answer = hitsOf("critical")
	r.run("h")
	r.run("i")
	r.exec(`UPDATE host_vulnerabilities SET status = 'fixable', candidate_version = '2.0'`)
	lists := func() map[string]map[string]any {
		return map[string]map[string]any{"cves": r.read("/cves")["items"].([]any)[0].(map[string]any), "packages": r.read("/packages")["items"].([]any)[0].(map[string]any),
			"actions": r.read("/actions")["items"].([]any)[0].(map[string]any)}
	}
	for where, row := range lists() {
		if row["hosts_from_earlier_scan"] != 0.0 || row["results_from"] != nil {
			t.Errorf("%s before: %v", where, row)
		}
	}
	r.answer = noDataFor
	r.exec(`DELETE FROM vuln_match_cache`)
	_, page := r.run("h")
	from := page["host"].(map[string]any)["results_from"]
	if from == nil {
		t.Fatalf("host %v", page["host"])
	}
	byHost := func(where string, hosts []any, id string) {
		for _, x := range hosts {
			h := x.(map[string]any)
			want := any(nil)
			if h[id] == "h" {
				want = from
			}
			if h["results_from"] != want {
				t.Errorf("%s: %v", where, h)
			}
		}
	}
	for where, row := range lists() {
		if row["hosts_from_earlier_scan"] != 1.0 || row["results_from"] != from {
			t.Errorf("%s: %v", where, row)
		}
		if hosts, ok := row["hosts"].([]any); ok {
			byHost(where, hosts, "id")
		}
	}
	byHost("cve", r.read("/cves/CVE-2026-000001")["affected"].([]any), "host_id")
}

func TestTheScanBehindTheResultsIsNotPruned(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.exec(`INSERT INTO vuln_scans (id, host_id, status, started_at, finished_at) VALUES ('older', 'h', 'completed', NOW() - INTERVAL '120 days', NOW() - INTERVAL '120 days'),
		('source', 'h', 'completed', NOW() - INTERVAL '100 days', NOW() - INTERVAL '100 days'), ('failed', 'h', 'failed', NOW() - INTERVAL '95 days', NOW() - INTERVAL '95 days')`)
	if err := r.d.Queries.PruneVulnScans(t.Context(), db.PruneVulnScansParams{Kept: keptMark, Dropped: droppedMark}); err != nil {
		t.Fatal(err)
	}
	if n := r.count(`SELECT count(*) FILTER (WHERE id = 'source') * 10 + count(*) FROM vuln_scans`); n != 11 {
		t.Errorf("left: %d", n)
	}
}

func TestAHostWithOnlyEmptyScansIsNotCounted(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = func(it matchItem) map[string]any {
		if strings.Contains(it.PURL, "/p0@") {
			return hitsOf("critical")(it)
		}
		return nil
	}
	for range 2 {
		_, page := r.run("h")
		if h := page["host"].(map[string]any); h["not_checked"] != true || h["critical"] != 1.0 || page["last_scan"].(map[string]any)["results_kept"] != false {
			t.Errorf("%v", h)
		}
	}
	sum := r.read("/summary")
	if totals := sum["totals"].(map[string]any); totals["hosts_scanned"] != 0.0 || sum["risk"].(map[string]any)["score"] != 0.0 || r.count(`SELECT count(*) FROM vuln_risk_history`) != 0 {
		t.Errorf("summary %v, risk %v", totals, sum["risk"])
	}
}

func TestMissingSourcesAreNamedOnce(t *testing.T) {
	r := newDayRig(t, 5)
	r.addHost("h")
	r.answer = func(matchItem) map[string]any {
		return map[string]any{"status": "ok", "vulnerabilities": []any{}, "coverage_gap": []string{"debian-lts", "bad name; x"}}
	}
	for _, from := range []string{"the service", "the cache"} {
		_, page := r.run("h")
		last := page["last_scan"].(map[string]any)
		if last["status"] != "completed" || last["reason"] != nil || fmt.Sprint(last["missing_sources"]) != "[debian-lts]" || last["items_unrecognised"] != 0.0 {
			t.Errorf("from %s: %v", from, last)
		}
	}
}

func TestAMacWithoutItsSourceHasNoData(t *testing.T) {
	r := newLimitRig(t)
	r.gap = []string{"nvd"}
	for _, scan := range []string{"s1", "s2"} {
		r.report("h", &Inventory{OS: OSInfo{Family: "darwin"}, Packages: []Package{{Name: "Firefox", Version: "1", CPE: "cpe:2.3:a:mozilla:firefox:1:*:*:*:*:*:*:*"}}})
		if err := r.m.ProcessTask(t.Context(), r.start("h", scan)); err != nil {
			t.Fatal(err)
		}
		if status, note := r.state(scan); status != "partial" || note != noDataMark+" 1; "+gapMark+" nvd" {
			t.Errorf("%s: %s, %q", scan, status, note)
		}
	}
}

func TestAFeedScanThatReplacesTheDaysScanAndFailsGivesItBack(t *testing.T) {
	r := newDayRig(t, 1)
	r.addHost("h")
	r.send("h")
	r.exec(`UPDATE vuln_scans SET status = 'superseded', finished_at = NOW()`)
	r.exec(`INSERT INTO vuln_scans (id, host_id, trigger, status, started_at) VALUES ('f', 'h', 'feed', 'matching', clock_timestamp())`)
	r.refused("h", skipRunning)
	r.exec(`UPDATE vuln_scans SET status = 'completed', finished_at = NOW() WHERE id = 'f'`)
	r.refused("h", skipDailyLimit)
	r.exec(`UPDATE vuln_scans SET status = 'failed', error = 'scan_failed unreachable' WHERE id = 'f'`)
	r.refused("h", skipRetryWait)
	r.waited()
	if out := r.send("h"); out["scan_id"] == nil {
		t.Errorf("not given back: %v", out)
	}
	day, err := scanDay(t.Context(), r.d.Queries, "h")
	if err != nil || day.Returned != 1 {
		t.Errorf("the next scan takes it away again: %+v %v", day, err)
	}
	r.exec(`UPDATE vuln_scans SET status = 'completed', finished_at = NOW() WHERE status = 'matching'`)
	if day, err = scanDay(t.Context(), r.d.Queries, "h"); err != nil || day.Returned != 1 || day.Used != 2 {
		t.Errorf("after a complete scan: %+v %v", day, err)
	}
	r.refused("h", skipDailyLimit)
	r.exec(`UPDATE vuln_scans SET status = 'matching' WHERE started_at = (SELECT MAX(started_at) FROM vuln_scans)`)
	r.refused("h", skipRunning)
}

func TestNamesFamily(t *testing.T) {
	for os, want := range map[string]bool{"SUSE Linux Enterprise Server": true, "suse": true, "openSUSE Leap": false, "Susetta": false, "": false, "Oracle Linux Server": true} {
		if got := namesFamily(os, []string{"suse", "oracle linux"}); got != want {
			t.Errorf("%q: %v", os, got)
		}
	}
}

func TestSystemOf(t *testing.T) {
	inv := func(path, distro string) *Inventory {
		return &Inventory{Packages: []Package{{Name: "tool", CPE: "cpe:2.3:a:x:y:1"}, {Name: "a", PURL: "pkg:" + path + "/a@1?arch=amd64&distro=" + url.QueryEscape(distro)}}}
	}
	for _, tc := range []struct {
		path, before, after string
		same                bool
	}{
		{"deb/debian", "bookworm", "bookworm", true},
		{"deb/debian", "debian-12.5", "debian-12.6", true},
		{"deb/debian", "bookworm", "trixie", false},
		{"deb/ubuntu", "jammy", "noble", false},
		{"deb/ubuntu", "ubuntu-22.04.4", "ubuntu-22.04.5", true},
		{"deb/ubuntu", "ubuntu-22.04", "ubuntu-24.04", false},
		{"rpm/rocky", "rocky-9.5", "rocky-9.6", true},
		{"rpm/rocky", "rocky-9.6", "rocky-10.0", false},
		{"rpm/redhat", "rhel-9.5", "rhel-9.6", true},
		{"rpm/redhat", "rhel-9.6", "rhel-10.0", false},
		{"apk/alpine", "alpine-3.20.1", "alpine-3.20.2", true},
		{"apk/alpine", "alpine-3.20.2", "alpine-3.21.0", false},
		{"rpm/opensuse", "opensuse-leap-15.5", "opensuse-leap-15.6", false},
		{"rpm/opensuse", "opensuse-tumbleweed-20261230", "opensuse-tumbleweed-20270101", true},
		{"rpm/opensuse", "opensuse-leap-15.6", "opensuse-tumbleweed-20270101", false},
		{"rpm/suse", "sles-15.5", "sles-15.6", false},
		{"alpm/arch", "", "", true},
	} {
		if a, b := systemOf(inv(tc.path, tc.before)), systemOf(inv(tc.path, tc.after)); (a == b) != tc.same {
			t.Errorf("%s: %q and %q", tc.path, a, b)
		}
	}
	if a, b := systemOf(inv("rpm/rocky", "rocky-9.5")), systemOf(inv("rpm/almalinux", "almalinux-9.5")); a == b {
		t.Errorf("two distributions: %q", a)
	}
	mac := func(v string) string { return systemOf(&Inventory{OS: OSInfo{ID: "macos", VersionID: v}}) }
	if mac("15.1") != mac("15.2") || mac("15.2") == mac("26.0") {
		t.Errorf("macOS: %q, %q, %q", mac("15.1"), mac("15.2"), mac("26.0"))
	}
}

func TestAMinorUpdateKeepsEarlierResults(t *testing.T) {
	for _, code := range []int{0, 502} {
		r := newDayRig(t, 5)
		r.addHost("h")
		r.os, r.answer = OSInfo{Family: "rpm/rocky", Codename: "rocky-9.5"}, hitsOf("critical")
		r.run("h")
		r.os, r.answer, r.code = OSInfo{Family: "rpm/rocky", Codename: "rocky-9.6"}, noDataFor, code
		r.exec(`DELETE FROM vuln_match_cache`)
		if _, page := r.run("h"); page["host"].(map[string]any)["critical"] != 1.0 || page["host"].(map[string]any)["results_from"] == nil {
			t.Errorf("%d: %v", code, page["host"])
		}
		r.os.Codename = "rocky-10.0"
		if _, page := r.run("h"); page["host"].(map[string]any)["critical"] != 0.0 || page["host"].(map[string]any)["not_checked"] != true {
			t.Errorf("%d, the next release: %v", code, page["host"])
		}
	}
}

func TestABrokenStoredInventoryDoesNotBlockTheHost(t *testing.T) {
	for name, stored := range map[string]string{"not an inventory": `[]`, "a wrong type": `{"packages": "x"}`, "too deep": strings.Repeat(`{"os":`, 40) + "1" + strings.Repeat("}", 40)} {
		t.Run(name, func(t *testing.T) {
			r := newDayRig(t, 5)
			r.addHost("h")
			r.answer = hitsOf("critical")
			r.run("h")
			r.exec(`UPDATE vuln_scans SET error = NULL`)
			r.exec(`UPDATE vuln_inventories SET inventory = $1::jsonb`, stored)
			if _, err := storedInventory(t.Context(), r.d.Queries, "h"); !errors.Is(err, errInventoryUnreadable) {
				t.Fatalf("the stored inventory is readable: %v", err)
			}
			if err := settle(t.Context(), r.d, "h"); err != nil {
				t.Error(err)
			}
			r.answer = noDataFor
			r.exec(`DELETE FROM vuln_match_cache`)
			if _, page := r.run("h"); page["host"].(map[string]any)["critical"] != 1.0 || page["host"].(map[string]any)["results_from"] == nil {
				t.Errorf("earlier results: %v", page["host"])
			}
			r.answer = nil
			if _, page := r.run("h"); page["last_scan"].(map[string]any)["status"] != "completed" {
				t.Errorf("the next scan: %v", page["last_scan"])
			}
		})
	}
}
