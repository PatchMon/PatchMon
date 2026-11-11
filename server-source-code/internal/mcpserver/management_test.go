package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/google/uuid"
)

func (f *fixture) manage(path, method string, v url.Values, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r = r.WithContext(context.WithValue(r.Context(), middleware.UserIDKey, f.user))
	out := httptest.NewRecorder()
	switch path {
	case "/oauth/clients":
		f.s.Clients(out, r)
	case "/oauth/activity":
		f.s.Activity(out, r)
	case "/oauth/connections":
		f.s.Connections(out, r)
	}
	return out
}
func TestManagedClientsPermissionsAndLifecycle(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	id := uuid.NewString()
	form := url.Values{"action": {"create"}, "id": {id}, "name": {"Desktop test"}, "redirects": {"http://127.0.0.1:8089/callback"}}
	if out := f.manage("/oauth/clients", "POST", form, "https://evil.example"); out.Code != 403 {
		t.Fatal("cross-origin write allowed")
	}
	if out := f.manage("/oauth/clients", "POST", form, f.s.config.Issuer); out.Code != 303 {
		t.Fatalf("create: %d %s", out.Code, out.Body.String())
	}
	if out := f.manage("/oauth/clients", "POST", form, f.s.config.Issuer); out.Code != 409 {
		t.Fatal("duplicate overwritten")
	}
	st := &storage{db: f.db, config: f.s.config, resource: f.s.config.Issuer + Endpoint}
	if _, err := st.GetClient(ctx, id); err != nil {
		t.Fatal(err)
	}
	// Authorize using a database-managed registration, then disable it.
	q := f.authorizeQuery()
	q.Set("client_id", id)
	code := f.code(q)
	v := url.Values{"client_id": {id}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "resource": {st.resource}}
	r := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(v.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	f.s.Token(out, r)
	if out.Code != 200 {
		t.Fatal(out.Body.String())
	}
	for _, action := range []string{"disable", "enable"} {
		if out := f.manage("/oauth/clients", "POST", url.Values{"action": {action}, "id": {id}}, f.s.config.Issuer); out.Code != 303 {
			t.Fatal(out.Body.String())
		}
	}
	var active int
	if err := f.db.RawQueryRow(ctx, `SELECT count(*) FROM mcp_oauth_grants WHERE client_id=$1 AND revoked_at IS NULL`, id).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 0 {
		t.Fatal("reenabling resurrected grants")
	}
	role := uuid.NewString()
	if _, err := f.db.Exec(ctx, `INSERT INTO role_permissions(id,role,can_view_hosts,updated_at) VALUES($1,$2,true,now())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, f.user, role); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/oauth/clients", "/oauth/activity"} {
		if out := f.manage(path, http.MethodGet, nil, f.s.config.Issuer); out.Code != 403 {
			t.Fatal("non-manager read admin page")
		}
	}
	if out := f.manage("/oauth/clients", "POST", form, f.s.config.Issuer); out.Code != 403 {
		t.Fatal("non-manager registered client")
	}
}
func TestManagementValidationAndActivity(t *testing.T) {
	f := newFixture(t)
	for _, uri := range []string{"javascript:alert(1)", "https://user:password@example.com/cb", "http://public.example/cb", "https://example.com/cb#fragment"} {
		out := f.manage("/oauth/clients", "POST", url.Values{"action": {"create"}, "id": {uuid.NewString()}, "name": {"Bad"}, "redirects": {uri}}, f.s.config.Issuer)
		if out.Code != 400 {
			t.Fatalf("accepted %s", uri)
		}
	}
	token := f.token(f.authorizeQuery())
	f.callWithArgs(token, "list_hosts", map[string]any{})
	out := f.manage("/oauth/activity", "GET", nil, f.s.config.Issuer)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "list_hosts") || strings.Contains(out.Body.String(), token) {
		t.Fatal("activity missing or leaked token")
	}
	out = f.manage("/oauth/connections", "GET", nil, f.s.config.Issuer)
	if out.Code != 200 || !strings.Contains(out.Body.String(), HostsRead) || strings.Contains(out.Body.String(), "Not yet used") {
		t.Fatal("connection detail missing")
	}
	other := newFixture(t)
	if _, err := (&storage{db: other.db, config: other.s.config, resource: other.s.config.Issuer + Endpoint}).GetClient(context.Background(), "unknown"); err == nil {
		t.Fatal("unknown client accepted")
	}
}
