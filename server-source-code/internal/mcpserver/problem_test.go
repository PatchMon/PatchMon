package mcpserver

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const browserAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

const (
	leakMarker  = "marker-resolver.internal"
	leakAddress = "10.66.77.88"
)

func (f *fixture) signIn(accept, method, path string, form url.Values) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Origin", f.s.config.Issuer)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", accept)
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, f.user)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, f.session)
	out := httptest.NewRecorder()
	BoundOAuthInput(http.HandlerFunc(f.s.Authorize)).ServeHTTP(out, req.WithContext(ctx))
	return out
}

func (f *fixture) wantProblem(name string, status int, code, title, description, method, path string, form url.Values) string {
	f.t.Helper()
	page := f.signIn(browserAccept, method, path, form)
	body := page.Body.String()
	if page.Code != status || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") || !strings.Contains(body, "<h1>"+title+"</h1>") || !strings.Contains(body, "Error code: "+code) {
		f.t.Errorf("%s page: %d %q %s", name, page.Code, page.Header().Get("Content-Type"), body)
	}
	if csp := page.Header().Get("Content-Security-Policy"); csp != consentCSP("'none'") || page.Header().Get("X-Frame-Options") != "DENY" || page.Header().Get("Cache-Control") != "no-store" {
		f.t.Errorf("%s page headers: %v", name, page.Header())
	}
	if strings.Contains(strings.ReplaceAll(body, `<a href="`+f.s.config.Issuer+`/settings/mcp?tab=clients">`, ""), "href") || page.Header().Get("Location") != "" {
		f.t.Errorf("%s page holds a link or a redirect: %s", name, body)
	}
	for _, accept := range []string{"", "*/*", "application/json", "text/html;q=0, application/json"} {
		answer := f.signIn(accept, method, path, form)
		var got map[string]string
		if err := json.Unmarshal(answer.Body.Bytes(), &got); err != nil || answer.Code != status || answer.Header().Get("Content-Type") != "application/json" || len(got) != 2 || got["error"] != code || got["error_description"] != description {
			f.t.Errorf("%s JSON for Accept %q: %d %s", name, accept, answer.Code, answer.Body.String())
		}
	}
	return body
}

func authorizePath(q url.Values) string { return "/oauth/authorize?" + q.Encode() }

func TestClientRefusalsAreTold(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	q := f.authorizeQuery()

	q.Set("client_id", "nobody")
	f.wantProblem("unknown", 400, "invalid_client", "PatchMon does not know this application", "This client is not registered in PatchMon.", "GET", authorizePath(q), nil)

	disabled := "disabled-" + uuid.NewString()
	if _, err := f.db.Exec(context.Background(), `INSERT INTO mcp_oauth_clients (id, name, redirect_uris, enabled) VALUES ($1, 'Off', '["http://127.0.0.1/callback"]', false)`, disabled); err != nil {
		t.Fatal(err)
	}
	q.Set("client_id", disabled)
	f.wantProblem("disabled", 400, "invalid_client", "This application is disabled", "This client is disabled in PatchMon.", "GET", authorizePath(q), nil)

	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	meta := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	if out := f.browser("GET", authorizePath(meta), nil); out.Code != 200 {
		t.Fatalf("metadata client: %d", out.Code)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET enabled=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.wantProblem("disabled metadata client", 400, "invalid_client", "This application is disabled", "This client is disabled in PatchMon.", "GET", authorizePath(meta), nil)

	meta.Set("client_id", "https://untrusted.example/client")
	const hint = "Register client, with a new client ID and the application&#39;s redirect URI. Then enter the same client ID in the application."
	body := f.wantProblem("untrusted", 400, "invalid_client", "PatchMon does not trust this application", "PatchMon does not trust the address of this client's metadata document.", "GET", authorizePath(meta), nil)
	if !strings.Contains(body, hint) {
		t.Errorf("untrusted page: %s", body)
	}
	if !strings.Contains(body, "a document on untrusted.example.") || strings.Contains(body, "https://untrusted.example") {
		t.Errorf("untrusted page must name the host only: %s", body)
	}

	path = "/" + uuid.NewString() + "/client"
	id = h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id, "claude://callback"), nil, 0)
	meta.Set("client_id", id)
	body = f.wantProblem("rejected", 400, "invalid_client", "PatchMon cannot accept this application", "PatchMon does not accept this client's metadata document.", "GET", authorizePath(meta), nil)
	if !strings.Contains(body, hint) {
		t.Errorf("rejected page: %s", body)
	}
	if n := auditCount(t, f.db, store.MCPEventClientMetadataRejected, id); n != 1 {
		t.Errorf("rejected audit rows: %d", n)
	}

	path = "/" + uuid.NewString() + "/client"
	id = h.set(path, "", nil, 0)
	h.set(path, secretDoc(id), nil, 0)
	meta.Set("client_id", id)
	f.wantProblem("invalid", 400, "invalid_client", "PatchMon cannot accept this application", "PatchMon does not accept this client's metadata document.", "GET", authorizePath(meta), nil)
	if n := auditCount(t, f.db, store.MCPEventClientMetadataRejected, id); n != 1 {
		t.Errorf("invalid document on a first connect, audit rows: %d", n)
	}
}

