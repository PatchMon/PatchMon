package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (f *fixture) liveGrants() int {
	f.t.Helper()
	var n int
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM mcp_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL`, f.user).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) consentID() string {
	f.t.Helper()
	out := f.browser("GET", "/oauth/authorize?"+f.authorizeQuery().Encode(), nil)
	m := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(out.Body.String())
	if out.Code != 200 || len(m) != 2 {
		f.t.Fatalf("consent page %d: %s", out.Code, out.Body.String())
	}
	return m[1]
}

func TestConsentCannotOutrunDeactivation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	pool, err := database.NewFromURL(ctx, pgtest.URL(t), 60, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	f.db, f.s.db = pool, pool
	users := store.NewUsersStore(f.db)
	spare := uuid.NewString()
	if err := users.Create(ctx, &models.User{ID: spare, Username: spare, Email: spare + "@example.invalid", Role: "superadmin", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	spareSession := newSession(t, f.db, spare)
	const consents = 40
	for round := 0; round < 8; round++ {
		if _, err := f.db.Exec(ctx, `UPDATE users SET is_active=true WHERE id=$1`, f.user); err != nil {
			t.Fatal(err)
		}
		f.session = newSession(t, f.db, f.user)
		ids := make([]string, consents)
		for i := range ids {
			ids[i] = f.consentID()
		}
		u, err := users.GetByID(ctx, f.user)
		if err != nil {
			t.Fatal(err)
		}
		off := false
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				f.browser("POST", "/oauth/authorize", url.Values{"consent": {ids[i]}, "decision": {"allow"}})
			}()
		}
		var deactivateErr error
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(time.Duration(round) * time.Millisecond)
			_, _, deactivateErr = users.ApplyAdminEdit(ctx, u.ID, store.AdminEditExpect{Role: u.Role, IsActive: u.IsActive}, store.CallerExpect{ID: spare, SessionID: spareSession, Role: "superadmin", IP: "192.0.2.1"}, store.AdminUserChanges{IsActive: &off})
		}()
		close(start)
		wg.Wait()
		if deactivateErr != nil {
			t.Fatal(deactivateErr)
		}
		if n := f.liveGrants(); n != 0 {
			t.Fatalf("round %d: %d grants outlived the deactivation", round, n)
		}
	}
}

func TestConsentRequiresLiveSessionAndAccount(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	allow := func(id string) int {
		return f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"allow"}}).Code
	}
	id := f.consentID()
	if _, err := f.db.Exec(ctx, `UPDATE user_sessions SET is_revoked=true WHERE id=$1`, f.session); err != nil {
		t.Fatal(err)
	}
	if code := allow(id); code != 403 || f.liveGrants() != 0 {
		t.Fatalf("revoked session consent: %d grants=%d", code, f.liveGrants())
	}
	f.session = newSession(t, f.db, f.user)
	id = f.consentID()
	if _, err := f.db.Exec(ctx, `UPDATE users SET password_hash='x', password_change_required=true WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	if code := allow(id); code != 403 || f.liveGrants() != 0 {
		t.Fatalf("pending password change consent: %d grants=%d", code, f.liveGrants())
	}
	if _, err := f.db.Exec(ctx, `UPDATE users SET password_change_required=false WHERE id=$1`, f.user); err != nil {
		t.Fatal(err)
	}
	id = f.consentID()
	if code := allow(id); code != 303 && code != 302 {
		t.Fatalf("valid consent: %d", code)
	}
	if f.liveGrants() != 1 {
		t.Fatalf("grants after valid consent: %d", f.liveGrants())
	}
}

