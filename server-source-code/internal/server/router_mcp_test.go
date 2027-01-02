package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const mcpTestPassword = "Mcp-Router-Pass-9!"

var remoteSeq atomic.Int64

type mcpRouter struct {
	t   *testing.T
	h   http.Handler
	d   *database.DB
	rdb *goredis.Client
}

func newMCPRouter(t *testing.T, configured bool, extraEnv ...string) *mcpRouter {
	t.Helper()
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	t.Setenv("ENABLE_HSTS", "true")
	t.Setenv("AUTH_RATE_LIMIT_MAX", "1000")
	if configured {
		t.Setenv("MCP_ENABLED", "true")
		t.Setenv("MCP_ISSUER_URL", "http://localhost:3000")
		t.Setenv("MCP_SECRET", strings.Repeat("k", 40))
		t.Setenv("MCP_CLIENTS", `[{"client_id":"test","client_name":"Test app","redirect_uris":["http://127.0.0.1:8089/callback"]}]`)
	} else {
		t.Setenv("MCP_ENABLED", "")
	}
	for i := 0; i+1 < len(extraEnv); i += 2 {
		t.Setenv(extraEnv[i], extraEnv[i+1])
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	spa := fstest.MapFS{"static/frontend/dist/index.html": {Data: []byte("<html>spa</html>")}}
	h := NewRouter(context.Background(), cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, spa, nil)
	return &mcpRouter{t: t, h: h, d: d, rdb: rdb}
}

func (m *mcpRouter) user(role string) (id, token string) {
	m.t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(mcpTestPassword), bcrypt.MinCost)
	if err != nil {
		m.t.Fatal(err)
	}
	h := string(hash)
	u := &models.User{ID: uuid.NewString(), Username: "u" + uuid.NewString()[:10], Email: uuid.NewString()[:10] + "@example.com", Role: role, IsActive: true, PasswordHash: &h}
	if err := store.NewUsersStore(m.d).Create(context.Background(), u); err != nil {
		m.t.Fatal(err)
	}
	out := m.do("POST", "/api/v1/auth/login", "", `{"username":"`+u.Username+`","password":"`+mcpTestPassword+`"}`, nil)
	var resp struct {
		Token string `json:"token"`
	}
	if out.Code != 200 || json.Unmarshal(out.Body.Bytes(), &resp) != nil || resp.Token == "" {
		m.t.Fatalf("login %s: %d %s", role, out.Code, out.Body.String())
	}
	return u.ID, resp.Token
}

func (m *mcpRouter) role(name string, settings, users bool) {
	m.t.Helper()
	if _, err := m.d.Exec(context.Background(), `INSERT INTO role_permissions(id,role,can_manage_settings,can_manage_users,updated_at) VALUES($1,$2,$3,$4,now())`, uuid.NewString(), name, settings, users); err != nil {
		m.t.Fatal(err)
	}
}

func (m *mcpRouter) do(method, path, token, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", remoteSeq.Add(1)%250+1)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	out := httptest.NewRecorder()
	m.h.ServeHTTP(out, req)
	return out
}

func (m *mcpRouter) grant(userID string) string {
	m.t.Helper()
	id := uuid.NewString()
	if _, err := m.d.Exec(context.Background(), `INSERT INTO mcp_oauth_grants(id,user_id,client_id,resource,scopes,expires_at) VALUES($1,$2,'test','http://localhost:3000/mcp','["hosts:read"]',now()+interval '1 day')`, id, userID); err != nil {
		m.t.Fatal(err)
	}
	return id
}

func (m *mcpRouter) revoked(grant string) bool {
	m.t.Helper()
	var r bool
	if err := m.d.RawQueryRow(context.Background(), `SELECT revoked_at IS NOT NULL FROM mcp_oauth_grants WHERE id=$1`, grant).Scan(&r); err != nil {
		m.t.Fatal(err)
	}
	return r
}

func isJSON404(out *httptest.ResponseRecorder) bool {
	return out.Code == 404 && strings.HasPrefix(out.Header().Get("Content-Type"), "application/json")
}

var probePaths = []struct{ method, path string }{
	{"GET", "/.well-known/openid-configuration"},
	{"GET", "/.well-known/oauth-authorization-server/mcp"},
	{"GET", "/.well-known/oauth-protected-resource/other"},
	{"POST", "/oauth/register"},
	{"POST", "/register"},
	{"GET", "/oauth/clients"},
	{"GET", "/oauth/connections"},
	{"GET", "/oauth/activity"},
}

var gatedPaths = []struct{ method, path string }{
	{"GET", "/.well-known/oauth-authorization-server"},
	{"GET", "/.well-known/oauth-protected-resource"},
	{"GET", "/.well-known/oauth-protected-resource/mcp"},
	{"GET", "/oauth/authorize"},
	{"POST", "/oauth/token"},
	{"POST", "/oauth/revoke"},
	{"POST", "/mcp"},
}

