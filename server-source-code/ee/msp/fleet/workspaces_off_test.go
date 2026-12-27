package fleet

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestNothingOfWorkspacesWhenTheyAreOff(t *testing.T) {
	t.Run("plain", func(t *testing.T) {
		t.Setenv("MSP_WORKSPACES_ENABLED", "false")
		n := newNode(t, "plain", "core", "msp")
		nothingOfWorkspaces(t, n, n.d, n.token, nil, config.Config{})
	})
	t.Run("Cloud", func(t *testing.T) {
		s := newSharedServer(t, 1, "core", "msp")
		c := s.contexts[0]
		nothingOfWorkspaces(t, s.node, c.d, c.token, c.in(), config.Config{RegistryDatabaseURL: "postgresql://registry"})
	})
}

func nothingOfWorkspaces(t *testing.T, n *node, d *database.DB, token string, in map[string]string, cfg config.Config) {
	ctx := context.Background()
	ws, err := engine.StartWorkspaces(ctx, &cfg, engine.Main{DB: d}, workspace.NewSource(d, &cfg), testLog)
	if err != nil || ws != nil || hostctx.ProcessMode() != hostctx.ModePlain {
		t.Fatalf("started: %v %v %v", ws != nil, err, hostctx.ProcessMode())
	}

	var table uint32
	if err := d.RawQueryRow(ctx, `SELECT 'msp_workspaces'::regclass::oid`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	hold, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `LOCK TABLE msp_workspaces IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	// Whoever reads the table now waits, and is seen waiting.
	waits := func() bool {
		var waiting int
		if err := n.d.RawQueryRow(ctx, `SELECT COUNT(*) FROM pg_locks WHERE NOT granted AND relation = $1`, table).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		return waiting > 0
	}
	untouched := func(what string, do func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); do() }()
		for {
			select {
			case <-done:
				return
			case <-time.After(200 * time.Millisecond):
				if waits() {
					_ = hold.Rollback(ctx)
					<-done
					t.Fatalf("%s reads the list of workspaces", what)
				}
			}
		}
	}
	ask := func(method, path string) (out reply) {
		t.Helper()
		untouched(method+" "+path, func() { out = n.request(method, path, token, map[string]any{}, in) })
		return out
	}

	const all = "/msp/workspaces"
	for _, rt := range []string{"GET ", "POST ", "GET /w1", "DELETE /w1", "POST /w1/suspend", "POST /w1/resume", "POST /w1/continue", "POST /w1/release", "POST /w1/first-password", "POST /address-checks", "GET /address-checks/c1"} {
		method, path, _ := strings.Cut(rt, " ")
		if out := ask(method, all+path); out.status != http.StatusNotFound || out.code() != "not_found" {
			t.Errorf("%s %s: %d %s", method, path, out.status, out.body)
		}
	}
	unknown := ask("GET", "/msp/no-such-page")
	if out := ask("GET", strings.TrimPrefix(engine.AddressCheckPath, "/api/v1")+"c1"); out.status != unknown.status || string(out.body) != string(unknown.body) {
		t.Errorf("an address check: %d %s", out.status, out.body)
	}

	asked := []string{}
	err = chi.Walk(n.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		path, isAPI := strings.CutPrefix(route, "/api/v1")
		if strings.Contains(route, all) && route != "/api/v1"+all && route != "/api/v1"+all+"/*" {
			t.Errorf("a route is there: %s %s", method, route)
		}
		if method != http.MethodGet || !isAPI || path == all || strings.ContainsAny(path, "{*") {
			return nil
		}
		asked = append(asked, path)
		if out := ask(method, path); strings.Contains(strings.ToLower(string(out.body)), "workspace") {
			t.Errorf("%s speaks of workspaces: %s", path, out.body)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/license/entitlements", "/fleet/clients", "/fleet/clients.csv", "/fleet/client-totals", "/hosts", "/settings"} {
		if !slices.Contains(asked, path) && !slices.Contains(asked, path+"/") {
			t.Errorf("%s was not asked, only %q", path, asked)
		}
	}
	if out := ask("GET", "/fleet/client-totals"); out.status != http.StatusOK && in == nil {
		t.Errorf("the table of all clients: %d %s", out.status, out.body)
	}

	read := make(chan struct{})
	go func() {
		defer close(read)
		_, _ = d.Exec(ctx, `SELECT 1 FROM msp_workspaces`)
	}()
	for seen := time.Now(); !waits(); time.Sleep(20 * time.Millisecond) {
		if time.Since(seen) > 20*time.Second {
			t.Fatal("a read of the table is not noticed, so this test proves nothing")
		}
	}
	_ = hold.Rollback(ctx)
	<-read
}