func TestPurgeIsThrottledAndPrunesRetainedRows(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	seed := func() (old, keep []string) {
		t.Helper()
		oldGrant, liveGrant, oldReq, liveReq, oldConsent := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO mcp_oauth_grants (id,user_id,client_id,resource,scopes,expires_at) VALUES ($1,$2,'test','r','[]',now()-interval '1 minute'), ($3,$2,'test','r','[]',now()+interval '1 hour')`, []any{oldGrant, f.user, liveGrant}},
			{`INSERT INTO mcp_oauth_consents (id,user_id,session_id,request_query,expires_at) VALUES ($1,$2,'s','',now()-interval '1 minute')`, []any{oldConsent, f.user}},
			{`INSERT INTO mcp_patch_requests (id,user_id,client_id,grant_id,host_id,package_names,snapshot,run_id,state,updated_at) VALUES ($1,$3,'test','g','h','[]','{}',$1,'submitted',now()-interval '31 days'), ($2,$3,'test','g','h','[]','{}',$2,'submitted',now())`, []any{oldReq, liveReq, f.user}},
			{`INSERT INTO mcp_oauth_activity (user_id,client_id,tool,allowed,created_at) VALUES ($1,'purge-old','t',true,now()-interval '31 days'), ($1,'purge-new','t',true,now())`, []any{f.user}},
		} {
			if _, err := f.db.Exec(ctx, q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
		return []string{oldGrant, oldConsent, oldReq}, []string{liveGrant, liveReq}
	}
	count := func(ids []string) int {
		t.Helper()
		var n int
		if err := f.db.RawQueryRow(ctx, `SELECT (SELECT count(*) FROM mcp_oauth_grants WHERE id=ANY($1)) + (SELECT count(*) FROM mcp_oauth_consents WHERE id=ANY($1)) + (SELECT count(*) FROM mcp_patch_requests WHERE id=ANY($1))`, ids).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	activity := func(client string) int {
		t.Helper()
		var n int
		if err := f.db.RawQueryRow(ctx, `SELECT count(*) FROM mcp_oauth_activity WHERE user_id=$1 AND client_id=$2`, f.user, client).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	token := f.token(f.authorizeQuery())
	f.s.purges.last = nil
	old, keep := seed()
	f.s.purge(ctx)
	if count(old) != 0 || activity("purge-old") != 0 || count(keep) != len(keep) || activity("purge-new") != 1 {
		t.Fatalf("first purge: old=%d keep=%d", count(old), count(keep))
	}
	old, _ = seed()
	f.s.purge(ctx)
	if count(old) != len(old) {
		t.Fatal("purge ran again inside the interval")
	}
	if out := f.call(token, "list_hosts"); out.Code != 200 || count(old) != len(old) {
		t.Fatalf("MCP request purged inside the interval: %d", out.Code)
	}
	f.s.purges.mu.Lock()
	f.s.purges.last[""] = time.Now().Add(-purgeInterval - time.Second)
	f.s.purges.mu.Unlock()
	if out := f.call(token, "list_hosts"); out.Code != 200 || count(old) != 0 {
		t.Fatalf("MCP request after the interval did not purge: %d old=%d", out.Code, count(old))
	}
}

func TestCleanStripsLineAndParagraphSeparators(t *testing.T) {
	in := "a\u2028b\u2029c\u0085d\u202ee\u200bf\nG\U000E0041h\ue000i\U000F0001j\u0378k"
	if got := clean(in, 255); got != "abcdefGhijk" {
		t.Fatalf("clean: %q", got)
	}
}

func TestMetadataDocumentInvalidationRevokesGrants(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	code := f.code(q)
	form := url.Values{"client_id": {id}, "redirect_uri": {q.Get("redirect_uri")}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.s.Token(rec, req)
	if rec.Code != 200 {
		t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	access := decodeJSON(t, rec)["access_token"].(string)
	if out := f.call(access, "list_hosts"); out.Code != 200 {
		t.Fatalf("metadata client token: %d", out.Code)
	}
	if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	f.s.cimdCache.forget()
	h.set(path, secretDoc(id), nil, 0)
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 {
		t.Fatalf("confidential refetched document accepted: %d", out.Code)
	}
	if out := f.call(access, "list_hosts"); out.Code != 401 {
		t.Fatalf("grant survived an invalid metadata document: %d", out.Code)
	}
	if n := auditCount(t, f.db, store.MCPEventClientMetadataInvalid, id); n != 1 {
		t.Fatalf("client_metadata_invalid audit rows: %d", n)
	}
}

func TestConsentStyleIsAllowedOnlyByHash(t *testing.T) {
	f := newFixture(t)
	out := f.browser("GET", "/oauth/authorize?"+f.authorizeQuery().Encode(), nil)
	sum := sha256.Sum256([]byte(consentStyle))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	csp := out.Header().Get("Content-Security-Policy")
	if out.Code != 200 || !strings.Contains(csp, "style-src "+hash+";") || strings.Contains(csp, "unsafe-inline") || !strings.Contains(out.Body.String(), "<style>"+consentStyle+"</style>") || !strings.Contains(consentStyle, "prefers-color-scheme:dark") {
		t.Fatalf("consent style policy: %d %q", out.Code, csp)
	}
}

func TestAdminConnectionListingIsRankGuarded(t *testing.T) {
	f := newFixture(t)
	target := newFixture(t)
	target.token(target.authorizeQuery())
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), middleware.UserIDKey, f.user)))
		})
	})
	r.Route("/api/v1/mcp", func(r chi.Router) {
		f.s.APIRoutes(r, pass, pass, func(*http.Request, string) int { return http.StatusForbidden })
	})
	out := httptest.NewRecorder()
	r.ServeHTTP(out, httptest.NewRequest("GET", "/api/v1/mcp/users/"+target.user+"/connections", nil))
	if out.Code != 403 || strings.Contains(out.Body.String(), "client_id") {
		t.Fatalf("guarded listing: %d %s", out.Code, out.Body.String())
	}
}

func (c *cimdCache) forget() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.failures = nil
	c.docs = nil
	c.global = cimdWindow{}
	c.contexts = nil
}

func (f *fixture) metadataToken(h *metadataHost, path string) (string, url.Values) {
	f.t.Helper()
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	code := f.code(q)
	form := url.Values{"client_id": {id}, "redirect_uri": {q.Get("redirect_uri")}, "grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {strings.Repeat("v", 43)}, "resource": {f.s.config.Issuer + Endpoint}}
	req := httptest.NewRequest("POST", "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	f.s.Token(rec, req)
	if rec.Code != 200 {
		f.t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	var tok struct {
		Access string `json:"access_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tok); err != nil {
		f.t.Fatal(err)
	}
	return tok.Access, q
}