func TestMCPUnconfiguredLeavesSPAAndHidesAPI(t *testing.T) {
	m := newMCPRouter(t, false)
	_, token := m.user("superadmin")
	for _, p := range append(probePaths, gatedPaths[:3]...) {
		if p.method != "GET" {
			continue
		}
		out := m.do(p.method, p.path, "", "", nil)
		if out.Code != 200 || !strings.Contains(out.Body.String(), "spa") {
			t.Fatalf("%s %s without MCP: %d %s", p.method, p.path, out.Code, out.Body.String())
		}
	}
	for _, path := range []string{"/api/v1/mcp/status", "/api/v1/mcp/connections", "/api/v1/mcp/settings"} {
		if out := m.do("GET", path, token, "", nil); !isJSON404(out) {
			t.Fatalf("%s without MCP: %d %s", path, out.Code, out.Body.String())
		}
	}
	if out := m.do("GET", "/api/v1/auth/mcp-grants", token, "", nil); out.Code == 200 && strings.HasPrefix(out.Header().Get("Content-Type"), "application/json") {
		t.Fatal("legacy mcp-grants route still served")
	}
}

func TestMCPGateMatrixThroughRouter(t *testing.T) {
	t.Run("core", func(t *testing.T) {
		m := newMCPRouter(t, true)
		_, token := m.user("superadmin")
		for _, p := range gatedPaths {
			if out := m.do(p.method, p.path, "", "", nil); !isJSON404(out) {
				t.Fatalf("disabled %s %s: %d", p.method, p.path, out.Code)
			}
		}
		if out := m.do("PUT", "/api/v1/mcp/settings", token, `{"enabled":true,"patching_write_enabled":false}`, nil); out.Code != 200 || !strings.Contains(out.Body.String(), `"licensed":true`) {
			t.Fatalf("enable: %d %s", out.Code, out.Body.String())
		}
		https := map[string]string{"X-Forwarded-Proto": "https"}
		out := m.do("GET", "/.well-known/oauth-authorization-server", "", "", https)
		if out.Code != 200 || !strings.Contains(out.Body.String(), `"issuer":"http://localhost:3000"`) {
			t.Fatalf("metadata: %d %s", out.Code, out.Body.String())
		}
		if out.Header().Get("Strict-Transport-Security") == "" {
			t.Fatal("no HSTS on OAuth metadata")
		}
		if out := m.do("POST", "/oauth/token", "", "", https); out.Code == 404 || out.Header().Get("Strict-Transport-Security") == "" {
			t.Fatalf("token endpoint: %d hsts %q", out.Code, out.Header().Get("Strict-Transport-Security"))
		}
		form := map[string]string{"Content-Type": "application/x-www-form-urlencoded"}
		if out := m.do("POST", "/oauth/token", "", "a="+strings.Repeat("x", 16<<10-1), form); out.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversized token body: %d %s", out.Code, out.Body.String())
		}
		if out := m.do("POST", "/mcp", "", `{}`, nil); out.Code != 401 || out.Header().Get("WWW-Authenticate") == "" {
			t.Fatalf("mcp without token: %d", out.Code)
		}
		for _, p := range probePaths {
			if out := m.do(p.method, p.path, "", "", https); !isJSON404(out) || out.Header().Get("Strict-Transport-Security") == "" {
				t.Fatalf("probe %s %s: %d %s", p.method, p.path, out.Code, out.Header().Get("Content-Type"))
			}
		}
		if out := m.do("GET", "/login", "", "", nil); out.Code != 200 || !strings.Contains(out.Body.String(), "spa") {
			t.Fatalf("SPA broken with MCP on: %d", out.Code)
		}
		if out := m.do("PUT", "/api/v1/mcp/settings", token, `{"enabled":false,"patching_write_enabled":false}`, nil); out.Code != 200 {
			t.Fatal(out.Body.String())
		}
		if out := m.do("GET", "/.well-known/oauth-authorization-server", "", "", nil); !isJSON404(out) {
			t.Fatalf("disabled again: %d", out.Code)
		}
	})
}

