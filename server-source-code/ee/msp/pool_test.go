package msp_test

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

func (o *owner) scoped(ctx context.Context) context.Context {
	return clientscope.With(ctx, clientscope.Scope{ClientID: o.clientID, Role: "readonly", UserID: o.userID})
}

func clientDB(t *testing.T, r *rig, o *owner) *database.DB {
	t.Helper()
	d, err := r.hook.ClientDB(o.scoped(t.Context()), r.d)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// seen returns the backend that served o and the names of the hosts it showed.
func seen(ctx context.Context, d *database.DB, o *owner) (pid int, names string, err error) {
	err = d.RawQueryRow(o.scoped(ctx), `SELECT pg_backend_pid(), COALESCE(string_agg(DISTINCT friendly_name, ','), '') FROM hosts`).Scan(&pid, &names)
	return pid, names, err
}

func mustSee(t *testing.T, d *database.DB, o *owner) int {
	t.Helper()
	pid, names, err := seen(t.Context(), d, o)
	if err != nil || names != o.mark+"-host" {
		t.Fatalf("%s sees %q (%v)", o.mark, names, err)
	}
	return pid
}

func TestOneConnectionServesClientsInTurn(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	msp.OneConnection(r.hook)
	d := clientDB(t, r, r.alpha)

	first := mustSee(t, d, r.alpha)
	if got := mustSee(t, d, r.beta); got != first {
		t.Fatalf("the second client got backend %d, not the reused %d, so this test proves nothing", got, first)
	}

	t.Run("after a cancelled request", func(t *testing.T) {
		before := mustSee(t, d, r.alpha)
		ctx, cancel := context.WithTimeout(r.alpha.scoped(t.Context()), 100*time.Millisecond)
		defer cancel()
		if _, err := d.Exec(ctx, `SELECT pg_sleep(10)`); err == nil {
			t.Fatal("the query was not cancelled")
		}
		if after := mustSee(t, d, r.beta); after == before {
			t.Error("a cancelled connection was kept")
		}
	})

	t.Run("after a panic inside a transaction", func(t *testing.T) {
		panics := func(w http.ResponseWriter, req *http.Request) {
			tx, err := hostctx.DBFromContext(req.Context()).Begin(req.Context())
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = tx.Rollback(req.Context()) }()
			if _, err := tx.Exec(req.Context(), `SET LOCAL work_mem = '32MB'`); err != nil {
				t.Error(err)
			}
			panic("handler failed")
		}
		h := miniRouter(r, r.alpha, panics)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/hosts/options", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("panic answered %d", rec.Code)
		}
		mustSee(t, d, r.beta)
	})

	t.Run("after a failed reset", func(t *testing.T) {
		msp.ResetPools(r.hook)
		msp.BreakReset(r.hook)
		d := clientDB(t, r, r.alpha)
		before := mustSee(t, d, r.alpha)
		if after := mustSee(t, d, r.beta); after == before {
			t.Error("a connection that could not be cleared was kept")
		}
	})
}

func TestClientConnectionsRunWithoutJIT(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`DO $$ BEGIN EXECUTE format('ALTER DATABASE %I SET jit = on', current_database()); END $$`)
	msp.OneConnection(r.hook)
	d, backend := clientDB(t, r, r.alpha), 0
	for use, o := range []*owner{r.alpha, r.beta} {
		var pid int
		var now, byDefault string
		if err := d.RawQueryRow(o.scoped(t.Context()), `SELECT pg_backend_pid(), setting, reset_val FROM pg_catalog.pg_settings WHERE name = 'jit'`).Scan(&pid, &now, &byDefault); err != nil {
			t.Fatal(err)
		}
		if use == 1 && pid != backend || byDefault != "on" {
			t.Fatalf("use %d: backend %d after %d, jit is %s by default, so this test proves nothing", use+1, pid, backend, byDefault)
		}
		if backend = pid; now != "off" {
			t.Errorf("use %d: jit is %s", use+1, now)
		}
	}
}