func TestMetadataRefetchFailuresKeepExistingGrants(t *testing.T) {
	for name, tc := range map[string]struct {
		doc     string
		header  http.Header
		status  int
		consent int
	}{
		"403 challenge": {"<html>challenge</html>", http.Header{"Content-Type": {"text/html"}}, http.StatusForbidden, 200},
		"302 redirect":  {"", http.Header{"Location": {"https://example.com/maintenance"}}, http.StatusFound, 200},
		"HTML with 200": {"<html>maintenance</html>", http.Header{"Content-Type": {"text/html"}}, 0, 200},
		"404 not found": {"{}", nil, http.StatusNotFound, 400},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := newMetadataHost(t)
			f.s.cimd = h.dialer(true)
			path := "/" + uuid.NewString() + "/client"
			access, q := f.metadataToken(h, path)
			if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, q.Get("client_id")); err != nil {
				t.Fatal(err)
			}
			f.s.cimdCache.forget()
			h.set(path, tc.doc, tc.header, tc.status)
			if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != tc.consent {
				t.Fatalf("consent after %s: %d, want %d", name, out.Code, tc.consent)
			}
			if out := f.call(access, "list_hosts"); out.Code != 200 {
				t.Fatalf("existing grant revoked by %s: %d", name, out.Code)
			}
			if n := auditCount(t, f.db, store.MCPEventClientMetadataInvalid, q.Get("client_id")); n != 0 {
				t.Fatalf("%s audited an invalidation: %d", name, n)
			}
		})
	}
}

func TestMetadataNegativeCache(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	ctx := context.Background()
	id := h.set("/"+uuid.NewString(), "", nil, http.StatusForbidden)
	for i := 0; i < 3; i++ {
		if _, _, err := f.s.cachedClientMetadata(ctx, id); !isTransient(err) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if n := h.hits.Load(); n != 1 {
		t.Fatalf("failed fetch was retried %d times inside the negative cache window", n)
	}
	other := h.set("/"+uuid.NewString(), "", nil, http.StatusForbidden)
	if _, _, err := f.s.cachedClientMetadata(ctx, other); err == nil || h.hits.Load() != 2 {
		t.Fatalf("negative cache is not per URL: hits=%d", h.hits.Load())
	}
	f.s.cimdCache.mu.Lock()
	f.s.cimdCache.failures[id] = cimdFailure{err: f.s.cimdCache.failures[id].err, until: time.Now().Add(-time.Second)}
	f.s.cimdCache.mu.Unlock()
	h.set(strings.TrimPrefix(id, "https://example.com"), metadataDoc(id), nil, 0)
	if c, _, err := f.s.cachedClientMetadata(ctx, id); err != nil || c.ID != id || h.hits.Load() != 3 {
		t.Fatalf("refetch after the negative cache expired: %v hits=%d", err, h.hits.Load())
	}
}

func TestMetadataConcurrentFetchesAreCoalesced(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString()
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	h.mu.Lock()
	h.block = make(chan struct{})
	release := h.block
	h.mu.Unlock()
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, errs[i] = f.s.cachedClientMetadata(context.Background(), id)
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.hits.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d: %v", i, err)
		}
	}
	if n := h.hits.Load(); n != 1 {
		t.Fatalf("%d fetches for one URL, want 1", n)
	}
}

