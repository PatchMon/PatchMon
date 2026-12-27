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
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/jackc/pgx/v5"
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

// TestFetchLockWaitIgnoresStatementTimeout holds the fetch lock in one session and waits for it from a pool whose
// every session has a 300 ms statement_timeout: the waiter must outlast that timeout and get the lock, never SQLSTATE 57014.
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
	d, err := database.NewFromURL(ctx, url+sep+"statement_timeout=300", 1, 1, &config.Config{})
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
	if _, err := acquireFetchLock(ctx, d, 0); !errors.Is(err, errFetchBusy) || !retryable(err) {
		t.Fatalf("waiter err = %v, want retryable errFetchBusy", err)
	}
	if _, err := holder.Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}

	watch, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = watch.Close(ctx) }()
	type result struct {
		tx  pgx.Tx
		err error
	}
	waiter := make(chan result, 1)
	go func() {
		tx, err := acquireFetchLock(ctx, d, time.Minute)
		waiter <- result{tx, err}
	}()
	for waited := false; !waited; time.Sleep(20 * time.Millisecond) {
		select {
		case r := <-waiter:
			t.Fatalf("the waiter ended while the lock was held: %v", r.err)
		default:
		}
		if err := watch.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND pid <> pg_backend_pid()
			AND state = 'idle in transaction' AND query LIKE '%TryLockVulnFetch%' AND clock_timestamp() - xact_start > interval '600 ms')`).Scan(&waited); err != nil {
			t.Fatal(err)
		}
	}
	_ = holder.Rollback(ctx)
	r := <-waiter
	if r.err != nil {
		t.Fatalf("acquire after release: %v", r.err)
	}
	_ = r.tx.Rollback(ctx)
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