func miniRouter(r *rig, o *owner, h http.HandlerFunc) http.Handler {
	m := chi.NewRouter()
	m.Use(middleware.Recovery(slog.New(slog.NewTextHandler(io.Discard, nil))))
	m.Group(func(g chi.Router) {
		g.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				ctx := context.WithValue(req.Context(), middleware.UserIDKey, o.userID)
				next.ServeHTTP(w, req.WithContext(context.WithValue(ctx, middleware.UserRoleKey, models.RoleMSPClient)))
			})
		})
		g.Use(middleware.ClientScope(r.hook, r.d))
		g.Get("/api/v1/hosts/options", h)
	})
	return m
}

func TestClientsAtTheSameTimeSeeOnlyTheirOwn(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	d := clientDB(t, r, r.alpha)
	var wg sync.WaitGroup
	for i := range 40 {
		o := []*owner{r.alpha, r.beta}[i%2]
		wg.Go(func() {
			for range 10 {
				if _, names, err := seen(t.Context(), d, o); err != nil || names != o.mark+"-host" {
					t.Errorf("%s sees %q (%v)", o.mark, names, err)
				}
				body := r.do(o.token, http.MethodGet, "/api/v1/hosts/options", "").Body.String()
				if !strings.Contains(body, o.mark) || leaks(body, []string{"alphamark", "betamark"}) != leaks(body, []string{o.mark}) {
					t.Errorf("%s got %s", o.mark, body)
				}
			}
		})
	}
	wg.Wait()
}

func TestClientConnectionReachesNothingButItsViews(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	d := clientDB(t, r, r.alpha)
	ctx := r.alpha.scoped(t.Context())

	if _, err := d.Exec(t.Context(), `SELECT 1`); err == nil {
		t.Error("a request without a client got a connection")
	}
	for _, sql := range []string{
		`SELECT count(*) FROM public.hosts`, `SELECT count(*) FROM public.users`, `SELECT count(*) FROM public.mv_package_stats`, `SELECT count(*) FROM public.msp_clients`,
		`SELECT count(*) FROM user_sessions`, `SELECT count(*) FROM alerts`, `SELECT count(*) FROM docker_containers`,
		`UPDATE hosts SET friendly_name = 'x'`, `DELETE FROM hosts`, `SELECT id FROM hosts FOR UPDATE`, `UPDATE public.hosts SET friendly_name = 'x'`,
		`INSERT INTO host_groups (id, name, created_at, updated_at) VALUES ('x', 'x', now(), now())`, `CREATE TABLE public.x (a int)`,
	} {
		if _, err := d.Exec(ctx, sql); err == nil {
			t.Errorf("allowed on the client connection: %s", sql)
		}
	}
	var n int
	err := r.d.RawQueryRow(t.Context(), `SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND p.prosecdef AND has_function_privilege('patchmon_client', p.oid, 'EXECUTE')`).Scan(&n)
	if err != nil || n != 0 {
		t.Errorf("%d SECURITY DEFINER functions are callable by client users (%v)", n, err)
	}
	if got := r.do(r.alpha.token, http.MethodGet, "/api/v1/hosts/options", "").Body.String(); !strings.Contains(got, "alphamark-host") {
		t.Errorf("the client's own page stopped working: %s", got)
	}
}