func TestClientDisabledBeforeApprovalIsTold(t *testing.T) {
	f := newFixture(t)
	id := "app-" + uuid.NewString()
	if _, err := f.db.Exec(context.Background(), `INSERT INTO mcp_oauth_clients (id, name, redirect_uris) VALUES ($1, 'App', '["http://127.0.0.1/callback"]')`, id); err != nil {
		t.Fatal(err)
	}
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	consent := formConsent(t, f.browser("GET", authorizePath(q), nil).Body.String())
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET enabled=false WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	out := f.signIn(browserAccept, "POST", "/oauth/authorize", url.Values{"consent": {consent}, "decision": {"allow"}})
	if out.Code != 400 || !strings.Contains(out.Body.String(), "<h1>This application is disabled</h1>") || out.Header().Get("Location") != "" {
		t.Fatalf("consent for a disabled client: %d %s", out.Code, out.Body.String())
	}
}

func formConsent(t *testing.T, body string) string {
	t.Helper()
	_, rest, ok := strings.Cut(body, `name="consent" value="`)
	id, _, closed := strings.Cut(rest, `"`)
	if !ok || !closed {
		t.Fatalf("no consent form: %s", body)
	}
	return id
}

func failingLookup(calls *int) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		*calls++
		return nil, &net.DNSError{Err: "no such host " + leakMarker, Name: host, Server: leakAddress + ":53", IsNotFound: true}
	}
}

