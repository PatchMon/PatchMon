package vuln

import (
	"context"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

func TestEnrichLockSkipsWhenHeldAndDedupes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	d, err := database.NewFromURL(ctx, pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	api := newFakeCVEAPI(t, true, evenKnown)
	m := &matcher{api: &cveapiClient{base: api.srv.URL, http: api.srv.Client()}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	ids := []string{"CVE-2099-10000", "CVE-2099-10001", "CVE-2099-10002", "CVE-2099-10003"}
	cl := map[string]bool{}
	for _, id := range ids {
		cl[id] = true
	}
	items := []plannedItem{{key: "pkg:deb/ubuntu/linux@1", candidate: "2", changelog: changelogSet{own: &idSet{ids: cl}}}}
	cred := credential{header: "Bearer k"}
	now := time.Now().UTC()

	holder, err := d.BeginApart(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := d.Queries.WithTx(holder).TryLockVulnEnrich(ctx); err != nil || !ok {
		t.Fatalf("holder lock: %v %v", ok, err)
	}
	start := time.Now()
	if n := m.enrichLocked(ctx, d, cred, items, now); n != 0 || api.batches.Load() != 0 {
		t.Fatalf("held lock: enriched %d with %d requests, want a skip", n, api.batches.Load())
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("enrichLocked waited %v for the lock", waited)
	}
	_ = holder.Rollback(ctx)

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { m.enrichLocked(ctx, d, cred, items, now) })
	}
	wg.Wait()
	if b := api.batches.Load(); b != 1 {
		t.Fatalf("two concurrent scans sent %d batches, want 1", b)
	}
	if n := m.enrichLocked(ctx, d, cred, items, now); n != 0 || api.batches.Load() != 1 {
		t.Fatalf("fresh ids re-sent: %d", api.batches.Load())
	}
	known, err := d.Queries.ListKnownVulnCveIDs(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(known)
	if !slices.Equal(known, []string{"CVE-2099-10000", "CVE-2099-10002"}) {
		t.Fatalf("known = %v, want only the ids cveapi returned", known)
	}
}
