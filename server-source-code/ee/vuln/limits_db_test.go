package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

func peakHeap(fn func()) int {
	defer debug.SetGCPercent(debug.SetGCPercent(10))
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	before, peak := m.HeapAlloc, m.HeapAlloc
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(3 * time.Millisecond):
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapAlloc)
			}
		}
	}()
	fn()
	close(stop)
	<-done
	return int((peak - before) / mib)
}

type scanRig struct {
	t     *testing.T
	d     *database.DB
	m     *matcher
	asked atomic.Int32
	// hold runs before an answer about packages, searched before one about ids.
	hold, searched func()
}

var wanted = regexp.MustCompile(`hits=(\d+)&base=(\d+)`)

// newScanRig has a CVE service that answers a purl with the hits it names.
func newScanRig(t *testing.T) *scanRig {
	r := &scanRig{t: t, d: pgtest.OpenEmpty(t)}
	doc := func(n int) map[string]any {
		return map[string]any{"id": fmt.Sprintf("CVE-2026-%06d", n), "cvss": map[string]any{"score": 7.5, "severity": []string{"low", "critical", "high", "medium"}[n%4]}, "summary": strings.Repeat("y", 300)}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Items []matchItem `json:"items"`
			IDs   []string    `json:"ids"`
		}
		_ = json.NewDecoder(req.Body).Decode(&in)
		if r.hold != nil && len(in.Items) > 0 {
			r.hold()
		}
		if r.searched != nil && len(in.IDs) > 0 {
			r.searched()
		}
		results := []any{}
		for _, id := range in.IDs {
			n, _ := strconv.Atoi(id[len("CVE-2026-"):])
			results = append(results, doc(n))
		}
		for _, it := range in.Items {
			r.asked.Add(1)
			hits, base := 0, 0
			if m := wanted.FindStringSubmatch(it.PURL); m != nil {
				hits, _ = strconv.Atoi(m[1])
				base, _ = strconv.Atoi(m[2])
			}
			list := []any{}
			for n := base; n < base+hits; n++ {
				list = append(list, map[string]any{"vuln_id": fmt.Sprintf("CVE-2026-%06d", n), "matched_range": "<2", "version_check": "range", "fixed_versions": []string{"2.0"}, "summary": doc(n)})
			}
			results = append(results, map[string]any{"ref": it.Ref, "status": "ok", "vulnerabilities": list})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
	}))
	t.Cleanup(srv.Close)
	r.m = &matcher{defaultDB: r.d, api: &cveapiClient{base: srv.URL, apiKey: "k", http: srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	pause := fetchPause
	fetchPause = 0
	t.Cleanup(func() { fetchPause = pause })
	return r
}

func (r *scanRig) exec(sql string, args ...any) {
	r.t.Helper()
	if _, err := r.d.Exec(r.t.Context(), sql, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *scanRig) report(host string, inv *Inventory) {
	r.t.Helper()
	inv.Schema, inv.Firewall.Active, inv.Firewall.Backend = 1, true, "ufw"
	raw, err := json.Marshal(inv)
	if err != nil {
		r.t.Fatal(err)
	}
	r.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ($1, $1, 'debian', '12', 'active', $1, $1, NOW(), NOW()) ON CONFLICT DO NOTHING`, host)
	if err := r.d.Queries.UpsertVulnInventory(r.t.Context(), db.UpsertVulnInventoryParams{HostID: host, CollectedAt: ts(time.Now()), Inventory: raw}); err != nil {
		r.t.Fatal(err)
	}
}

func (r *scanRig) start(host, scan string) *asynq.Task {
	r.t.Helper()
	if err := r.d.Queries.InsertVulnScan(r.t.Context(), db.InsertVulnScanParams{ID: scan, HostID: host, Trigger: "agent", Status: "matching"}); err != nil {
		r.t.Fatal(err)
	}
	task, err := newMatchTask(matchPayload{HostID: host, ScanID: scan})
	if err != nil {
		r.t.Fatal(err)
	}
	return task
}

// systemNote is on every scan with results, so the tests leave it out.
var systemNote = regexp.MustCompile(systemMark + ` [^; ]*(; )?`)

func (r *scanRig) state(scan string) (status, note string) {
	r.t.Helper()
	if err := r.d.RawQueryRow(r.t.Context(), `SELECT status, COALESCE(error, '') FROM vuln_scans WHERE id = $1`, scan).Scan(&status, &note); err != nil {
		r.t.Fatal(err)
	}
	return status, strings.TrimSuffix(systemNote.ReplaceAllString(note, ""), "; ")
}

func (r *scanRig) count(sql string) (n int) {
	r.t.Helper()
	if err := r.d.RawQueryRow(r.t.Context(), sql).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

// packages have hits CVEs each, all the same ones when shared, and name ids of a changelog in their pending update.
func packages(n, hits int, shared bool, source string, pending, ids int) *Inventory {
	inv := &Inventory{}
	for i := range n {
		name, base := fmt.Sprintf("libpk-%d", i), 0
		if !shared {
			base = i * hits
		}
		inv.Packages = append(inv.Packages, Package{Name: name, Version: "1.0", Source: source, PURL: fmt.Sprintf("pkg:deb/debian/%s@1.0?hits=%d&base=%d", name, hits, base)})
		if i < pending {
			p := PendingFix{Package: name, CandidateVersion: "3.0", Source: "apt"}
			for k := range ids {
				p.CVEs = append(p.CVEs, fmt.Sprintf("CVE-2026-%06d", 500000+i*ids+k))
			}
			inv.PendingFixCVEs = append(inv.PendingFixCVEs, p)
		}
	}
	return inv
}

func TestALargeScanTakesLittleMemory(t *testing.T) {
	r := newScanRig(t)
	manyPackages, sameCVEs := 4000, 200
	if underRace {
		manyPackages, sameCVEs = 1500, 60
	}
	for name, c := range map[string]struct {
		inv  *Inventory
		note string
		rows func(int) bool
	}{
		"5,000 packages of one source with 40,000 ids": {packages(5000, 0, true, "one", 5000, 8), "name more than 10000 CVEs", func(n int) bool { return n > 50000 && n <= maxHostRows }},
		"500 packages of one source with 10,000 ids":   {packages(500, 0, true, "one", 500, 20), "less severe and older", func(n int) bool { return n > 50000 && n <= maxHostRows }},
		"many packages with the same CVEs":             {packages(manyPackages, sameCVEs, true, "", 0, 0), "less severe and older", func(n int) bool { return n == maxHostRows }},
	} {
		r.exec(`DELETE FROM hosts`)
		r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) SELECT 'CVE-2026-' || n, (ARRAY['low', 'critical', 'high', 'medium'])[1 + n % 4], '{"x": 1}', NOW() FROM generate_series(500000, 540000) n ON CONFLICT DO NOTHING`)
		r.report("h", c.inv)
		task := r.start("h", "s")
		var err error
		live := peakHeap(func() { err = r.m.ProcessTask(t.Context(), task) })
		status, note := r.state("s")
		rows := r.count(`SELECT COUNT(*) FROM host_vulnerabilities`)
		t.Logf("%s: +%d MiB, %d rows, %s, %s", name, live, rows, status, note)
		if err != nil || live > 150 || status != "partial" || !strings.Contains(note, c.note) || !c.rows(rows) {
			t.Errorf("%s: %v", name, err)
		}
		if n := r.count(`SELECT COUNT(*) FROM host_vulnerabilities v JOIN vuln_cves c ON c.id = v.cve_id WHERE c.severity IN ('low')`); n != 0 {
			t.Errorf("%s: %d of the least severe rows were kept", name, n)
		}
	}
}