func contextFor(host string) context.Context {
	return hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: host})
}

func TestMetadataFetchBudgetPerContextAndProcess(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	missing := func() string { return h.set("/"+uuid.NewString(), "{}", nil, http.StatusNotFound) }
	fetch := func(host string) error {
		_, _, err := f.s.cachedClientMetadata(contextFor(host), missing())
		return err
	}
	for i := 0; i < cimdContextBudget; i++ {
		if err := fetch("a.example"); isTransient(err) {
			t.Fatalf("context a fetch %d refused: %v", i+1, err)
		}
	}
	if err := fetch("a.example"); !isTransient(err) || !strings.Contains(err.Error(), errBudgetExceeded) {
		t.Fatalf("context a over its sub-budget: %v", err)
	}
	for _, host := range []string{"b.example", "c.example"} {
		for i := 0; i < cimdContextBudget; i++ {
			if err := fetch(host); isTransient(err) {
				t.Fatalf("%s fetch %d refused: %v", host, i+1, err)
			}
		}
	}
	if err := fetch("d.example"); !isTransient(err) || !strings.Contains(err.Error(), errBudgetExceeded) {
		t.Fatalf("process budget not enforced: %v", err)
	}
	if n := h.hits.Load(); n != cimdFetchBudget {
		t.Fatalf("hits = %d, want %d", n, cimdFetchBudget)
	}
	f.s.cimdCache.mu.Lock()
	past := time.Now().Add(-cimdBudgetWindow)
	f.s.cimdCache.global.start = past
	f.s.cimdCache.contexts["a.example"].start = past
	f.s.cimdCache.mu.Unlock()
	if err := fetch("a.example"); err == nil || isTransient(err) || h.hits.Load() != cimdFetchBudget+1 {
		t.Fatalf("budget did not refill: %v hits=%d", err, h.hits.Load())
	}
}

func TestConsentReadsSettingsInsideTransaction(t *testing.T) {
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("scope", HostsRead+" "+PatchingRead+" "+PatchingWrite)
	out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil)
	id := regexp.MustCompile(`name="consent" value="([^"]+)"`).FindStringSubmatch(out.Body.String())[1]
	setSettings(t, f.db, true, false)
	out = f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"allow"}})
	if out.Code != 302 && out.Code != 303 {
		t.Fatalf("consent: %d %s", out.Code, out.Body.String())
	}
	var scopes string
	if err := f.db.RawQueryRow(context.Background(), `SELECT scopes::text FROM mcp_oauth_grants WHERE user_id=$1 AND revoked_at IS NULL`, f.user).Scan(&scopes); err != nil || strings.Contains(scopes, PatchingWrite) {
		t.Fatalf("grant scopes %s err %v", scopes, err)
	}
	id = f.consentID()
	setSettings(t, f.db, false, false)
	if out := f.browser("POST", "/oauth/authorize", url.Values{"consent": {id}, "decision": {"allow"}}); out.Code != 404 || f.liveGrants() != 1 {
		t.Fatalf("consent after MCP was switched off: %d grants=%d", out.Code, f.liveGrants())
	}
}

func secretDoc(id string) string {
	return strings.Replace(metadataDoc(id), `"client_name"`, `"client_secret":"s","client_name"`, 1)
}

