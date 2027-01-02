package engine_test

import (
	"bytes"
	"cmp"
	stdctx "context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine"
	"github.com/PatchMon/PatchMon/server-source-code/ee/msp/workspace/engine/enginetest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestAWorkspaceOpensOnlyAfterItsFirstAdministrator(t *testing.T) {
	ctx := stdctx.Background()
	d := pgtest.OpenEmpty(t)
	u := databaseURLOf(t, d)
	ws, err := engine.NewWorkspaces(ctx, enginetest.NewSource(engine.Workspace{ID: "a", Address: wsA, State: engine.WorkspaceActive, DatabaseURL: u.String()}), &config.Config{DBConnectTimeout: pgtest.ConnectTimeout}, engine.Main{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(hostctx.EnableWorkspaces())
	answers := func() int {
		ws.Pools().Evict(wsA)
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = wsA
		rec := httptest.NewRecorder()
		ws.Middleware(d, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })).ServeHTTP(rec, req)
		return rec.Code
	}
	if code := answers(); code != http.StatusServiceUnavailable {
		t.Errorf("without a user: %d", code)
	}
	if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('u', 'u', 'u@example.test', 'superadmin', true, NOW())`); err != nil {
		t.Fatal(err)
	}
	if code := answers(); code != http.StatusServiceUnavailable {
		t.Errorf("with a user but without the mark: %d", code)
	}
	if _, err := d.Exec(ctx, `DELETE FROM users`); err != nil {
		t.Fatal(err)
	}
	if err := store.NewUsersStore(d).CreateFirstAdmin(ctx, &models.User{ID: "admin", Username: "admin", Email: "admin@example.test", Role: "superadmin", IsActive: true}, store.AuditEntry{Event: "setup"}); err != nil {
		t.Fatal(err)
	}
	if code := answers(); code != http.StatusOK {
		t.Errorf("after its administrator was created: %d", code)
	}
	if _, err := d.Exec(ctx, `DELETE FROM users`); err != nil {
		t.Fatal(err)
	}
	if code := answers(); code != http.StatusOK {
		t.Errorf("the mark must outlive the users: %d", code)
	}
}

func databaseURLOf(t *testing.T, d *database.DB) *url.URL {
	t.Helper()
	var name string
	if err := d.RawQueryRow(stdctx.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u
}

// spelledOtherwise is u with another name for the same server, and has read main's identity through it.
func spelledOtherwise(t *testing.T, main *database.DB, u url.URL) *url.URL {
	t.Helper()
	ctx := stdctx.Background()
	const identity = `SELECT install_id::text FROM install_identity`
	var want string
	if err := main.RawQueryRow(ctx, identity).Scan(&want); err != nil {
		t.Fatal(err)
	}
	host, others := u.Hostname(), []string(nil)
	if ip, err := netip.ParseAddr(host); err != nil {
		if others, err = net.DefaultResolver.LookupHost(ctx, host); err != nil {
			t.Fatal(err)
		}
	} else if ip.Is4() {
		others = []string{"::ffff:" + host, "localhost"}
	} else {
		others = []string{ip.StringExpanded(), "localhost"}
	}
	port := cmp.Or(u.Port(), "5432")
	for _, other := range others {
		if other == host {
			continue
		}
		u.Host = net.JoinHostPort(other, port)
		var got string
		conn, err := pgx.Connect(ctx, u.String())
		if err == nil {
			err = conn.QueryRow(ctx, identity).Scan(&got)
			_ = conn.Close(ctx)
		}
		if err == nil && got == want {
			return &u
		}
		t.Logf("%s does not lead to main's database: %v", other, err)
	}
	t.Fatalf("no other name for %s leads to main's database, tried %q", host, others)
	return nil
}

func TestMainsDatabaseUnderAnotherSpellingIsNotServed(t *testing.T) {
	ctx := stdctx.Background()
	main, own := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	for _, d := range []*database.DB{main, own} {
		if _, err := d.Exec(ctx, `INSERT INTO install_state (id, setup_completed_at) VALUES (1, NOW())`); err != nil {
			t.Fatal(err)
		}
	}
	mains := databaseURLOf(t, main)
	spelled := spelledOtherwise(t, main, *mains)
	row := func(id, address, dsn string) engine.Workspace {
		return engine.Workspace{ID: id, Address: address, State: engine.WorkspaceActive, DatabaseURL: dsn}
	}
	var log bytes.Buffer
	ws, err := engine.NewWorkspaces(ctx, enginetest.NewSource(row("m", wsA, spelled.String()), row("b", wsB, databaseURLOf(t, own).String())),
		&config.Config{DatabaseURL: mains.String(), DBConnectTimeout: pgtest.ConnectTimeout}, engine.Main{DB: main}, slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Pools().Evict(wsB) })
	if d, err := ws.Pools().GetOrCreate(ctx, wsA); d != nil || !errors.Is(err, engine.ErrWorkspaceIsMain) || strings.Contains(log.String(), "password") {
		t.Errorf("main's database under another name: %v %v %s", d != nil, err, log.String())
	}
	if d, err := ws.Pools().GetOrCreate(ctx, wsB); d != nil || !errors.Is(err, engine.ErrWorkspaceIsMain) {
		t.Errorf("a copy of main: %v %v", d != nil, err)
	}
	if _, err := own.Exec(ctx, `ALTER TABLE install_identity DISABLE TRIGGER USER; UPDATE install_identity SET install_id = gen_random_uuid()`); err != nil {
		t.Fatal(err)
	}
	ws.Pools().Evict(wsB)
	if d, err := ws.Pools().GetOrCreate(ctx, wsB); d == nil || err != nil {
		t.Errorf("a database of its own: %v %v", d != nil, err)
	}
}

func TestMoreConnectionsThanPostgresAllowsAreReported(t *testing.T) {
	ctx := stdctx.Background()
	main := pgtest.Open(t)
	var log bytes.Buffer
	src := enginetest.NewSource(row("a", wsA, engine.WorkspaceActive), row("b", wsB, engine.WorkspaceSuspended))
	load := func(each int) engine.Connections {
		t.Helper()
		log.Reset()
		t.Cleanup(hostctx.EnableWorkspaces())
		ws, err := engine.StartWorkspaces(ctx, &config.Config{MSPWorkspacesEnabled: true, DBConnectionLimit: 30, HostPoolMaxConns: each}, engine.Main{DB: main}, src, slog.New(slog.NewTextHandler(&log, nil)))
		if err != nil {
			t.Fatal(err)
		}
		c, err := ws.Connections(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := load(5); c.Needed != 40 || c.Allowed < 50 || strings.Contains(log.String(), "raise max_connections") {
		t.Errorf("enough: %+v %s", c, log.String())
	}
	if c := load(100000); c.Needed <= c.Allowed || !strings.Contains(log.String(), "raise max_connections") {
		t.Errorf("too many: %+v %s", c, log.String())
	}
}
