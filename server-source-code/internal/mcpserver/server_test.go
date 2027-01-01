package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t       *testing.T
	s       *Server
	db      *database.DB
	user    string
	session string
}

func newFixture(t *testing.T) *fixture {
	d := pgtest.Open(t)
	id := uuid.NewString()
	u := &models.User{ID: id, Username: id, Email: id + "@example.invalid", Role: "admin", IsActive: true}
	if err := store.NewUsersStore(d).Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Issuer: "http://localhost:3000", Secret: []byte(strings.Repeat("s", 32)), Clients: []Client{{ID: "test", Name: "Test app", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}}}, CIMDTrustedPrefixes: []string{"https://example.com/"}}, d, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	setSettings(t, d, true, true)
	if _, err := d.Exec(context.Background(), `DELETE FROM mcp_oauth_audit WHERE event LIKE 'client_metadata_%'`); err != nil {
		t.Fatal(err)
	}
	return &fixture{t: t, s: s, db: d, user: u.ID, session: newSession(t, d, u.ID)}
}
func newSession(t *testing.T, d *database.DB, userID string) string {
	t.Helper()
	sess, err := storetest.Session(context.Background(), d, userID)
	if err != nil {
		t.Fatal(err)
	}
	return sess.ID
}
func setSettings(t *testing.T, d *database.DB, enabled, patchingWrite bool) {
	t.Helper()
	if _, err := d.Exec(context.Background(), `INSERT INTO mcp_settings (id, enabled, patching_write_enabled) VALUES (1, $1, $2) ON CONFLICT (id) DO UPDATE SET enabled = EXCLUDED.enabled, patching_write_enabled = EXCLUDED.patching_write_enabled`, enabled, patchingWrite); err != nil {
		t.Fatal(err)
	}
}
func (f *fixture) authorizeQuery() url.Values {
	verifier := strings.Repeat("v", 43)
	hash := sha256.Sum256([]byte(verifier))
	return url.Values{"client_id": {"test"}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "response_type": {"code"}, "scope": {HostsRead + " " + PackagesRead}, "state": {strings.Repeat("state", 8)}, "resource": {f.s.config.Issuer + Endpoint}, "code_challenge": {base64.RawURLEncoding.EncodeToString(hash[:])}, "code_challenge_method": {"S256"}}
}
func (f *fixture) browser(method, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Origin", f.s.config.Issuer)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, f.user)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, f.session)
	out := httptest.NewRecorder()
	BoundOAuthInput(http.HandlerFunc(f.s.Authorize)).ServeHTTP(out, req.WithContext(ctx))
	return out
}
func (f *fixture) code(q url.Values) string {
	f.t.Helper()
	out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	if out.Code != 200 {
		f.t.Fatalf("consent page %d: %s", out.Code, out.Body.String())
	}
	id := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(out.Body.String())
	if len(id) != 2 {
		f.t.Fatal("no consent form")
	}
	out = f.browser("POST", "/oauth/authorize", url.Values{"consent": {id[1]}, "decision": {"allow"}})
	if out.Code != 302 && out.Code != 303 {
		f.t.Fatalf("authorize %d: %s", out.Code, out.Body.String())
	}
	redirect, err := url.Parse(out.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	if redirect.Query().Get("code") == "" {
		f.t.Fatalf("no authorization code: %s", redirect.Query().Get("error"))
	}
	return redirect.Query().Get("code")
}
func (f *fixture) exchange(code, verifier string) *httptest.ResponseRecorder {
	form := url.Values{"client_id": {"test"}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	BoundOAuthInput(http.HandlerFunc(f.s.Token)).ServeHTTP(out, req)
	return out
}
func (f *fixture) token(q url.Values) string {
	f.t.Helper()
	out := f.exchange(f.code(q), strings.Repeat("v", 43))
	if out.Code != 200 {
		f.t.Fatalf("exchange %d: %s", out.Code, out.Body.String())
	}
	var data struct {
		Token string `json:"access_token"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &data); err != nil {
		f.t.Fatal(err)
	}
	if data.Token == "" {
		f.t.Fatal("empty token")
	}
	return data.Token
}
func (f *fixture) call(token, tool string) *httptest.ResponseRecorder {
	args := `{}`
	if strings.Contains(tool, "packages") {
		args = `{"host_id":"test"}`
	}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}
func TestOAuthMCPFlow(t *testing.T) {
	f := newFixture(t)
	host := &models.Host{FriendlyName: "MCP fixture", OSType: "Linux", OSVersion: "test", ApiID: uuid.NewString(), ApiKey: "secret-must-never-appear"}
	if err := store.NewHostsStore(f.db).Create(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	token := f.token(f.authorizeQuery())
	out := f.call(token, "list_hosts")
	if out.Code != 200 || strings.Contains(out.Body.String(), `"isError":true`) {
		t.Fatalf("tool %d: %s", out.Code, out.Body.String())
	}
	for _, field := range []string{"api_key", "api_id", "credentials", "password_hash", "secret-must-never-appear"} {
		if strings.Contains(out.Body.String(), field) {
			t.Fatalf("sensitive field %s returned", field)
		}
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET is_active=false WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	if out = f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatalf("disabled user: %d", out.Code)
	}
}
func TestConsentRejectsInvalidRequests(t *testing.T) {
	f := newFixture(t)
	for _, tc := range []struct{ key, value string }{{"redirect_uri", "https://attacker.invalid/callback"}, {"resource", "https://other.invalid/mcp"}, {"code_challenge_method", "plain"}, {"scope", "hosts:write"}, {"scope", ""}, {"client_id", "unknown"}} {
		q := f.authorizeQuery()
		q.Set(tc.key, tc.value)
		out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
		if out.Code == 200 {
			t.Fatalf("accepted invalid %s", tc.key)
		}
	}
}
func TestPKCEAndCodeReplay(t *testing.T) {
	f := newFixture(t)
	code := f.code(f.authorizeQuery())
	if out := f.exchange(code, strings.Repeat("x", 43)); out.Code == 200 {
		t.Fatal("wrong verifier accepted")
	}
	out := f.exchange(code, strings.Repeat("v", 43))
	if out.Code != 200 {
		t.Fatalf("valid verifier %d: %s", out.Code, out.Body.String())
	}
	var data map[string]any
	_ = json.Unmarshal(out.Body.Bytes(), &data)
	if out = f.exchange(code, strings.Repeat("v", 43)); out.Code == 200 {
		t.Fatal("code replay accepted")
	}
	if out = f.call(data["access_token"].(string), "list_hosts"); out.Code != 401 {
		t.Fatalf("replayed code did not revoke grant: %d", out.Code)
	}
}
func TestConcurrentExchange(t *testing.T) {
	f := newFixture(t)
	code := f.code(f.authorizeQuery())
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); codes <- f.exchange(code, strings.Repeat("v", 43)).Code }()
	}
	wg.Wait()
	close(codes)
	success := 0
	for code := range codes {
		if code == 200 {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful exchanges=%d", success)
	}
}
func TestScopesRolesRevocationAndContext(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("scope", HostsRead)
	token := f.token(q)
	if _, err := authorize(context.Background(), f.db, f.user, []string{HostsRead}, PackagesRead); err == nil {
		t.Fatal("scope escalation accepted")
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET role='nonexistent' WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	if out := f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatalf("role change ignored: %d", out.Code)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET role='admin' WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	ctx := hostctx.WithEntry(req.Context(), &hostctx.Entry{Host: "other.example.invalid"})
	out := httptest.NewRecorder()
	f.s.MCP(out, req.WithContext(ctx))
	if out.Code != 401 {
		t.Fatalf("cross-resource token accepted: %d", out.Code)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_grants SET revoked_at=now() WHERE user_id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	if out = f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatalf("revoked token accepted: %d", out.Code)
	}
}

type bearerTransport struct{ token string }

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}
func TestOfficialSDKClient(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	httpServer := httptest.NewServer(http.HandlerFunc(f.s.MCP))
	defer httpServer.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: httpServer.URL, HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 7 {
		t.Fatalf("tools=%d", len(tools.Tools))
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_hosts", Arguments: map[string]any{"limit": 1}})
	if err != nil || result.IsError {
		t.Fatalf("SDK call failed: %v %+v", err, result)
	}
}
func TestConsentBindingAndDenial(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	id := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(out.Body.String())[1]
	original := f.user
	f.user = uuid.NewString()
	if out = f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"allow"}}); out.Code != 400 {
		t.Fatalf("consent user binding: %d", out.Code)
	}
	f.user = original
	req := httptest.NewRequest("POST", "/oauth/authorize", strings.NewReader(url.Values{"consent": {id}, "decision": {"allow"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://other.invalid")
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, f.user)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, f.session)
	out = httptest.NewRecorder()
	f.s.Authorize(out, req.WithContext(ctx))
	if out.Code != 403 {
		t.Fatalf("cross-origin consent: %d", out.Code)
	}
	out = f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"deny"}})
	if !strings.Contains(out.Header().Get("Location"), "error=access_denied") {
		t.Fatal("denial did not return access_denied")
	}
	if out = f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"allow"}}); out.Code != 400 {
		t.Fatal("consent replay accepted")
	}
}
func TestExpirationAndRevocationEndpoint(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	form := url.Values{"client_id": {"test"}, "token": {token}, "token_type_hint": {"access_token"}}
	req := httptest.NewRequest("POST", "/oauth/revoke", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	BoundOAuthInput(http.HandlerFunc(f.s.Revoke)).ServeHTTP(out, req)
	if out.Code != 200 {
		t.Fatalf("revoke %d: %s", out.Code, out.Body.String())
	}
	if out = f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatal("revocation endpoint ineffective")
	}
	token = f.token(f.authorizeQuery())
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_sessions SET expires_at=now()-interval '1 second' WHERE grant_id IN (SELECT id FROM mcp_oauth_grants WHERE user_id=$1)`, f.user); err != nil {
		t.Fatal(err)
	}
	if out = f.call(token, "list_hosts"); out.Code != 401 {
		t.Fatal("expired token accepted")
	}
}
func TestPackageScopeAndRoleChecks(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("scope", HostsRead)
	token := f.token(q)
	out := f.call(token, "list_host_packages")
	if challenge := out.Header().Get("WWW-Authenticate"); out.Code != 403 || !strings.Contains(challenge, `error="insufficient_scope"`) || !strings.Contains(challenge, `scope="hosts:read packages:read"`) || !strings.Contains(challenge, "resource_metadata=") {
		t.Fatalf("package call without scope: %d %s", out.Code, challenge)
	}
	// Use a private test role so other tests' role definitions stay intact.
	role := "mcp-" + uuid.NewString()
	if _, err := f.db.Exec(context.Background(), `INSERT INTO role_permissions(id,role,can_view_hosts,can_view_packages,updated_at) VALUES($1,$2,true,false,now())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET role=$2 WHERE id=$1`, f.user, role); err != nil {
		t.Fatal(err)
	}
	if out = f.call(token, "list_host_packages"); out.Code != 200 || !strings.Contains(out.Body.String(), `"isError":true`) || !strings.Contains(out.Body.String(), "access denied") {
		t.Fatalf("role failure must stay a tool error: %d %s", out.Code, out.Body.String())
	}
	out = f.browser("GET", "/oauth/authorize?"+f.authorizeQuery().Encode(), nil)
	if out.Code != 200 || !strings.Contains(out.Body.String(), "Not included") || !strings.Contains(out.Body.String(), scopeLabel(PackagesRead)) {
		t.Fatalf("consent did not offer the permitted subset: %d %s", out.Code, out.Body.String())
	}
	var granted []string
	token = f.token(f.authorizeQuery())
	if err := f.db.RawQueryRow(context.Background(), `SELECT scopes FROM mcp_oauth_grants WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, f.user).Scan(&granted); err != nil {
		t.Fatal(err)
	}
	if strings.Join(granted, " ") != HostsRead {
		t.Fatalf("granted %v, want only %s", granted, HostsRead)
	}
	if out = f.call(token, "list_hosts"); out.Code != 200 || strings.Contains(out.Body.String(), `"isError":true`) {
		t.Fatalf("subset token unusable: %d %s", out.Code, out.Body.String())
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE role_permissions SET can_view_hosts=false WHERE role=$1`, role); err != nil {
		t.Fatal(err)
	}
	out = f.browser("GET", "/oauth/authorize?"+f.authorizeQuery().Encode(), nil)
	location, _ := url.Parse(out.Header().Get("Location"))
	if out.Code != 302 && out.Code != 303 || location == nil || location.Query().Get("error") != "access_denied" || !strings.HasPrefix(location.String(), "http://127.0.0.1:8089/callback") {
		t.Fatalf("no usable scope must return access_denied to the client: %d %s", out.Code, out.Header().Get("Location"))
	}
}
func TestConfigRejectsUnsafeURLs(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://user:secret@example.com", "https://example.com/#fragment", "https://example.com?x=1", "https://example.com/issuer"} {
		c := Config{Issuer: raw, Secret: []byte(strings.Repeat("s", 32)), Clients: []Client{{ID: "test", Name: "Test", RedirectURIs: []string{"http://127.0.0.1:8089/callback"}}}}
		if err := c.validate(); err == nil {
			t.Errorf("accepted issuer %s", raw)
		}
	}
}

func TestTokenResourceBinding(t *testing.T) {
	f := newFixture(t)
	code := f.code(f.authorizeQuery())
	form := url.Values{"client_id": {"test"}, "redirect_uri": {"http://127.0.0.1:8089/callback"}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "resource": {"https://other.invalid/mcp"}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	out := httptest.NewRecorder()
	f.s.Token(out, req)
	if out.Code != 400 {
		t.Fatalf("wrong token resource: %d", out.Code)
	}
}

func contextDatabase(t *testing.T) *database.DB {
	t.Helper()
	ctx := context.Background()
	admin, err := pgtest.Conn(ctx, os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal(err)
	}
	name := "mcp_context_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(ctx)
	})
	u, err := url.Parse(os.Getenv(pgtest.EnvURL))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	if err = migrate.Run(u.String(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	other, err := pgtest.Connect(ctx, u.String(), 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	return other
}

func TestContextDatabaseIsolation(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	ctx := context.Background()
	other := contextDatabase(t)
	// Same issuer and secret: another context's database must still not resolve this grant.
	f.s.db = &hostctx.DBResolver{Default: f.db}
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	f.s.MCP(out, req.WithContext(hostctx.WithDB(ctx, other)))
	if out.Code != 401 {
		t.Fatalf("cross-database credential accepted: %d", out.Code)
	}
}

// Chromium sends Origin: null on native form POSTs under no-referrer; helpers that set Origin miss it.
func TestBrowserConsentOriginPolicy(t *testing.T) {
	f := newFixture(t)
	out := f.browser("GET", "/oauth/authorize?"+f.authorizeQuery().Encode(), nil)
	if out.Code != 200 || out.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Fatalf("browser consent policy: status=%d policy=%q", out.Code, out.Header().Get("Referrer-Policy"))
	}
	req := httptest.NewRequest("POST", "/oauth/authorize", strings.NewReader("decision=allow"))
	req.Header.Set("Origin", "null")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, f.user)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, f.session)
	out = httptest.NewRecorder()
	f.s.Authorize(out, req.WithContext(ctx))
	if out.Code != 403 {
		t.Fatal("null origin must still be rejected")
	}
}