func TestMetadataPolicyChangesKeepGrants(t *testing.T) {
	for name, tc := range map[string]struct {
		doc      func(id string) string
		audited  bool
		revoked  bool
		consents int
	}{
		"error body":     {func(string) string { return `{"error":"temporarily unavailable"}` }, false, false, 200},
		"custom scheme":  {func(id string) string { return metadataDoc(id, "claude://callback") }, true, false, 400},
		"redirect query": {func(id string) string { return metadataDoc(id, "http://localhost/callback?x=1") }, true, false, 400},
		"zwj in name": {func(id string) string {
			return strings.Replace(metadataDoc(id), "Metadata app", "Metadata \u200d app", 1)
		}, true, false, 400},
		"client secret":     {secretDoc, false, true, 400},
		"confidential auth": {func(id string) string { return strings.Replace(metadataDoc(id), `"none"`, `"client_secret_basic"`, 1) }, false, true, 400},
		"secret post":       {func(id string) string { return withAuth(id, "client_secret_post") }, false, true, 400},
		"secret jwt":        {func(id string) string { return withAuth(id, "client_secret_jwt") }, false, true, 400},
		"private key jwt":   {func(id string) string { return withAuth(id, "private_key_jwt") }, true, false, 400},
		"empty method":      {func(id string) string { return withAuth(id, "") }, true, false, 400},
		"null secret":       {func(id string) string { return withField(id, `"client_secret":null`) }, true, false, 400},
		"empty secret":      {func(id string) string { return withField(id, `"client_secret":""`) }, true, false, 400},
		"numeric secret":    {func(id string) string { return withField(id, `"client_secret":42`) }, true, false, 400},
		"expiry alone":      {func(id string) string { return withField(id, `"client_secret_expires_at":0`) }, true, false, 400},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := newMetadataHost(t)
			f.s.cimd = h.dialer(true)
			path := "/" + uuid.NewString() + "/client"
			access, q := f.metadataToken(h, path)
			id := q.Get("client_id")
			for attempt := 0; attempt < 2; attempt++ {
				if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-interval '1 minute' WHERE id=$1`, id); err != nil {
					t.Fatal(err)
				}
				f.s.cimdCache.forget()
				h.set(path, tc.doc(id), nil, 0)
				if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != tc.consents {
					t.Fatalf("consent: %d, want %d", out.Code, tc.consents)
				}
			}
			want := 200
			if tc.revoked {
				want = 401
			}
			if out := f.call(access, "list_hosts"); out.Code != want {
				t.Fatalf("existing grant: %d, want %d", out.Code, want)
			}
			rejectedRows := auditCount(t, f.db, store.MCPEventClientMetadataRejected, id)
			if (tc.audited && rejectedRows != 1) || (!tc.audited && rejectedRows != 0) {
				t.Fatalf("client_metadata_rejected rows: %d", rejectedRows)
			}
		})
	}
}

func TestMetadataNegativeCacheKeepsClassification(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString()
	id := h.set(path, "", nil, http.StatusForbidden)
	ctx := context.Background()
	if _, _, err := f.s.cachedClientMetadata(ctx, id); cimdErrorKind(err) != cimdTransient {
		t.Fatalf("first: %v", err)
	}
	h.set(path, secretDoc(id), nil, 0)
	for i := 0; i < 3; i++ {
		if _, _, err := f.s.cachedClientMetadata(ctx, id); cimdErrorKind(err) != cimdTransient {
			t.Fatalf("cached verdict changed on replay %d: %v", i, err)
		}
	}
}

func TestMetadataStaleCopyIsCappedAtSevenDays(t *testing.T) {
	for name, tc := range map[string]struct {
		age     string
		consent int
	}{"six days": {"6 days", 200}, "eight days": {"8 days", 400}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			h := newMetadataHost(t)
			f.s.cimd = h.dialer(true)
			path := "/" + uuid.NewString() + "/client"
			access, q := f.metadataToken(h, path)
			if _, err := f.db.Exec(context.Background(), `UPDATE mcp_oauth_clients SET metadata_expires_at=now()-$2::interval WHERE id=$1`, q.Get("client_id"), tc.age); err != nil {
				t.Fatal(err)
			}
			f.s.cimdCache.forget()
			h.set(path, "", nil, http.StatusServiceUnavailable)
			if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != tc.consent {
				t.Fatalf("consent with a copy expired %s ago: %d, want %d", tc.age, out.Code, tc.consent)
			}
			if out := f.call(access, "list_hosts"); out.Code != 200 {
				t.Fatalf("existing grant: %d", out.Code)
			}
		})
	}
}

func TestDefaultMetadataTrustIsExact(t *testing.T) {
	def := "https://claude.ai/oauth/claude-code-client-metadata,https://claude.ai/oauth/mcp-oauth-client-metadata"
	c, err := ParseConfig("https://patchmon.example", strings.Repeat("s", 32), "", def)
	if err != nil {
		t.Fatal(err)
	}
	for raw, want := range map[string]bool{
		"https://claude.ai/oauth/claude-code-client-metadata":   true,
		"https://claude.ai/oauth/mcp-oauth-client-metadata":     true,
		"https://claude.ai/oauth/x":                             false,
		"https://claude.ai/oauth/claude-code-client-metadata/x": false,
		"https://claude.ai/oauth/claude-code-client-metadatax":  false,
	} {
		if got := c.trustsMetadataURL(raw); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	f.s.config.CIMDTrustedPrefixes = c.CIMDTrustedPrefixes
	if out := f.browser("GET", "/oauth/authorize?"+f.metadataQuery("https://claude.ai/oauth/"+uuid.NewString(), "http://127.0.0.1:43123/callback").Encode(), nil); out.Code != 400 || h.hits.Load() != 0 {
		t.Fatalf("random path under the default trust: %d hits=%d", out.Code, h.hits.Load())
	}
	f.s.config.CIMDTrustedPrefixes = []string{"https://example.com/clients/"}
	path := "/clients/" + uuid.NewString()
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), nil, 0)
	if out := f.browser("GET", "/oauth/authorize?"+f.metadataQuery(id, "http://127.0.0.1:43123/callback").Encode(), nil); out.Code != 200 || h.hits.Load() != 1 {
		t.Fatalf("configured prefix: %d hits=%d", out.Code, h.hits.Load())
	}
}

func withAuth(id, method string) string {
	return strings.Replace(metadataDoc(id), `"token_endpoint_auth_method":"none"`, `"token_endpoint_auth_method":"`+method+`"`, 1)
}

func withField(id, field string) string {
	return strings.Replace(metadataDoc(id), `"client_name"`, field+`,"client_name"`, 1)
}

func TestMetadataSuccessIsSharedAcrossContexts(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	path := "/" + uuid.NewString() + "/client"
	id := h.set(path, "", nil, 0)
	h.set(path, metadataDoc(id), http.Header{"Cache-Control": {"max-age=600"}}, 0)
	for i := 0; i < 5; i++ {
		c, ttl, err := f.s.cachedClientMetadata(contextFor(fmt.Sprintf("ctx%d.example", i)), id)
		if err != nil || c.ID != id || ttl <= 0 || ttl > 10*time.Minute {
			t.Fatalf("context %d: %v %v", i, err, ttl)
		}
	}
	if n := h.hits.Load(); n != 1 {
		t.Fatalf("5 contexts caused %d upstream fetches, want 1", n)
	}
	q := f.metadataQuery(id, "http://127.0.0.1:43123/callback")
	for i := 0; i < 5; i++ {
		if _, err := f.db.Exec(context.Background(), `DELETE FROM mcp_oauth_clients WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 200 {
			t.Fatalf("consent %d: %d", i, out.Code)
		}
		var expires time.Time
		if err := f.db.RawQueryRow(context.Background(), `SELECT metadata_expires_at FROM mcp_oauth_clients WHERE id=$1 AND source='metadata_document'`, id).Scan(&expires); err != nil || time.Until(expires) <= 0 {
			t.Fatalf("consent %d did not cache the document in the context database: %v", i, err)
		}
	}
	if n := h.hits.Load(); n != 1 {
		t.Fatalf("consents without a cached row caused %d upstream fetches, want 1", n)
	}
	f.s.cimdCache.mu.Lock()
	d := f.s.cimdCache.docs[id]
	d.until = time.Now().Add(-time.Second)
	f.s.cimdCache.docs[id] = d
	f.s.cimdCache.mu.Unlock()
	if _, _, err := f.s.cachedClientMetadata(context.Background(), id); err != nil || h.hits.Load() != 2 {
		t.Fatalf("expired in-process copy not refetched: %v hits=%d", err, h.hits.Load())
	}
}

func TestMetadataDocumentCacheIsBounded(t *testing.T) {
	var c cimdCache
	now := time.Now()
	c.keep("a", Client{ID: "a"}, time.Minute, 2, now)
	c.keep("b", Client{ID: "b"}, time.Second, 2, now)
	c.keep("c", Client{ID: "c"}, time.Minute, 2, now)
	if _, _, ok := c.document("c", now); ok || len(c.docs) != 2 {
		t.Fatalf("cache grew past its bound: %d", len(c.docs))
	}
	later := now.Add(2 * time.Second)
	c.keep("c", Client{ID: "c"}, time.Minute, 2, later)
	if _, _, ok := c.document("c", later); !ok || len(c.docs) != 2 {
		t.Fatalf("expired entry not pruned: %d", len(c.docs))
	}
	c.keep("a", Client{ID: "a2"}, time.Minute, 2, later)
	if got, _, ok := c.document("a", later); !ok || got.ID != "a2" {
		t.Fatal("an existing entry was not refreshed at the bound")
	}
}