func TestMCPAPIPermissionMatrix(t *testing.T) {
	m := newMCPRouter(t, true)
	m.role("mcp-none", false, false)
	m.role("mcp-settings", true, false)
	m.role("mcp-users", false, true)
	_, admin := m.user("superadmin")
	_, none := m.user("mcp-none")
	_, settingsOnly := m.user("mcp-settings")
	_, usersOnly := m.user("mcp-users")
	target, _ := m.user("mcp-none")
	settingsRoutes := []struct{ method, path, body string }{
		{"GET", "/api/v1/mcp/settings", ""},
		{"PUT", "/api/v1/mcp/settings", `{"enabled":false,"patching_write_enabled":false}`},
		{"GET", "/api/v1/mcp/clients", ""},
		{"POST", "/api/v1/mcp/clients", `{"id":"perm-` + uuid.NewString()[:6] + `","name":"P","redirect_uris":["http://127.0.0.1:9/cb"]}`},
		{"PATCH", "/api/v1/mcp/clients/nope", `{"enabled":false}`},
		{"GET", "/api/v1/mcp/activity", ""},
	}
	userRoutes := []struct{ method, path, body string }{
		{"GET", "/api/v1/mcp/users/" + target + "/connections", ""},
		{"DELETE", "/api/v1/mcp/users/" + target + "/connections/" + uuid.NewString(), ""},
		{"DELETE", "/api/v1/mcp/users/" + target + "/connections", ""},
	}
	forbidden := func(token string, routes []struct{ method, path, body string }) {
		t.Helper()
		for _, r := range routes {
			if out := m.do(r.method, r.path, token, r.body, nil); out.Code != 403 {
				t.Fatalf("%s %s allowed: %d %s", r.method, r.path, out.Code, out.Body.String())
			}
		}
	}
	allowed := func(token string, routes []struct{ method, path, body string }) {
		t.Helper()
		for _, r := range routes {
			out := m.do(r.method, r.path, token, r.body, nil)
			if out.Code == 401 || out.Code == 403 || out.Code >= 500 {
				t.Fatalf("%s %s refused: %d %s", r.method, r.path, out.Code, out.Body.String())
			}
		}
	}
	forbidden(none, settingsRoutes)
	forbidden(none, userRoutes)
	forbidden(usersOnly, settingsRoutes)
	forbidden(settingsOnly, userRoutes)
	allowed(settingsOnly, settingsRoutes[:4])
	allowed(usersOnly, userRoutes)
	allowed(admin, append(settingsRoutes, userRoutes...))
	superID, _ := m.user("superadmin")
	for _, path := range []string{"/api/v1/mcp/users/" + superID + "/connections", "/api/v1/mcp/users/" + superID + "/connections/" + uuid.NewString()} {
		if out := m.do("DELETE", path, usersOnly, "", nil); out.Code != 403 {
			t.Fatalf("lower role revoked a superadmin's connections: %d %s", out.Code, out.Body.String())
		}
	}
	if out := m.do("DELETE", "/api/v1/mcp/users/"+superID+"/connections", admin, "", nil); out.Code != 200 {
		t.Fatalf("superadmin revoke: %d", out.Code)
	}
	if out := m.do("DELETE", "/api/v1/mcp/users/"+uuid.NewString()+"/connections", admin, "", nil); out.Code != 404 {
		t.Fatalf("unknown user: %d", out.Code)
	}
	for _, token := range []string{none, settingsOnly, usersOnly, admin} {
		for _, path := range []string{"/api/v1/mcp/status", "/api/v1/mcp/connections"} {
			if out := m.do("GET", path, token, "", nil); out.Code != 200 {
				t.Fatalf("%s for signed-in user: %d", path, out.Code)
			}
		}
	}
	for _, path := range []string{"/api/v1/mcp/status", "/api/v1/mcp/connections", "/api/v1/mcp/settings"} {
		if out := m.do("GET", path, "", "", nil); out.Code != 401 {
			t.Fatalf("%s anonymous: %d", path, out.Code)
		}
	}
}

