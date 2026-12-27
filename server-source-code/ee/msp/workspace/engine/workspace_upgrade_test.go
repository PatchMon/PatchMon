package engine

import (
	"bytes"
	stdctx "context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type rowsOf []Workspace

func (r rowsOf) Workspaces(stdctx.Context) ([]Workspace, error) { return r, nil }

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

const publicSchema = 63 // the newest core migration in 2.1.8

// databaseOf218 is a new database at the schema of 2.1.8.
func databaseOf218(t *testing.T) string {
	t.Helper()
	ctx := stdctx.Background()
	u, err := url.Parse(pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/patchmon_test_ws_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	name := pgx.Identifier{u.Path[1:]}.Sanitize()
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	m, err := migrate.Open(u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Migrate(publicSchema); err != nil {
		t.Fatal(err)
	}
	return u.String()
}

func TestAWorkspaceDuringItsUpgrade(t *testing.T) {
	ctx := stdctx.Background()
	hosts := []string{"active.example.test", "stopped.example.test"}
	var rows rowsOf
	var hold *pgx.Conn
	for i, host := range hosts {
		dbURL := databaseOf218(t)
		conn, err := pgx.Connect(ctx, dbURL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO users (id, username, email, role, is_active, updated_at, password_hash) VALUES ('u', 'u', 'u@example.test', 'superadmin', true, NOW(), 'x')`); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			hold = conn
		} else {
			_ = conn.Close(ctx)
		}
		rows = append(rows, Workspace{ID: host, Address: host, State: []WorkspaceState{WorkspaceActive, WorkspaceSuspended}[i], DatabaseURL: dbURL})
	}
	active, stopped := hosts[0], hosts[1]
	mainDB := pgtest.OpenEmpty(t)
	var logs lockedBuffer
	ws, err := NewWorkspaces(ctx, rows, &config.Config{DBConnectTimeout: pgtest.ConnectTimeout, HostPoolMaxConns: 2, HostPoolMinConns: 1}, Main{DB: mainDB}, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hostctx.EnableWorkspaces())
	t.Cleanup(func() { ws.pools.Evict(active) })
	// The upgrade changes hosts, so it runs and waits as long as this is held.
	gate, err := hold.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Close(ctx) })
	if _, err := gate.Exec(ctx, `LOCK TABLE hosts IN ACCESS SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	h := ws.Middleware(mainDB, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(hostctx.KindOf(r.Context()).String()))
	}))
	send := func(host, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		req.Host = host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- send(active, http.MethodPost, "/api/v1/patching/runs/r/output") }()
	if rec := send(active, http.MethodGet, "/api/v1/hosts"); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" || !strings.Contains(rec.Body.String(), `"code":"upgrading"`) {
		t.Errorf("a page: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	if rec := send(active, http.MethodGet, "/health"); rec.Code != http.StatusOK || rec.Body.String() != "main" {
		t.Errorf("health: %d %s", rec.Code, rec.Body)
	}
	if rec := send(stopped, http.MethodGet, "/health"); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "host_not_found") {
		t.Errorf("a suspended workspace: %d %s", rec.Code, rec.Body)
	}
	if rec := send("patch.example.test", http.MethodGet, "/api/v1/hosts"); rec.Body.String() != "main" {
		t.Errorf("main: %d %s", rec.Code, rec.Body)
	}
	select {
	case rec := <-result:
		t.Fatalf("the agent's result did not wait: %d %s", rec.Code, rec.Body)
	default:
	}
	if err := gate.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if rec := <-result; rec.Code != http.StatusOK || rec.Body.String() != "workspace" {
		t.Errorf("the agent's result after the upgrade: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(logs.String(), "not served") {
		t.Errorf("an upgrade is logged as a failure: %s", logs.String())
	}

	suspended, err := ws.Registry().Suspended(ctx)
	if err != nil || len(suspended) != 1 || suspended[0].Host != stopped || suspended[0].Identity() == "" {
		t.Fatalf("suspended: %v %v", suspended, err)
	}
	if a := ws.Registry().Active(); len(a) != 1 || a[0].Host != active {
		t.Errorf("active: %v", a)
	}
	ws.pools.UpgradeAll(ctx, suspended, func(r hostctx.UpgradeResult) {
		if r.Err != nil || r.UpToDate || r.From != publicSchema {
			t.Errorf("upgrade of the suspended one: %+v", r)
		}
	})
	if done, err := migrate.UpToDate(ctx, suspended[0].DatabaseURL); err != nil || !done {
		t.Errorf("suspended after the upgrade: %v %v", done, err)
	}
	if rec := send(stopped, http.MethodGet, "/"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("an upgrade opened a suspended workspace: %d", rec.Code)
	}
}