func TestConsentCSPAllowsOnlyValidatedCallback(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("redirect_uri", "http://127.0.0.1:49152/callback")
	out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	policy := out.Header().Get("Content-Security-Policy")
	if out.Code != 200 || !strings.Contains(policy, "form-action 'self' http://127.0.0.1:49152;") {
		t.Fatalf("callback redirect would be blocked: %d %s", out.Code, policy)
	}
	q.Set("redirect_uri", "https://unregistered.invalid/callback")
	out = f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	if out.Code != 400 || strings.Contains(out.Header().Get("Content-Security-Policy"), "unregistered.invalid") {
		t.Fatal("unvalidated callback included in policy")
	}
}

func TestStoredOAuthRequestsExcludeSecrets(t *testing.T) {
	f := newFixture(t)
	code := f.code(f.authorizeQuery())
	verifier := strings.Repeat("v", 43)
	out := f.exchange(code, verifier)
	if out.Code != 200 {
		t.Fatalf("exchange: %d", out.Code)
	}
	var response struct {
		Token string `json:"access_token"`
	}
	if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Token == "" {
		t.Fatal("missing token")
	}
	rows, err := f.db.Raw(context.Background(), `SELECT s.request::text FROM mcp_oauth_sessions s JOIN mcp_oauth_grants g ON g.id=s.grant_id WHERE g.user_id=$1`, f.user)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var request string
		if err := rows.Scan(&request); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{code, verifier, response.Token} {
			if strings.Contains(request, secret) {
				t.Fatal("plaintext OAuth secret persisted in request state")
			}
		}
		count++
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	if count == 0 {
		t.Fatal("no persisted sessions checked")
	}
}

func TestGrantExpiryMatchesAccessToken(t *testing.T) {
	f := newFixture(t)
	f.token(f.authorizeQuery())
	var matches bool
	if err := f.db.RawQueryRow(context.Background(), `SELECT g.expires_at=s.expires_at FROM mcp_oauth_grants g JOIN mcp_oauth_sessions s ON s.grant_id=g.id WHERE g.user_id=$1 AND s.kind='access'`, f.user).Scan(&matches); err != nil {
		t.Fatal(err)
	}
	if !matches {
		t.Fatal("connection expiry differs from access token expiry")
	}
}