func TestUnreachableMetadataIsToldWithoutTheCause(t *testing.T) {
	f := newFixture(t)
	var logged bytes.Buffer
	f.s.log = slog.New(slog.NewTextHandler(&logged, nil))
	calls := 0
	f.s.cimd = &cimdDialer{lookup: failingLookup(&calls)}
	f.s.config.CIMDTrustedPrefixes = []string{claudeCodeMetadataID, "https://example.com/"}
	const title, description = "PatchMon could not check this application", "PatchMon could not fetch this client's metadata document."
	const link = `<a href="http://localhost:3000/settings/mcp?tab=clients">Settings → AI assistants (MCP) → Clients</a> → Register client, with `
	noLeak := func(name, body string) {
		t.Helper()
		for _, secret := range []string{leakMarker, leakAddress, "no such host", "lookup claude.ai", "dial tcp"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s holds %q: %s", name, secret, body)
			}
		}
	}

	q := f.metadataQuery(claudeCodeMetadataID, "http://localhost:43123/callback")
	body := f.wantProblem("Claude Code", 400, "invalid_client", title, description, "GET", authorizePath(q), nil)
	noLeak("page", body)
	noLeak("JSON", f.signIn("application/json", "GET", authorizePath(q), nil).Body.String())
	for _, want := range []string{"Or register Claude Code by hand in " + link, "fetch a document from claude.ai.", "<code>claude-code</code>", "<code>http://localhost:8080/callback</code>", "<code>claude mcp add --transport http --client-id claude-code --callback-port 8080 patchmon http://localhost:3000/mcp</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("Claude Code page has no %q: %s", want, body)
		}
	}
	if n := auditCount(t, f.db, store.MCPEventClientMetadataUnreachable, claudeCodeMetadataID); n != 1 {
		t.Errorf("audit rows after several attempts: %d", n)
	}
	f.s.cimdCache.forget()
	f.browser("GET", authorizePath(q), nil)
	if n := auditCount(t, f.db, store.MCPEventClientMetadataUnreachable, claudeCodeMetadataID); n != 1 || calls != 2 {
		t.Errorf("a second fetch on the same day: audit rows %d, lookups %d", n, calls)
	}

	other := "https://example.com/" + uuid.NewString()
	body = f.wantProblem("other client", 400, "invalid_client", title, description, "GET", authorizePath(f.metadataQuery(other, "http://localhost:43123/callback")), nil)
	noLeak("page", body)
	if strings.Contains(body, "claude") || strings.Contains(body, other) || !strings.Contains(body, "Or register the application by hand in "+link) {
		t.Errorf("another client's page: %s", body)
	}

	role := "mcp-" + uuid.NewString()
	if _, err := f.db.Exec(context.Background(), `INSERT INTO role_permissions(id,role,can_view_hosts,can_manage_settings,updated_at) VALUES($1,$2,true,false,now())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET role=$2 WHERE id=$1`, f.user, role); err != nil {
		t.Fatal(err)
	}
	for id, name := range map[string]string{claudeCodeMetadataID: "Claude Code", other: "the application"} {
		body = f.signIn(browserAccept, "GET", authorizePath(f.metadataQuery(id, "http://localhost:43123/callback")), nil).Body.String()
		if strings.Contains(body, "href") || !strings.Contains(body, "Or ask an administrator to register "+name+" by hand in Settings → AI assistants (MCP) → Clients → Register client, with ") {
			t.Errorf("page for a user who cannot manage settings: %s", body)
		}
	}

	var detail, actor string
	if err := f.db.RawQueryRow(context.Background(), `SELECT detail, actor_id FROM mcp_oauth_audit WHERE event=$1 AND client_id=$2`, store.MCPEventClientMetadataUnreachable, claudeCodeMetadataID).Scan(&detail, &actor); err != nil {
		t.Fatal(err)
	}
	if actor != f.user || detail != "DNS lookup failed" {
		t.Errorf("audit entry: actor %q detail %q", actor, detail)
	}
	if !strings.Contains(logged.String(), leakMarker) || !strings.Contains(logged.String(), leakAddress) {
		t.Error("the server log does not hold the cause")
	}

	rec := httptest.NewRecorder()
	f.s.GetActivity(rec, httptest.NewRequest("GET", "/api/v1/mcp/activity", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"detail":"DNS lookup failed"`) {
		t.Errorf("activity: %d %s", rec.Code, rec.Body.String())
	}
	noLeak("activity", rec.Body.String())
}

func TestUnreachableMetadataStaysInItsContext(t *testing.T) {
	first := newFixture(t)
	other := contextDatabase(t)
	second := &fixture{t: t, s: first.s, db: other, user: uuid.NewString()}
	if err := store.NewUsersStore(other).Create(context.Background(), &models.User{ID: second.user, Username: second.user, Email: second.user + "@example.invalid", Role: "admin", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	second.session = newSession(t, other, second.user)
	first.s.db = &hostctx.DBResolver{Default: first.db}
	calls := 0
	first.s.cimd = &cimdDialer{lookup: failingLookup(&calls)}
	first.s.config.CIMDTrustedPrefixes = []string{claudeCodeMetadataID}
	audited := func(f *fixture) (n int) {
		t.Helper()
		if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_audit WHERE event=$1 AND actor_id=$2`, store.MCPEventClientMetadataUnreachable, f.user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	host := "b.example"
	q := second.metadataQuery(claudeCodeMetadataID, "http://localhost:43123/callback")
	q.Set("resource", "https://"+host+Endpoint)
	req := httptest.NewRequest("GET", authorizePath(q), nil)
	req.Header.Set("Accept", browserAccept)
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, second.user)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, second.session)
	ctx = hostctx.WithDB(hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), other)
	out := httptest.NewRecorder()
	first.s.Authorize(out, req.WithContext(ctx))
	if out.Code != 400 || !strings.Contains(out.Body.String(), " patchmon https://b.example/mcp</code>") || !strings.Contains(out.Body.String(), `<a href="https://b.example/settings/mcp?tab=clients">`) {
		t.Fatalf("page of the second context: %d %s", out.Code, out.Body.String())
	}
	if audited(second) != 1 || audited(first) != 0 {
		t.Fatalf("audit entries: second context %d, first context %d", audited(second), audited(first))
	}
}

