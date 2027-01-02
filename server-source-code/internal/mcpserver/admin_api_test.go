package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func pass(next http.Handler) http.Handler { return next }

func enableMCP(t *testing.T, d *database.DB) {
	t.Helper()
	if _, err := d.Exec(context.Background(), `INSERT INTO mcp_settings(id,enabled,patching_write_enabled) VALUES(1,true,true) ON CONFLICT (id) DO UPDATE SET enabled=true, patching_write_enabled=true`); err != nil {
		t.Fatal(err)
	}
}

func apiRouter(s *Server, user string) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, user)))
		})
	})
	r.Route("/api/v1/mcp", func(r chi.Router) { s.APIRoutes(r, pass, pass, func(*http.Request, string) int { return 0 }) })
	return r
}

func apiCall(s *Server, user, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	apiRouter(s, user).ServeHTTP(out, req)
	return out
}

func auditCount(t *testing.T, d *database.DB, event, userID string) int {
	t.Helper()
	var n int
	if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_audit WHERE event=$1 AND (user_id=$2 OR client_id=$2)`, event, userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAPIConnectionsOwnerIsolation(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	enableMCP(t, f.db)
	token := f.token(f.authorizeQuery())
	otherToken := other.token(other.authorizeQuery())
	out := apiCall(f.s, f.user, "GET", "/api/v1/mcp/connections", "")
	var list []apiConnection
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &list) != nil {
		t.Fatalf("list: %d %s", out.Code, out.Body.String())
	}
	if len(list) != 1 || list[0].ClientName != "Test app" || len(list[0].Scopes) != 2 {
		t.Fatalf("unexpected connections: %+v", list)
	}
	own := list[0].ID
	if out := apiCall(f.s, other.user, "DELETE", "/api/v1/mcp/connections/"+own, ""); out.Code != 404 {
		t.Fatalf("another user's revoke: %d", out.Code)
	}
	if out := f.call(token, "list_hosts"); out.Code != 200 {
		t.Fatal("another user revoked the grant")
	}
	if out := apiCall(f.s, f.user, "DELETE", "/api/v1/mcp/connections/"+own, ""); out.Code != 204 {
		t.Fatalf("revoke: %d %s", out.Code, out.Body.String())
	}
	if out := apiCall(f.s, f.user, "DELETE", "/api/v1/mcp/connections/"+own, ""); out.Code != 404 {
		t.Fatalf("second revoke: %d", out.Code)
	}
	if n := auditCount(t, f.db, "grant_revoked", f.user); n != 1 {
		t.Fatalf("grant_revoked audit rows: %d", n)
	}
	if out := f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatal("owner revocation did not block token")
	}
	if out := other.call(otherToken, "list_hosts"); out.Code != 200 {
		t.Fatal("revocation affected another user")
	}
}

func TestAPIAdminRevokesAnotherUsersConnections(t *testing.T) {
	f := newFixture(t)
	target := newFixture(t)
	enableMCP(t, f.db)
	token := target.token(target.authorizeQuery())
	path := "/api/v1/mcp/users/" + target.user + "/connections"
	out := apiCall(f.s, f.user, "GET", path, "")
	var list []apiConnection
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &list) != nil || len(list) != 1 {
		t.Fatalf("admin list: %d %s", out.Code, out.Body.String())
	}
	if out := apiCall(f.s, f.user, "DELETE", path+"/"+uuid.NewString(), ""); out.Code != 404 {
		t.Fatalf("unknown grant: %d", out.Code)
	}
	if out := apiCall(f.s, f.user, "DELETE", path+"/"+list[0].ID, ""); out.Code != 204 {
		t.Fatalf("revoke one: %d", out.Code)
	}
	target.token(target.authorizeQuery())
	target.token(target.authorizeQuery())
	out = apiCall(f.s, f.user, "DELETE", path, "")
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != `{"revoked":2}` {
		t.Fatalf("revoke all: %d %s", out.Code, out.Body.String())
	}
	if out := target.call(token, "list_hosts"); out.Code != 401 {
		t.Fatal("token survived admin revocation")
	}
	var actor string
	if err := f.db.RawQueryRow(context.Background(), `SELECT actor_id FROM mcp_oauth_audit WHERE event='user_connections_revoked' AND user_id=$1`, target.user).Scan(&actor); err != nil || actor != f.user {
		t.Fatalf("audit actor %q err %v", actor, err)
	}
}

func TestAPIClientsLifecycleAndSources(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := "desk-" + uuid.NewString()[:8]
	body := `{"id":"` + id + `","name":"Desktop","redirect_uris":["http://127.0.0.1:8089/callback"]}`
	if out := apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", body); out.Code != 201 {
		t.Fatalf("create: %d %s", out.Code, out.Body.String())
	}
	if out := apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", body); out.Code != 409 {
		t.Fatalf("duplicate: %d", out.Code)
	}
	if out := apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", `{"id":"test","name":"Shadow","redirect_uris":["http://127.0.0.1:1/cb"]}`); out.Code != 409 {
		t.Fatalf("environment id reused: %d", out.Code)
	}
	for _, bad := range []string{
		`{"id":"bad id","name":"x","redirect_uris":["http://127.0.0.1:1/cb"]}`,
		`{"id":"ok-id","name":"","redirect_uris":["http://127.0.0.1:1/cb"]}`,
		`{"id":"ok-id","name":"x","redirect_uris":[]}`,
		`{"id":"ok-id","name":"x","redirect_uris":["javascript:alert(1)"]}`,
		`{"id":"ok-id","name":"x","redirect_uris":["http://public.example/cb"]}`,
		`{"id":"ok-id","name":"x","redirect_uris":["https://u:p@example.com/cb"]}`,
		`{"id":"ok-id","name":"x","redirect_uris":["https://example.com/cb"],"extra":1}`,
	} {
		if out := apiCall(f.s, f.user, "POST", "/api/v1/mcp/clients", bad); out.Code != 400 {
			t.Fatalf("accepted %s: %d", bad, out.Code)
		}
	}
	cimd := "https://client.example/" + uuid.NewString() + "/meta.json"
	if _, err := f.db.Exec(ctx, `INSERT INTO mcp_oauth_clients(id,name,redirect_uris,source) VALUES($1,'Hosted app','["https://client.example/cb"]','metadata_document')`, cimd); err != nil {
		t.Fatal(err)
	}
	grant := uuid.NewString()
	if _, err := f.db.Exec(ctx, `INSERT INTO mcp_oauth_grants(id,user_id,client_id,resource,scopes,expires_at) VALUES($1,$2,$3,'r','[]',now()+interval '1 day')`, grant, f.user, cimd); err != nil {
		t.Fatal(err)
	}
	out := apiCall(f.s, f.user, "GET", "/api/v1/mcp/clients", "")
	var clients []apiClient
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &clients) != nil {
		t.Fatalf("list: %d %s", out.Code, out.Body.String())
	}
	sources := map[string]apiClient{}
	for _, c := range clients {
		sources[c.ID] = c
	}
	if c := sources["test"]; c.Source != SourceEnvironment || c.CreatedAt != nil || !c.Enabled {
		t.Fatalf("environment client: %+v", c)
	}
	if c := sources[id]; c.Source != SourceDatabase || c.CreatedAt == nil {
		t.Fatalf("database client: %+v", c)
	}
	if c := sources[cimd]; c.Source != SourceMetadataDocument {
		t.Fatalf("metadata client: %+v", c)
	}
	escaped := "/api/v1/mcp/clients/" + url.PathEscape(cimd)
	out = apiCall(f.s, f.user, "PATCH", escaped, `{"enabled":false}`)
	var patched apiClient
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &patched) != nil || patched.Enabled || patched.ID != cimd {
		t.Fatalf("disable metadata client: %d %s", out.Code, out.Body.String())
	}
	var revoked bool
	if err := f.db.RawQueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM mcp_oauth_grants WHERE id=$1`, grant).Scan(&revoked); err != nil || !revoked {
		t.Fatalf("disabling the client left its grant active (err %v)", err)
	}
	if out := apiCall(f.s, f.user, "PATCH", escaped, `{"enabled":true}`); out.Code != 200 {
		t.Fatalf("enable: %d", out.Code)
	}
	if err := f.db.RawQueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM mcp_oauth_grants WHERE id=$1`, grant).Scan(&revoked); err != nil || !revoked {
		t.Fatal("re-enabling resurrected a grant")
	}
	if out := apiCall(f.s, f.user, "PATCH", "/api/v1/mcp/clients/test", `{"enabled":false}`); out.Code != 400 {
		t.Fatalf("environment client changed: %d", out.Code)
	}
	if out := apiCall(f.s, f.user, "PATCH", "/api/v1/mcp/clients/"+uuid.NewString(), `{"enabled":false}`); out.Code != 404 {
		t.Fatalf("unknown client: %d", out.Code)
	}
	if out := apiCall(f.s, f.user, "PATCH", "/api/v1/mcp/clients/"+id, `{}`); out.Code != 400 {
		t.Fatalf("missing enabled: %d", out.Code)
	}
	for event, client := range map[string]string{"client_created": id, "client_disabled": cimd, "client_enabled": cimd} {
		if n := auditCount(t, f.db, event, client); n != 1 {
			t.Fatalf("%s audit rows for %s: %d", event, client, n)
		}
	}
}

func isolatedServer(t *testing.T) (*Server, *database.DB, string) {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	id := uuid.NewString()
	if err := store.NewUsersStore(d).Create(context.Background(), &models.User{ID: id, Username: "u" + id[:8], Email: id + "@example.invalid", Role: "admin", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32)), Clients: []Client{{ID: "test", Name: "Test app", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}}}}, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s, d, id
}

func TestAPISettingsAndStatus(t *testing.T) {
	s, d, user := isolatedServer(t)
	status := func() map[string]any {
		out := apiCall(s, user, "GET", "/api/v1/mcp/status", "")
		var v map[string]any
		if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &v) != nil {
			t.Fatalf("status: %d %s", out.Code, out.Body.String())
		}
		return v
	}
	v := status()
	if v["configured"] != true || v["licensed"] != false || v["enabled"] != false || v["patching_write_enabled"] != false || v["mcp_url"] != "http://localhost:3000/mcp" {
		t.Fatalf("default status: %v", v)
	}
	if set, err := s.contextSettings(context.Background()); err != nil || set.Enabled || set.PatchingWrite {
		t.Fatalf("missing row must mean off: %+v %v", set, err)
	}
	for _, bad := range []string{`{}`, `{"enabled":true}`, `{"enabled":"yes","patching_write_enabled":false}`, `not json`} {
		if out := apiCall(s, user, "PUT", "/api/v1/mcp/settings", bad); out.Code != 400 {
			t.Fatalf("accepted %s: %d", bad, out.Code)
		}
	}
	s.SetLicence(func(context.Context) bool { return true })
	out := apiCall(s, user, "PUT", "/api/v1/mcp/settings", `{"enabled":true,"patching_write_enabled":false}`)
	if out.Code != 200 || strings.TrimSpace(out.Body.String()) != `{"enabled":true,"patching_write_enabled":false,"licensed":true}` {
		t.Fatalf("put: %d %s", out.Code, out.Body.String())
	}
	apiCall(s, user, "PUT", "/api/v1/mcp/settings", `{"enabled":true,"patching_write_enabled":false}`)
	if out := apiCall(s, user, "GET", "/api/v1/mcp/settings", ""); strings.TrimSpace(out.Body.String()) != `{"enabled":true,"patching_write_enabled":false,"licensed":true}` {
		t.Fatalf("get: %s", out.Body.String())
	}
	if v := status(); v["enabled"] != true || v["licensed"] != true || v["patching_write_enabled"] != false {
		t.Fatalf("status after enable: %v", v)
	}
	if set, err := s.contextSettings(context.Background()); err != nil || !set.Enabled || set.PatchingWrite {
		t.Fatalf("contextSettings: %+v %v", set, err)
	}
	var n int
	var actor, detail string
	if err := d.RawQueryRow(context.Background(), `SELECT count(*), max(actor_id), max(detail) FROM mcp_oauth_audit WHERE event='settings_changed'`).Scan(&n, &actor, &detail); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor != user || detail != "enabled=true patching_write_enabled=false" {
		t.Fatalf("settings audit: %d %q %q", n, actor, detail)
	}
}

func TestGateMatrix(t *testing.T) {
	s, d, _ := isolatedServer(t)
	h := s.Gate(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	serve := func(ctx context.Context) int {
		out := httptest.NewRecorder()
		h.ServeHTTP(out, httptest.NewRequest("GET", "/mcp", nil).WithContext(ctx))
		return out.Code
	}
	ctx := context.Background()
	if code := serve(ctx); code != 404 {
		t.Fatalf("unlicensed: %d", code)
	}
	s.SetLicence(func(context.Context) bool { return true })
	if code := serve(ctx); code != 404 {
		t.Fatalf("licensed but disabled: %d", code)
	}
	enableMCP(t, d)
	if code := serve(ctx); code != http.StatusTeapot {
		t.Fatalf("enabled: %d", code)
	}
	s.SetLicence(func(context.Context) bool { return false })
	if code := serve(ctx); code != 404 {
		t.Fatalf("licence lost: %d", code)
	}
	s.SetLicence(func(context.Context) bool { return true })
	s.SetMultiContext(true)
	if code := serve(ctx); code != 404 {
		t.Fatalf("multi-context without a resolved entry: %d", code)
	}
	if code := serve(hostctx.WithEntry(ctx, &hostctx.Entry{Host: "a.example.test"})); code != http.StatusTeapot {
		t.Fatalf("multi-context with entry: %d", code)
	}
	if out := apiCall(s, "u", "GET", "/api/v1/mcp/status", ""); out.Code != 404 {
		t.Fatalf("API without a resolved context: %d", out.Code)
	}
}

func TestActivityJoinsNames(t *testing.T) {
	f := newFixture(t)
	enableMCP(t, f.db)
	token := f.token(f.authorizeQuery())
	f.call(token, "list_hosts")
	target := newFixture(t)
	target.token(target.authorizeQuery())
	apiCall(f.s, f.user, "DELETE", "/api/v1/mcp/users/"+target.user+"/connections", "")
	out := apiCall(f.s, f.user, "GET", "/api/v1/mcp/activity", "")
	var v struct {
		Events []struct {
			Username   string `json:"username"`
			ClientName string `json:"client_name"`
			Tool       string `json:"tool"`
		} `json:"events"`
		PatchRequests []json.RawMessage `json:"patch_requests"`
		Audit         []struct {
			UserID   string    `json:"user_id"`
			Username string    `json:"username"`
			Event    string    `json:"event"`
			At       time.Time `json:"at"`
		} `json:"audit"`
	}
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &v) != nil || v.PatchRequests == nil {
		t.Fatalf("activity: %d %s", out.Code, out.Body.String())
	}
	if strings.Contains(out.Body.String(), token) {
		t.Fatal("activity leaked a token")
	}
	found := false
	for _, e := range v.Events {
		if e.Tool == "list_hosts" && e.Username == f.user && e.ClientName == "Test app" {
			found = true
		}
	}
	if !found {
		t.Fatalf("tool event without names: %s", out.Body.String())
	}
	found = false
	for _, a := range v.Audit {
		if a.Event == "user_connections_revoked" && a.UserID == target.user && a.Username == target.user && !a.At.IsZero() {
			found = true
		}
	}
	if !found {
		t.Fatalf("audit event without names: %s", out.Body.String())
	}
}