func TestMCPGrantsRevokedOnAccountSecurityEvents(t *testing.T) {
	m := newMCPRouter(t, true)
	_, admin := m.user("superadmin")
	enableTfa := func(id string) {
		if _, err := m.d.Exec(context.Background(), `UPDATE users SET tfa_enabled=true, tfa_secret='JBSWY3DPEHPK3PXP' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		reason string
		run    func(id, token string) *httptest.ResponseRecorder
	}{
		{"role_change", "role_changed", func(id, _ string) *httptest.ResponseRecorder {
			return m.do("PUT", "/api/v1/auth/admin/users/"+id, admin, `{"role":"admin"}`, nil)
		}},
		{"deactivate", "deactivated", func(id, _ string) *httptest.ResponseRecorder {
			return m.do("PUT", "/api/v1/auth/admin/users/"+id, admin, `{"is_active":false}`, nil)
		}},
		{"admin_password_reset", "password_reset", func(id, _ string) *httptest.ResponseRecorder {
			return m.do("POST", "/api/v1/auth/admin/users/"+id+"/reset-password", admin, `{"newPassword":"Another-Pass-77!"}`, nil)
		}},
		{"admin_tfa_reset", "tfa_reset", func(id, _ string) *httptest.ResponseRecorder {
			enableTfa(id)
			return m.do("POST", "/api/v1/auth/admin/users/"+id+"/reset-tfa", admin, `{"password":"`+mcpTestPassword+`"}`, nil)
		}},
		{"own_password_change", "password_changed", func(_, token string) *httptest.ResponseRecorder {
			return m.do("PUT", "/api/v1/auth/change-password", token, `{"currentPassword":"`+mcpTestPassword+`","newPassword":"Changed-Pass-55!"}`, nil)
		}},
		{"own_tfa_disable", "tfa_disabled", func(id, token string) *httptest.ResponseRecorder {
			enableTfa(id)
			return m.do("POST", "/api/v1/tfa/disable", token, `{"password":"`+mcpTestPassword+`"}`, nil)
		}},
		{"revoke_all_sessions", "sessions_revoked", func(_, token string) *httptest.ResponseRecorder {
			return m.do("DELETE", "/api/v1/auth/sessions", token, "", nil)
		}},
		{"own_tfa_enable", "tfa_enabled", func(id, token string) *httptest.ResponseRecorder {
			const secret = "JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP"
			if _, err := m.d.Exec(context.Background(), `UPDATE users SET tfa_secret=$2 WHERE id=$1`, id, secret); err != nil {
				t.Fatal(err)
			}
			code, err := totp.GenerateCode(secret, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			return m.do("POST", "/api/v1/tfa/verify-setup", token, `{"token":"`+code+`"}`, nil)
		}},
		{"backup_codes_regenerated", "backup_codes_regenerated", func(id, token string) *httptest.ResponseRecorder {
			enableTfa(id)
			return m.do("POST", "/api/v1/tfa/regenerate-backup-codes", token, `{"password":"`+mcpTestPassword+`"}`, nil)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			id, token := m.user("user")
			other, _ := m.user("user")
			g1, g2, keep := m.grant(id), m.grant(id), m.grant(other)
			if out := c.run(id, token); out.Code != 200 {
				t.Fatalf("trigger: %d %s", out.Code, out.Body.String())
			}
			if !m.revoked(g1) || !m.revoked(g2) {
				t.Fatal("grants survived")
			}
			if m.revoked(keep) {
				t.Fatal("another user's grant was revoked")
			}
			var n int
			var detail string
			if err := m.d.RawQueryRow(context.Background(), `SELECT count(*), coalesce(max(detail),'') FROM mcp_oauth_audit WHERE event='user_connections_revoked' AND user_id=$1`, id).Scan(&n, &detail); err != nil {
				t.Fatal(err)
			}
			if n != 1 || detail != c.reason {
				t.Fatalf("audit rows %d detail %q", n, detail)
			}
		})
	}
	t.Run("profile_edit_keeps_grants", func(t *testing.T) {
		id, _ := m.user("user")
		g := m.grant(id)
		if out := m.do("PUT", "/api/v1/auth/admin/users/"+id, admin, `{"first_name":"Renamed"}`, nil); out.Code != 200 {
			t.Fatalf("update: %d %s", out.Code, out.Body.String())
		}
		if m.revoked(g) {
			t.Fatal("a harmless edit revoked grants")
		}
	})
}

func TestOAuthRateLimitIsSeparateFromLogin(t *testing.T) {
	m := newMCPRouter(t, true, "MCP_OAUTH_RATE_LIMIT_MAX", "3", "AUTH_RATE_LIMIT_MAX", "5")
	send := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "198.51.100.7:4000"
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		out := httptest.NewRecorder()
		m.h.ServeHTTP(out, req)
		return out.Code
	}
	discovery := []string{"/.well-known/oauth-authorization-server", "/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"}
	for i := 0; i < 4; i++ {
		for _, path := range discovery {
			if code := send("GET", path, ""); code == http.StatusTooManyRequests {
				t.Fatalf("discovery %s limited by the OAuth bucket", path)
			}
		}
	}
	for i := 0; i < 3; i++ {
		if code := send("POST", "/oauth/token", ""); code == http.StatusTooManyRequests {
			t.Fatalf("token request %d limited early: discovery spent the OAuth bucket", i+1)
		}
	}
	for _, tc := range []struct{ method, path string }{{"GET", "/oauth/authorize"}, {"POST", "/oauth/authorize"}, {"POST", "/oauth/token"}, {"POST", "/oauth/revoke"}} {
		if code := send(tc.method, tc.path, ""); code != http.StatusTooManyRequests {
			t.Fatalf("%s %s after the OAuth bucket was exhausted: %d", tc.method, tc.path, code)
		}
	}
	for _, path := range discovery {
		if code := send("GET", path, ""); code == http.StatusTooManyRequests {
			t.Fatalf("discovery %s limited after the OAuth bucket was exhausted", path)
		}
	}
	if code := send("POST", "/api/v1/auth/login", `{"username":"nobody","password":"wrong-password"}`); code == http.StatusTooManyRequests {
		t.Fatal("exhausting the OAuth bucket limited password login")
	}
}