func TestAScanOfAnOrdinaryHostIsComplete(t *testing.T) {
	r := newScanRig(t)
	inv := packages(2000, 5, false, "", 0, 0)
	inv.Packages[7].Source, inv.Packages[8].Source = "one", "one"
	inv.PendingFixCVEs = []PendingFix{{Package: "libpk-7", CandidateVersion: "3.0", CVEs: []string{"CVE-2026-000035", "CVE-2026-900001"}}, {Package: "libpk-8", CandidateVersion: "3.0"}}
	r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) VALUES ('CVE-2026-900001', 'low', '{"x": 1}', NOW())`)
	r.report("h", inv)
	if err := r.m.ProcessTask(t.Context(), r.start("h", "s1")); err != nil {
		t.Fatal(err)
	}
	if status, note := r.state("s1"); status != "completed" || note != "" {
		t.Errorf("%s, %s", status, note)
	}
	if n := r.count(`SELECT COUNT(*) FROM host_vulnerabilities`); n != 10003 {
		t.Errorf("%d rows, want 5 for each package, and 3 that only the changelogs of the source name", n)
	}
	if n := r.asked.Load(); n != 2000 {
		t.Errorf("asked for %d items", n)
	}
	if err := r.m.ProcessTask(t.Context(), r.start("h", "s2")); err != nil || r.asked.Load() != 2000 {
		t.Errorf("a second scan asked for %d more, %v", r.asked.Load()-2000, err)
	}
	if n := r.count(`SELECT cache_hits FROM vuln_scans WHERE id = 's2'`); n != 2000 {
		t.Errorf("%d cache hits", n)
	}
}

func TestAScanThatStoppedTheServerIsNotRunAgain(t *testing.T) {
	r := newScanRig(t)
	run := func(host, scan string) (status, note string, asked int32) {
		t.Helper()
		before := r.asked.Load()
		payload, _ := json.Marshal(matchPayload{HostID: host, ScanID: scan})
		if err := r.m.ProcessTask(t.Context(), asynq.NewTask(taskMatch, payload)); err != nil {
			t.Fatal(err)
		}
		status, note = r.state(scan)
		return status, note, r.asked.Load() - before
	}
	ask := func(host string) {
		inv := packages(1, 1, true, "", 0, 0)
		inv.Packages[0].PURL += "&host=" + host + strconv.FormatInt(time.Now().UnixNano(), 10)
		r.report(host, inv)
	}

	ask("waited")
	r.start("waited", "w1")
	if err := r.d.Queries.TouchVulnScan(t.Context(), "w1"); err != nil {
		t.Fatal(err)
	}
	if status, note, asked := run("waited", "w1"); status != "completed" || asked != 1 {
		t.Errorf("a scan that had only waited: %s, %s, %d items", status, note, asked)
	}

	ask("noqueue")
	r.start("noqueue", "q1")
	if err := r.d.Queries.RestartVulnScan(t.Context(), "q1"); err != nil {
		t.Fatal(err)
	}
	if err := r.m.deferScan(t.Context(), r.d, matchPayload{HostID: "noqueue", ScanID: "q1"}); !errors.Is(err, queue.ErrRetryLater) {
		t.Errorf("without a queue: %v", err)
	}
	if status, note, asked := run("noqueue", "q1"); status != "completed" || asked != 1 {
		t.Errorf("a running scan that had to wait while the queue was away: %s, %s, %d items", status, note, asked)
	}

	for _, late := range []bool{false, true} {
		host := fmt.Sprint("h", late)
		ask(host)
		r.start(host, host+"1")
		if err := r.d.Queries.RestartVulnScan(t.Context(), host+"1"); err != nil {
			t.Fatal(err)
		}
		if late {
			r.exec(`UPDATE vuln_scans SET touched_at = NOW() - interval '3 hours', started_at = NOW() - interval '3 hours' WHERE id = $1`, host+"1")
			r.exec(`UPDATE vuln_inventories SET received_at = NOW() - interval '4 hours' WHERE host_id = $1`, host)
			if err := r.d.Queries.FailStaleVulnScans(t.Context(), db.FailStaleVulnScansParams{Before: ts(time.Now().Add(-staleScanAfter)), Stopped: scanStopped}); err != nil {
				t.Fatal(err)
			}
		}
		if status, note, asked := run(host, host+"1"); status != "failed" || note != scanStopped || asked != 0 {
			t.Errorf("late %v, after a hard stop: %s, %s, %d items", late, status, note, asked)
		}
		r.start(host, host+"2")
		if status, note, asked := run(host, host+"2"); status != "failed" || note != scanStopped || asked != 0 {
			t.Errorf("late %v, another scan of the same inventory: %s, %s, %d items", late, status, note, asked)
		}
		ask(host)
		r.start(host, host+"3")
		if status, note, asked := run(host, host+"3"); status != "completed" || asked != 1 {
			t.Errorf("late %v, a new inventory: %s, %s, %d items", late, status, note, asked)
		}
	}
}

func TestAScanGoesBackToItsQueueWhenTheServerStops(t *testing.T) {
	r := newScanRig(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	r.m.queue = asynq.NewClient(opt)
	defer func() { _ = r.m.queue.Close() }()
	queue.RegisterModuleTask(queue.ModuleTask{Type: taskMatch, Queue: queueVuln, Pool: queue.PoolSlow, Handler: func(queue.MuxOpts) asynq.Handler { return r.m }})
	mux := asynq.NewServeMux()
	mux.Handle(taskMatch, r.m)

	arrived, answer := make(chan struct{}, 10), make(chan struct{})
	r.hold = func() { arrived <- struct{}{}; <-answer }
	defer func() { r.hold = nil }()
	r.report("h", packages(1, 1, true, "", 0, 0))
	if _, err := r.m.queue.Enqueue(r.start("h", "s")); err != nil {
		t.Fatal(err)
	}
	workers := queue.NewWorkers(opt)
	if err := workers.Start(mux); err != nil {
		t.Fatal(err)
	}
	<-arrived
	if n := r.count(`SELECT COUNT(*) FROM vuln_scans WHERE running_since IS NOT NULL`); n != 1 {
		t.Errorf("%d scans are marked as running", n)
	}
	began := time.Now()
	workers.Shutdown()
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the stop took %s", took)
	}
	if status, note := r.state("s"); status != "matching" || note != "" || r.count(`SELECT COUNT(*) FROM vuln_scans WHERE running_since IS NOT NULL`) != 0 {
		t.Errorf("after a normal stop: %s, %s", status, note)
	}
	inspector := asynq.NewInspector(opt)
	defer func() { _ = inspector.Close() }()
	if waiting, err := inspector.ListScheduledTasks(queueVuln); err != nil || len(waiting) != 1 || waiting[0].Retention != 0 {
		t.Errorf("waiting tasks %+v, %v", waiting, err)
	}
	close(answer)

	workers = queue.NewWorkers(opt)
	if err := workers.Start(mux); err != nil {
		t.Fatal(err)
	}
	defer workers.Shutdown()
	status, note := "", ""
	for until := time.Now().Add(20 * time.Second); status != "completed" && time.Now().Before(until); time.Sleep(200 * time.Millisecond) {
		status, note = r.state("s")
	}
	if status != "completed" || r.count(`SELECT COUNT(*) FROM host_vulnerabilities`) != 1 {
		t.Errorf("after the next start: %s, %s", status, note)
	}
}

func TestAnswersThatLeaveTheCacheAreAskedForAgain(t *testing.T) {
	for name, always := range map[string]bool{"once": false, "each time": true} {
		r := newScanRig(t)
		inv := packages(100, 3, false, "", 0, 0)
		inv.PendingFixCVEs = []PendingFix{{Package: "libpk-1", CandidateVersion: "3.0", CVEs: []string{"CVE-2026-700000"}}}
		r.report("h", inv)
		if always {
			r.exec(`CREATE FUNCTION forget() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN DELETE FROM vuln_match_cache WHERE item_key LIKE '%libpk-5@%'; RETURN NULL; END $$`)
			r.exec(`CREATE TRIGGER forget AFTER INSERT OR UPDATE ON vuln_match_cache FOR EACH STATEMENT EXECUTE FUNCTION forget()`)
		} else {
			r.searched = func() { r.exec(`DELETE FROM vuln_match_cache WHERE item_key LIKE '%libpk-5%'`) }
		}
		if err := r.m.ProcessTask(t.Context(), r.start("h", "s")); err != nil {
			t.Fatal(err)
		}
		status, note := r.state("s")
		rows := r.count(`SELECT COUNT(*) FROM host_vulnerabilities WHERE cve_id <> 'CVE-2026-700000'`)
		if !always && (status != "completed" || rows != 300) {
			t.Errorf("%s: %s, %s, %d rows", name, status, note, rows)
		}
		if always && (status != "partial" || !strings.Contains(note, "1 items not answered") || rows != 297) {
			t.Errorf("%s: %s, %s, %d rows", name, status, note, rows)
		}
	}
}

func TestRowsOfAnUnusualSourceAreCounted(t *testing.T) {
	r := newScanRig(t)
	r.exec(`INSERT INTO vuln_cves (id, severity, doc, fetched_at) SELECT 'CVE-2026-' || n, CASE WHEN n % 20 = 0 THEN 'critical' ELSE 'low' END, '{"x": 1}', NOW() FROM generate_series(500000, 509999) n`)
	inv := &Inventory{}
	for v := range 12 {
		inv.Packages = append(inv.Packages, Package{Name: "one", Version: fmt.Sprint(v), PURL: fmt.Sprintf("pkg:deb/debian/one@%d", v)})
	}
	named := PendingFix{Package: "one", CandidateVersion: "99"}
	for i := range 5000 {
		named.CVEs = append(named.CVEs, fmt.Sprintf("CVE-2026-%d", 500000+i))
	}
	inv.PendingFixCVEs = append(inv.PendingFixCVEs, named)
	inv.Packages = append(inv.Packages, Package{Name: "two", Version: "1", Source: "one", PURL: "pkg:deb/debian/two@1"})
	inv.PendingFixCVEs = append(inv.PendingFixCVEs, PendingFix{Package: "two", CandidateVersion: "99", CVEs: []string{"CVE-2026-509999"}})

	items := planItems(inv)
	known := map[string]bool{}
	for i := range 10000 {
		known[fmt.Sprintf("CVE-2026-%d", 500000+i)] = true
	}
	n := &rowCount{perCVE: map[string]int{}, sharing: map[*idSet]int{}, alone: map[changelogSet]int{}, known: known}
	n.add(items, nil)
	if got, made := n.total(), len(classify(items, nil, "", known)); got < made || got < 60000 {
		t.Errorf("counted %d, and %d rows were made", got, made)
	}
	c := &classifier{known: known, max: 100}
	c.add(items, nil)
	if len(c.rows) != 100 || !c.full {
		t.Errorf("%d rows, full %v", len(c.rows), c.full)
	}
}

func TestAnswersOfTheCVEServiceHaveALimit(t *testing.T) {
	r := newScanRig(t)
	long := strings.Repeat("9", 10000)
	var hits []matchHit
	for i := range 500 {
		hits = append(hits, matchHit{VulnID: fmt.Sprintf("CVE-2026-%06d", i), VersionCheck: "range", MatchedRange: long, FixedVersions: append(make([]string, 100), long, "2.0"), Summary: json.RawMessage(`{"summary":"` + strings.Repeat("s", 100<<10) + `"}`)})
	}
	answers := map[string]itemAnswer{}
	asked := []matchItem{{Ref: "a"}}
	results := []matchResult{{Ref: "a", Status: "ok", Vulnerabilities: hits}, {Ref: "a", Status: "ok"}, {Ref: "not asked", Status: "ok", Vulnerabilities: hits}}
	if err := r.m.storeResults(t.Context(), r.d.Queries, "/v1/match/packages", asked, results, answers, &matchStats{}); err != nil {
		t.Fatal(err)
	}
	if len(answers) != 1 || answers["a"] != (itemAnswer{hits: maxVulnsPerItem, truncated: true, total: len(hits)}) {
		t.Errorf("answers %v", answers)
	}
	if n := r.count(`SELECT MAX(octet_length(hits::text))::int FROM vuln_match_cache`); n > 100<<10 {
		t.Errorf("%d bytes in the cache for one item", n)
	}
	if n := r.count(`SELECT COALESCE(MAX(octet_length(doc::text)), 0)::int FROM vuln_cves`); n > maxCVEDoc {
		t.Errorf("a document of %d bytes was stored", n)
	}
}

func TestScanSlotsAreShared(t *testing.T) {
	s, now := newScanSlots(), time.Now()
	if got := []bool{s.enter("a", now), s.enter("a", now), s.enter("a", now)}; !slices.Equal(got, []bool{true, true, false}) {
		t.Fatal("a context alone gets both slots, and no third one")
	}
	if s.enter("b", now) {
		t.Fatal("a third scan runs")
	}
	s.leave("a")
	if s.enter("a", now.Add(time.Second)) {
		t.Error("a context got its second slot again while another one waits")
	}
	if !s.enter("b", now.Add(8*time.Second)) {
		t.Error("the waiting context got no slot")
	}
	s.leave("b")
	if !s.enter("a", now.Add(time.Hour)) {
		t.Error("nobody waits any more, and the second slot stays empty")
	}
	if !s.enterLarge() || s.enterLarge() {
		t.Error("more or fewer than one large scan at a time")
	}
	s.leaveLarge()
	if !s.enterLarge() {
		t.Error("the large slot was not given back")
	}
}

func TestLimitsKeepTheNewestAndMostSevere(t *testing.T) {
	inv := &Inventory{Packages: []Package{{Name: "a", Source: "s"}, {Name: "b", Source: "s"}}, PendingFixCVEs: []PendingFix{{Package: "a"}, {Package: "b"}, {Package: "alone", CVEs: []string{"CVE-1999-0001"}}}}
	for i := range maxIDsPerSource + 5 {
		p := &inv.PendingFixCVEs[i%2]
		p.CVEs = append(p.CVEs, fmt.Sprintf("CVE-%d-%05d", 2016+i%10, 10000+i))
	}
	if n := limitChangelogs(inv); n != 5 || len(inv.PendingFixCVEs[0].CVEs)+len(inv.PendingFixCVEs[1].CVEs) != maxIDsPerSource || len(inv.PendingFixCVEs[2].CVEs) != 1 {
		t.Errorf("dropped %d", n)
	}
	for _, p := range inv.PendingFixCVEs[:2] {
		for _, id := range p.CVEs {
			if id < "CVE-2016-10050" {
				t.Errorf("%s is among the oldest and was kept", id)
			}
		}
	}
	info := map[string]cveInfo{"CVE-2020-1000": {Severity: "critical"}, "CVE-2021-1000": {Severity: "low", KEV: true}, "CVE-2022-1000": {Severity: "high"}, "CVE-2023-1000": {Severity: "high"}}
	keep := mostSevere(map[string]int{"CVE-2020-1000": 5, "CVE-2021-1000": 5, "CVE-2022-1000": 5, "CVE-2023-1000": 5}, info, 15)
	if len(keep) != 3 || keep["CVE-2022-1000"] {
		t.Errorf("kept %v", keep)
	}
	items := make([]plannedItem, maxScanItems+10)
	items[maxScanItems+9].exposed = true
	if got, left := limitItems(items); len(got) != maxScanItems || left != 10 || !got[0].exposed {
		t.Errorf("%d items, %d left out", len(got), left)
	}
	fs := make([]finding, maxHostFindings+10)
	fs[maxHostFindings+9].Severity = "critical"
	if got, left := limitFindings(fs); len(got) != maxHostFindings || left != 10 || got[0].Severity != "critical" {
		t.Errorf("%d findings, %d left out", len(got), left)
	}
}

func TestASlowScanGoesBackToTheQueue(t *testing.T) {
	r := newScanRig(t)
	limit := maxScanTime
	maxScanTime = time.Nanosecond
	t.Cleanup(func() { maxScanTime = limit })
	r.report("h", packages(1, 1, true, "", 0, 0))
	r.start("h", "s")
	payload, _ := json.Marshal(matchPayload{HostID: "h", ScanID: "s", Slow: maxSlowScans})
	if err := r.m.ProcessTask(context.Background(), asynq.NewTask(taskMatch, payload)); err != nil {
		t.Errorf("after its last turn: %v", err)
	}
	if status, note := r.state("s"); status != "failed" || note != failedMark+" "+problemInterrupted {
		t.Errorf("%s, %s", status, note)
	}
}

func TestAWebsiteFindingKeepsSomeNames(t *testing.T) {
	for n, want := range map[int]any{0: nil, maxFindingNames: nil, maxFindingNames + 7: maxFindingNames + 7} {
		w := Website{Server: "nginx", ServerNames: make([]string, n), TLS: &TLSInfo{CertPath: "/c", NotAfter: "2026-01-01T00:00:00Z"}}
		for i := range n {
			w.ServerNames[i] = fmt.Sprintf("n%d.example", i)
		}
		for _, f := range buildFindings(&Inventory{Websites: []Website{w}}, nil, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)) {
			if f.Kind != "website" {
				continue
			}
			if names := f.Data["server_names"].([]string); len(names) != min(n, maxFindingNames) || f.Data["server_names_total"] != want {
				t.Errorf("%d names: %d kept, total %v", n, len(names), f.Data["server_names_total"])
			}
		}
	}
}