func TestStaleMetadataCopyStillAuditsTheFailure(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	f.browser("GET", authorizePath(q), nil)
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.s.cimdCache.forget()
	h.set(path, "", nil, http.StatusServiceUnavailable)
	if out := f.browser("GET", authorizePath(q), nil); out.Code != 200 {
		t.Fatalf("cached copy not used: %d", out.Code)
	}
	if n := auditCount(t, f.db, store.MCPEventClientMetadataUnreachable, id); n != 1 {
		t.Fatalf("audit rows: %d", n)
	}
}

func TestFetchBudgetIsToldAndNotAudited(t *testing.T) {
	f := newFixture(t)
	calls := 0
	f.s.cimd = &cimdDialer{lookup: failingLookup(&calls)}
	prefix := "https://example.com/" + uuid.NewString() + "/"
	for i := range cimdContextBudget {
		f.browser("GET", authorizePath(f.metadataQuery(fmt.Sprintf("%s%d", prefix, i), "http://localhost/callback")), nil)
	}
	f.wantProblem("budget", 400, "invalid_client", "PatchMon is busy checking other applications", "PatchMon is checking too many clients at the moment. Try again in a minute.", "GET", authorizePath(f.metadataQuery(prefix+"last", "http://localhost/callback")), nil)
	if n := auditCount(t, f.db, store.MCPEventClientMetadataUnreachable, prefix+"last"); n != 0 || calls != cimdContextBudget {
		t.Fatalf("audit rows %d, lookups %d", n, calls)
	}
}

func TestHostileClientIDIsNotShown(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{
		`<script>alert(1)</script>`,
		`"><img src=x onerror=alert(1)>`,
		`https://evil.example/"><script>alert(1)</script>`,
		`https://<script>alert(1)</script>/x`,
		`https://user:pass@evil.example/x`,
		`https://evil.example/click-here-to-win`,
		`javascript:alert(1)`,
	} {
		out := f.signIn(browserAccept, "GET", authorizePath(f.metadataQuery(id, "https://evil.example/callback")), nil)
		body := out.Body.String()
		if out.Code != 400 || !strings.Contains(body, "<h1>") {
			t.Errorf("%s: %d %s", id, out.Code, body)
		}
		for _, bad := range []string{"<script", "<img", "alert(1)", "user:pass", "javascript:", "click-here", "https://evil", "href"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s: page holds %q", id, bad)
			}
		}
	}
}

func TestProblemPageEscapes(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/oauth/authorize", nil)
	req.Header.Set("Accept", "text/html")
	x := `<b>"x"</b>`
	writeProblem(rec, req, problem{Status: 400, Code: x, Title: x, Text: []string{x}, Steps: []problemStep{{Text: x, Code: []string{x}}}})
	if strings.Contains(rec.Body.String(), "<b>") {
		t.Fatal(rec.Body.String())
	}
}

