package msp_test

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
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type licensedHook struct{ clientscope.Hook }

func (licensedHook) Licensed(context.Context) bool { return true }

// seedSameIDs gives every database the same client, user, group and host IDs; only the names differ.
func seedSameIDs(t *testing.T, d *database.DB, mark string) {
	t.Helper()
	for _, sql := range []string{
		`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('user', '` + mark + `-user', '` + mark + `@example.com', '` + models.RoleMSPClient + `', TRUE, now())`,
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('group', '` + mark + `-group', now())`,
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at) VALUES ('host', '` + mark + `-host', 'ubuntu', '24.04', 'api', 'key', now())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('member', 'host', 'group')`,
		`INSERT INTO msp_clients (id, name) VALUES ('client', '` + mark + `-client')`,
		`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ('group', 'client')`,
		`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ('user', 'client', 'readonly')`,
	} {
		if _, err := d.Exec(t.Context(), sql); err != nil {
			t.Fatalf("%v in %s", err, sql)
		}
	}
}

func TestDatabasesWithTheSameIDsNeverCross(t *testing.T) {
	useOwnRole(t)
	dbs := map[string]*database.DB{}
	for _, mark := range []string{"firstmark", "secondmark"} {
		d, _ := installAs(t, "")
		admin(t, wantState(t, d, msp.EnsureRole, "needs_admin").SQL)
		wantState(t, d, msp.EnsureRole, "ready")
		seedSameIDs(t, d, mark)
		dbs[mark] = d
	}
	hook := licensedHook{msp.NewScopeHook(nil)}
	t.Cleanup(func() { msp.ResetPools(hook.Hook) })

	m := chi.NewRouter()
	m.Use(middleware.Recovery(slog.New(slog.NewTextHandler(io.Discard, nil))))
	m.Group(func(g chi.Router) {
		g.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := hostctx.WithDB(r.Context(), dbs[r.Header.Get("X-Mark")])
				ctx = context.WithValue(ctx, middleware.UserIDKey, "user")
				next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, middleware.UserRoleKey, models.RoleMSPClient)))
			})
		})
		g.Use(middleware.ClientScope(hook, &hostctx.DBResolver{}))
		g.Get("/api/v1/hosts/options", func(w http.ResponseWriter, r *http.Request) {
			var names string
			err := hostctx.DBFromContext(r.Context()).RawQueryRow(r.Context(), `SELECT (SELECT string_agg(friendly_name, ',') FROM hosts) || ' ' || (SELECT name FROM msp_clients)
				|| ' ' || (SELECT username FROM users) || ' ' || (SELECT name FROM host_groups)`).Scan(&names)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, names)
		})
	})
	check := func(mark string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts/options", nil)
		req.Header.Set("X-Mark", mark)
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		want := strings.ReplaceAll("%-host %-client %-user %-group", "%", mark)
		if rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("%s: %d %q, want %q", mark, rec.Code, rec.Body.String(), want)
		}
	}
	for range 5 {
		check("firstmark")
		check("secondmark")
	}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			for range 10 {
				check([]string{"firstmark", "secondmark"}[i%2])
			}
		})
	}
	wg.Wait()
	if n := msp.PoolCount(hook.Hook); n != 2 {
		t.Errorf("%d client pools for two databases", n)
	}

	ctx := clientscope.With(t.Context(), clientscope.Scope{ClientID: "client", Role: "readonly", UserID: "user"})
	first := dbs["firstmark"]
	again := connString(t, first)
	old, err := hook.ClientDB(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	first.Close()
	if n := msp.PoolCount(hook.Hook); n != 1 {
		t.Errorf("%d client pools after one database was closed", n)
	}
	if old.Health(ctx) == nil {
		t.Error("the client pool outlived its database")
	}
	if _, err := hook.ClientDB(ctx, first); !errors.Is(err, database.ErrClosed) {
		t.Errorf("client pool on a closed database: %v", err)
	}
	check("secondmark")
	replaced, err := database.NewFromURL(t.Context(), again, 4, 0, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(replaced.Close)
	dbs["firstmark"] = replaced
	check("firstmark")
	check("secondmark")
}

func TestAContextFromARegistryIsRefusedForNow(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	ctx := hostctx.WithEntry(r.alpha.scoped(t.Context()), &hostctx.Entry{Host: "a.example.com"})
	if _, err := r.hook.ClientDB(ctx, r.d); err == nil {
		t.Error("a client pool opened for a context from a registry")
	}
	if s, err := r.hook.Lookup(ctx, nil, r.alpha.userID); s != nil || err != nil {
		t.Errorf("lookup in a context: %+v %v", s, err)
	}
	for _, tc := range []struct {
		where string
		ctx   context.Context
		has   bool
		role  string
	}{{"in a context", ctx, false, "user"}, {"on its own", t.Context(), true, models.RoleMSPClient}} {
		if has, err := r.hook.HasClients(tc.ctx, r.d.RawQueryRow); err != nil || has != tc.has {
			t.Errorf("clients %s: %v %v, want %v", tc.where, has, err, tc.has)
		}
		u := &models.User{ID: uuid.NewString(), Username: "new " + tc.where, Email: uuid.NewString() + "@example.com", Role: "user", IsActive: true}
		if err := store.NewUsersStore(r.d).Create(tc.ctx, u); err != nil {
			t.Fatal(err)
		}
		var role string
		if err := r.d.RawQueryRow(t.Context(), `SELECT role FROM users WHERE id = $1`, u.ID).Scan(&role); err != nil || role != tc.role {
			t.Errorf("a self-made account %s is %q %v, want %q", tc.where, role, err, tc.role)
		}
	}
	for name, f := range map[string]func(context.Context, *database.DB) (msp.LoginState, error){"loginState": msp.GetLoginState, "ensureRole": msp.EnsureRole} {
		if st, err := f(ctx, r.d); err != nil || st.State != "unsupported" {
			t.Errorf("%s in a context: %+v %v", name, st, err)
		}
	}
}

// On main client users see their own hosts, as on a plain install. In a workspace every route is closed to them.
func TestClientUsersOnAServerWithWorkspaces(t *testing.T) {
	own := pgtest.OpenEmpty(t)
	r := newRig(t, rigOptions{modules: allModules, noRole: true, workspace: own})
	checkSessionRoutes(t, r)
	if st, err := msp.EnsureRole(r.main, r.d); err != nil || st.State != "ready" {
		t.Fatalf("client role on main: %+v %v", st, err)
	}
	if st, err := msp.EnsureRole(hostctx.WithEntry(t.Context(), &hostctx.Entry{ID: "a", Host: workspaceAddress}), own); err != nil || st.State != "unsupported" {
		t.Errorf("client role in a workspace: %+v %v", st, err)
	}
	open := msp.ClientRoutes()
	send := func(host, token, method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "a.example.com"
		if host != "" {
			req.Header.Set("X-Forwarded-Host", host)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		return rec
	}
	for host, d := range map[string]*database.DB{"": r.d, workspaceAddress: own} {
		exec := func(sql string, args ...any) {
			t.Helper()
			if _, err := d.Exec(t.Context(), sql, args...); err != nil {
				t.Fatalf("%v in %s", err, sql)
			}
		}
		exec(`INSERT INTO install_state (id, setup_completed_at) VALUES (1, now()) ON CONFLICT DO NOTHING`)
		exec(`INSERT INTO users (id, username, email, role, is_active, updated_at, password_hash) VALUES ('client-user', 'clientuser', 'client@example.test', 'readonly', true, now(), $1)`, r.hash)
		var out struct{ Token string }
		rec := send(host, "", http.MethodPost, "/api/v1/auth/login", `{"username":"clientuser","password":"`+testPassword+`"}`)
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("%q sign in: %d %s", host, rec.Code, rec.Body)
		}
		exec(`INSERT INTO msp_clients (id, name) VALUES ('client', 'Client')`)
		exec(`UPDATE users SET role = $1 WHERE id = 'client-user'`, models.RoleMSPClient)
		exec(`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ('client-user', 'client', 'readonly')`)
		exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('group', 'group', now())`)
		exec(`INSERT INTO msp_client_groups (host_group_id, client_id) VALUES ('group', 'client')`)
		for _, id := range []string{"theirs", "strangers"} {
			exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at) VALUES ($1, $1, 'ubuntu', '24.04', $1, $1, now())`, id)
		}
		exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('member', 'theirs', 'group')`)
		exec(`INSERT INTO users (id, username, email, role, is_active, updated_at, password_hash) VALUES ('staff', 'staff', 'staff@example.test', 'superadmin', true, now(), $1)`, r.hash)
		var staff struct{ Token string }
		if err := json.Unmarshal(send(host, "", http.MethodPost, "/api/v1/auth/login", `{"username":"staff","password":"`+testPassword+`"}`).Body.Bytes(), &staff); err != nil || staff.Token == "" {
			t.Fatalf("%q staff cannot sign in: %v", host, err)
		}
		made := send(host, staff.Token, http.MethodPost, "/api/v1/msp/clients", `{"name":"New"}`)
		if want := map[string]int{"": http.StatusCreated, workspaceAddress: http.StatusPaymentRequired}[host]; made.Code != want {
			t.Errorf("%q new client: %d %s, want %d", host, made.Code, made.Body, want)
		}
		claims := jwt.MapClaims{}
		key := func(*jwt.Token) (any, error) { return []byte(os.Getenv("JWT_SECRET")), nil }
		if _, err := jwt.ParseWithClaims(out.Token, claims, key); err != nil {
			t.Fatal(err)
		}
		claims["role"] = models.RoleMSPClient
		token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(os.Getenv("JWT_SECRET")))
		if err != nil {
			t.Fatal(err)
		}
		hosts := send(host, token, http.MethodGet, "/api/v1/hosts/options", "")
		if seen := hosts.Code == http.StatusOK && strings.Contains(hosts.Body.String(), "theirs"); seen != (host == "") || strings.Contains(hosts.Body.String(), "strangers") {
			t.Errorf("%q hosts of a client user: %d %s", host, hosts.Code, hosts.Body)
		}
		closed, served := 0, 0
		for _, k := range walk(t, r) {
			method, path := k[0], fill(k[1], "x")
			if anon := send(host, "", method, path, "{}"); anon.Code != http.StatusUnauthorized || strings.TrimSpace(anon.Body.String()) != `{"error":"Unauthorized"}` {
				continue
			}
			exec(`UPDATE user_sessions SET is_revoked = false`)
			rec := send(host, token, method, path, "{}")
			refused := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), `"code":"client_scope"`)
			_, allowed := open[k]
			if refused == (host == "" && allowed) {
				t.Errorf("%q %s %s: %d %s", host, method, path, rec.Code, rec.Body)
			}
			if refused {
				closed++
			} else {
				served++
			}
		}
		if closed+served < 250 || host == "" && served < 30 {
			t.Errorf("%q: %d session routes closed, %d open", host, closed, served)
		}
	}
}