func TestSchemaChangesStayHiddenFromClients(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`ALTER TABLE hosts ADD COLUMN new_text TEXT NOT NULL DEFAULT 'privatemark', ADD COLUMN new_null TEXT DEFAULT 'privatemark', ADD COLUMN new_json JSONB NOT NULL DEFAULT '{"k": "privatemark"}',
		ADD COLUMN new_number INT NOT NULL DEFAULT 42, ADD COLUMN new_list TEXT[] NOT NULL DEFAULT '{privatemark}', ADD COLUMN new_time TIMESTAMPTZ NOT NULL DEFAULT now(), ADD COLUMN new_id UUID NOT NULL DEFAULT gen_random_uuid()`)
	r.exec(`INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, reported_at)
		SELECT id, 'privatemark', 'privatemark', '9', 'VMID', 'privatemark', 'privatemark', now() FROM hosts`)
	r.exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at)
		SELECT 'guest-' || id, id, '4242', 'privatemark', 'vm', 'running', now(), now() FROM hosts`)
	r.exec(`INSERT INTO host_hypervisor_links (host_id, guest_id, method, created_at, updated_at) SELECT id, 'guest-' || id, 'uuid', now(), now() FROM hosts`)
	d := clientDB(t, r, r.alpha)
	ctx := r.alpha.scoped(t.Context())
	var hosts, number int
	var row string
	if err := d.RawQueryRow(ctx, `SELECT count(*), max(new_number), string_agg(to_jsonb(hosts)::text, ' ') FROM hosts`).Scan(&hosts, &number, &row); err != nil {
		t.Fatal(err)
	}
	if hosts != 2 || number != 0 || leaks(row, []string{private}) != "" {
		t.Errorf("new columns reached the client: %d hosts, number %d, %s", hosts, number, leaks(row, []string{private}))
	}
	if _, err := d.Exec(ctx, `SELECT new_id FROM hosts`); err == nil {
		t.Error("a column whose type has no blank value is visible")
	}
	for _, table := range []string{"hypervisors", "hypervisor_guests", "host_hypervisor_links"} {
		var n int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows, %v", table, n, err)
		}
	}
	for _, table := range []string{"guest_jobs", "guest_snapshots", "patch_run_steps"} {
		if _, err := d.Exec(ctx, `SELECT 1 FROM `+table); err == nil {
			t.Errorf("a client user's connection can read %s", table)
		}
	}
	for path, total := range map[string]int{"": 2, "&search=4242": 0, "&hypervisor=privatemark": 0, "&guest_kind=vm": 0, "&guest_kind=none": 2} {
		rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/dashboard/hosts?limit=50"+path, "")
		if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), `"friendly_name"`) != total || leaks(rec.Body.String(), []string{private}) != "" {
			t.Errorf("hosts page%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	for _, host := range r.alpha.hosts[:2] {
		if rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/dashboard/hosts/"+host, ""); rec.Code != http.StatusOK || leaks(rec.Body.String(), []string{private}) != "" {
			t.Errorf("the page of a host: %d %s", rec.Code, leaks(rec.Body.String(), []string{private}))
		}
	}
}

func TestRemovedColumnClosesClientLogins(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	r.exec(`ALTER TABLE hosts DROP COLUMN selinux_status`)
	if rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/hosts/options", ""); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a view that cannot be built answered %d, want 503", rec.Code)
	}
}

func TestConnectionThroughAPoolerIsRefused(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	direct := connString(t, r.d)
	proxied := handshakeChanger(t, direct)
	d, err := database.NewFromURL(t.Context(), proxied, 2, 0, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if st, err := msp.GetLoginState(t.Context(), d); err != nil || st.State != "unsupported" || !strings.Contains(st.Message, "pooler") {
		t.Errorf("state behind a pooler: %+v %v", st, err)
	}
	hook := msp.NewScopeHook(nil)
	defer msp.ResetPools(hook)
	if _, err := hook.ClientDB(r.alpha.scoped(t.Context()), d); err == nil {
		t.Error("a client connection opened behind a pooler")
	}
	if st, err := msp.GetLoginState(t.Context(), r.d); err != nil || st.State != "ready" {
		t.Errorf("state on a direct connection: %+v %v", st, err)
	}
}

func connString(t *testing.T, d *database.DB) string {
	t.Helper()
	tx, err := d.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	c := tx.Conn().Config()
	u := url.URL{Scheme: "postgres", User: url.UserPassword(c.User, c.Password), Host: net.JoinHostPort(c.Host, fmt.Sprint(c.Port)), Path: "/" + c.Database, RawQuery: "sslmode=disable"}
	return u.String()
}

// handshakeChanger passes a connection through but reports another backend PID, as PgBouncer does.
func handshakeChanger(t *testing.T, target string) string {
	t.Helper()
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	backend := u.Host
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = client.Close() }()
				srv, err := net.Dial("tcp", backend)
				if err != nil {
					return
				}
				defer func() { _ = srv.Close() }()
				go func() { _, _ = io.Copy(srv, client) }()
				for {
					head := make([]byte, 5)
					if _, err := io.ReadFull(srv, head); err != nil {
						return
					}
					body := make([]byte, binary.BigEndian.Uint32(head[1:])-4)
					if _, err := io.ReadFull(srv, body); err != nil {
						return
					}
					if head[0] == 'K' {
						binary.BigEndian.PutUint32(body, binary.BigEndian.Uint32(body)+1)
					}
					if _, err := client.Write(slices.Concat(head, body)); err != nil {
						return
					}
				}
			}()
		}
	}()
	u.Host = ln.Addr().String()
	return u.String()
}