func TestOtherAuthorizeRefusalsAreTold(t *testing.T) {
	f := newFixture(t)
	set := func(key, value string) string {
		q := f.authorizeQuery()
		q.Set(key, value)
		return authorizePath(q)
	}
	f.wantProblem("redirect", 400, "invalid_redirect_uri", "The return address does not match", "The redirect URI is not registered for this client.", "GET", set("redirect_uri", "https://attacker.invalid/callback"), nil)
	f.wantProblem("plain PKCE", 400, "invalid_request", "The connection request is not valid", "The authorisation request is incomplete or not valid.", "GET", set("code_challenge_method", "plain"), nil)
	f.wantProblem("request object", 400, "request_not_supported", "The connection request is not valid", "The request parameter is not supported.", "GET", set("request", "x"), nil)
	f.wantProblem("request_uri", 400, "request_uri_not_supported", "The connection request is not valid", "The request_uri parameter is not supported.", "GET", set("request_uri", "x"), nil)
	f.wantProblem("oversized", 400, "invalid_request", "The connection request is not valid", "The authorisation request is incomplete or not valid.", "GET", set("state", strings.Repeat("x", maxAuthorizeQuery)), nil)
	f.wantProblem("consent", 400, "invalid_consent", "This approval has expired", "The approval has expired or was already used.", "POST", "/oauth/authorize", url.Values{"consent": {"gone"}, "decision": {"allow"}})
	issuer := f.s.config.Issuer
	f.s.config.Issuer = "http://localhost:3999"
	req := httptest.NewRequest("POST", "/oauth/authorize", nil)
	req.Header.Set("Origin", issuer)
	req.Header.Set("Accept", browserAccept)
	ctx := context.WithValue(context.WithValue(req.Context(), middleware.UserIDKey, f.user), middleware.SessionIDKey, f.session)
	out := httptest.NewRecorder()
	f.s.Authorize(out, req.WithContext(ctx))
	if out.Code != 403 || !strings.Contains(out.Body.String(), "Error code: invalid_origin") {
		t.Errorf("origin: %d %s", out.Code, out.Body.String())
	}
	f.s.config.Issuer = issuer
	if _, err := f.db.Exec(context.Background(), `UPDATE users SET is_active=false WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	f.wantProblem("inactive", 403, "insufficient_permissions", "Your account cannot approve applications", "This account cannot approve applications.", "GET", authorizePath(f.authorizeQuery()), nil)
}

func TestApprovalAfterSignInEndedIsTold(t *testing.T) {
	f := newFixture(t)
	reject := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `{"error":"Session expired"}`, http.StatusUnauthorized)
		})
	}
	req := httptest.NewRequest("POST", "/oauth/authorize", nil)
	req.Header.Set("Accept", browserAccept)
	rec := authEntry(f, reject, req)
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "Your PatchMon sign-in has ended") || strings.Contains(rec.Body.String(), "Session expired") {
		t.Fatalf("page: %d %s", rec.Code, rec.Body.String())
	}
	rec = authEntry(f, reject, httptest.NewRequest("POST", "/oauth/authorize", nil))
	if rec.Code != 401 || !strings.Contains(rec.Body.String(), "Session expired") {
		t.Fatalf("program: %d %s", rec.Code, rec.Body.String())
	}
}

func TestClientErrorKeepsTheStorageContract(t *testing.T) {
	for _, r := range []clientRefusal{clientUnknown, clientDisabled, clientUntrusted, clientUnreachable, clientBusy, clientRejected} {
		var rfc *fosite.RFC6749Error
		if err := error(clientError{r}); !errors.Is(err, fosite.ErrNotFound) || !errors.As(err, &rfc) || err.Error() != fosite.ErrNotFound.Error() {
			t.Errorf("%d does not stand for fosite.ErrNotFound", r)
		}
	}
}

func TestNetworkFailuresAreNamedWithoutDetails(t *testing.T) {
	for want, err := range map[string]error{
		"DNS lookup failed":                 transient(&url.Error{Op: "Get", URL: "https://" + leakMarker, Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "x", Server: leakAddress, IsTimeout: true}}}),
		"connection timed out":              transient(&url.Error{Op: "Get", URL: "https://" + leakMarker, Err: context.DeadlineExceeded}),
		"TLS certificate not accepted":      transient(&url.Error{Op: "Get", URL: "https://" + leakMarker, Err: &tls.CertificateVerificationError{Err: errors.New(leakMarker)}}),
		"connection failed":                 transient(errors.New("dial tcp " + leakAddress + ":443: connect: connection refused")),
		"client metadata returned HTTP 503": transientf("client metadata returned HTTP %d", 503),
	} {
		if got := publicFailure(err); got != want {
			t.Errorf("want %q, got %q", want, got)
		}
	}
	if got := publicFailure(errors.New(leakMarker)); got != "connection failed" {
		t.Error(got)
	}
}

func TestDailyCapOnClientMetadataAudits(t *testing.T) {
	const daily = 20
	d := contextDatabase(t)
	admin := store.NewMCPAdminStore(d)
	ctx := context.Background()
	for _, event := range []string{store.MCPEventClientMetadataUnreachable, store.MCPEventClientMetadataRejected} {
		if _, err := d.Exec(ctx, `INSERT INTO mcp_oauth_audit (event, client_id, created_at) SELECT $1, 'old-' || n, now() - interval '25 hours' FROM generate_series(1, 30) n`, event); err != nil {
			t.Fatal(err)
		}
		var written atomic.Int64
		var wg sync.WaitGroup
		for i := range 2 * daily {
			wg.Go(func() {
				ok, err := admin.AuditClientOncePerDay(ctx, store.MCPAuditEntry{Event: event, ClientID: fmt.Sprintf("https://example.com/%d", i)})
				if err != nil {
					t.Error(err)
				}
				if ok {
					written.Add(1)
				}
			})
		}
		wg.Wait()
		var rows int
		if err := d.RawQueryRow(ctx, `SELECT count(*) FROM mcp_oauth_audit WHERE event=$1 AND created_at > now() - interval '1 day'`, event).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if rows != daily || written.Load() != daily {
			t.Errorf("%s: %d rows, %d reported as written", event, rows, written.Load())
		}
	}
}

func TestTokenAndRevokeDescribeRefusals(t *testing.T) {
	f := newFixture(t)
	resource := f.s.config.Issuer + Endpoint
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		form    url.Values
		code    string
	}{
		"token without client":     {f.s.Token, url.Values{"grant_type": {"refresh_token"}}, "invalid_client"},
		"token with assertion":     {f.s.Token, url.Values{"client_assertion": {"x"}}, "invalid_client"},
		"token without resource":   {f.s.Token, url.Values{"client_id": {"test"}, "grant_type": {"authorization_code"}}, "invalid_request"},
		"revoke with assertion":    {f.s.Revoke, url.Values{"client_assertion": {"x"}}, "invalid_client"},
		"token for unknown client": {f.s.Token, url.Values{"client_id": {"nobody"}, "grant_type": {"authorization_code"}, "code": {"x.y"}, "code_verifier": {strings.Repeat("v", 43)}, "redirect_uri": {"http://127.0.0.1/callback"}, "resource": {resource}}, "invalid_client"},
	} {
		req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(tc.form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", browserAccept)
		rec := httptest.NewRecorder()
		tc.handler(rec, req)
		var got map[string]string
		if json.Unmarshal(rec.Body.Bytes(), &got) != nil || got["error"] != tc.code || got["error_description"] == "" || rec.Header().Get("Location") != "" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		if strings.Contains(strings.ToLower(rec.Body.String()), "disabled") {
			t.Errorf("%s tells a program more than it may know: %s", name, rec.Body.String())
		}
	}
}
