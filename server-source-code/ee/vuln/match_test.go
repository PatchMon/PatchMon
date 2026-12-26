package vuln

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRetryable(t *testing.T) {
	for _, code := range []string{"57014", "55P03", "40001", "40P01"} {
		if !retryable(&pgconn.PgError{Code: code}) {
			t.Errorf("SQLSTATE %s not retryable", code)
		}
	}
	if !retryable(errFetchBusy) || retryable(errNoCredentials) {
		t.Error("errFetchBusy must retry and errNoCredentials must not")
	}
}

func TestDeferScanWithoutQueueRetriesLater(t *testing.T) {
	m := &matcher{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.deferScan(context.Background(), nil, matchPayload{HostID: "h", ScanID: "s"}); !errors.Is(err, queue.ErrRetryLater) {
		t.Fatalf("err = %v, want ErrRetryLater", err)
	}
}

func TestAContextRunsOneScanAtATime(t *testing.T) {
	d := pgtest.Open(t)
	const a, b = "a.example.test", "b.example.test"
	pools := hostctxtest.PoolCache(hostctxtest.Registry(t, &hostctx.Entry{ID: "ca", Host: a, DatabaseURL: "a"}, &hostctx.Entry{ID: "cb", Host: b, DatabaseURL: "b"}),
		map[string]*database.DB{a: d, b: d})
	m := &matcher{poolCache: pools, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	scan := func(host string) error {
		payload, _ := json.Marshal(matchPayload{Host: host, HostID: "h-" + host, ScanID: "s-" + host})
		return m.ProcessTask(t.Context(), asynq.NewTask(taskMatch, payload))
	}
	scanning.Store(a, true)
	t.Cleanup(func() { scanning.Delete(a) })
	if err := scan(a); !errors.Is(err, queue.ErrRetryLater) {
		t.Errorf("a second scan of the context: %v, want it put off", err)
	}
	if err := scan(b); err != nil {
		t.Errorf("a scan of another context: %v", err)
	}
	scanning.Delete(a)
	for range 2 {
		if err := scan(a); err != nil {
			t.Errorf("a scan after the first one ended: %v", err)
		}
	}
}

// TestFetchLockWaitIgnoresStatementTimeout holds the fetch lock in one session and waits for it from a pool whose
// every session has a 300 ms statement_timeout: the waiter must give up with errFetchBusy, never SQLSTATE 57014.
func TestFetchLockWaitIgnoresStatementTimeout(t *testing.T) {
	url := os.Getenv("PATCHMON_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PATCHMON_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	sep := "?"
	if strings.Contains(url, "?") {
		sep = "&"
	}
	d, err := database.NewFromURL(ctx, url+sep+"statement_timeout=300", 4, 1, &config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var timeout string
	if err := d.RawQueryRow(ctx, "SHOW statement_timeout").Scan(&timeout); err != nil || timeout != "300ms" {
		t.Fatalf("statement_timeout = %q, %v", timeout, err)
	}
	holder, err := acquireFetchLock(ctx, d, time.Second)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	start := time.Now()
	_, err = acquireFetchLock(ctx, d, 1500*time.Millisecond)
	waited := time.Since(start)
	var pe *pgconn.PgError
	if errors.As(err, &pe) || !errors.Is(err, errFetchBusy) || !retryable(err) {
		t.Fatalf("waiter err = %v, want retryable errFetchBusy", err)
	}
	if waited < time.Second {
		t.Fatalf("waiter gave up after %v, before its 1.5 s wait", waited)
	}
	_ = holder.Rollback(ctx)
	next, err := acquireFetchLock(ctx, d, time.Second)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	_ = next.Rollback(ctx)
}

func TestMatchSplitHalvesOversizedAnswers(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct {
			Items []matchItem `json:"items"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		var res matchResponse
		for _, it := range body.Items {
			size := 300
			if it.Ref == "huge" {
				size = 4096
			}
			res.Results = append(res.Results, matchResult{Ref: it.Ref, Status: "ok", Vulnerabilities: []matchHit{{VulnID: "CVE-2026-0001", MatchedRange: strings.Repeat("x", size)}}})
		}
		_ = json.NewEncoder(w).Encode(res)
	}))
	defer srv.Close()
	m := &matcher{api: &cveapiClient{base: srv.URL, http: srv.Client(), respLimit: 1500}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	items := []matchItem{{Ref: "a"}, {Ref: "b"}, {Ref: "c"}, {Ref: "huge"}}
	got, err := m.matchSplit(context.Background(), credential{}, "/v1/match/packages", items)
	if err != nil {
		t.Fatal(err)
	}
	refs := map[string]bool{}
	for _, r := range got {
		refs[r.Ref] = true
	}
	if !refs["a"] || !refs["b"] || !refs["c"] || refs["huge"] || calls < 4 {
		t.Fatalf("refs = %v after %d calls", refs, calls)
	}
}

func TestUnmanagedOwnersEachGetRows(t *testing.T) {
	inv := testInventory()
	inv.Unmanaged = []Unmanaged{
		{Path: "/usr/local/bin/b", PID: 7, Kind: "go", PURLs: []string{"pkg:golang/stdlib@1.25.6"}},
		{Path: "/usr/local/bin/a", PID: 42, Kind: "go", PURLs: []string{"pkg:golang/stdlib@1.25.6"}},
		{Path: "/usr/local/bin/a", PID: 43, Kind: "go", PURLs: []string{"pkg:golang/stdlib@1.25.6"}},
	}
	items := planItems(inv)
	n := 0
	for _, it := range items {
		if it.key == "pkg:golang/stdlib@1.25.6" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("stdlib planned %d times, want one lookup", n)
	}
	rows := classify(items, map[string][]cachedHit{"pkg:golang/stdlib@1.25.6": {{ID: "CVE-2026-7", Fixed: []string{"1.25.7"}}}}, "", nil)
	paths := map[string]vulnRow{}
	for _, r := range rows {
		if r.CVE == "CVE-2026-7" {
			paths[r.SourcePkg] = r
		}
	}
	if len(paths) != 2 || !paths["/usr/local/bin/a"].Exposed || paths["/usr/local/bin/b"].Exposed {
		t.Fatalf("rows per owner: %+v", paths)
	}
	for _, f := range buildFindings(inv, rows, time.Now()) {
		if f.Kind == "unmanaged" && f.Data["cves"] != 1 {
			t.Errorf("%s: cves = %v", f.Ref, f.Data["cves"])
		}
	}
}

func TestClassifyDropsUnknownChangelogIDs(t *testing.T) {
	inv := testInventory()
	inv.PendingFixCVEs = []PendingFix{{Package: "libssl3t64", CandidateVersion: "3.0.13-0ubuntu3.16", CVEs: []string{"CVE-2026-0002", "CVE-2099-99999"}}}
	rows := classify(planItems(inv), map[string][]cachedHit{}, "", map[string]bool{"CVE-2026-0002": true})
	got := map[string]bool{}
	for _, r := range rows {
		got[r.CVE] = true
	}
	if !got["CVE-2026-0002"] || got["CVE-2099-99999"] {
		t.Fatalf("rows = %v", got)
	}
}

func TestClassifyFixedAtOrBelowInstalledIsUnconfirmed(t *testing.T) {
	inv := testInventory()
	inv.PendingFixCVEs = nil
	hits := map[string][]cachedHit{"pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?distro=noble": {{ID: "CVE-2026-5", Fixed: []string{"3.0.13-0ubuntu3.1"}}}}
	for _, r := range classify(planItems(inv), hits, "", nil) {
		if r.CVE == "CVE-2026-5" && r.Status != statusUnconfirmed {
			t.Fatalf("status = %s", r.Status)
		}
	}
}
