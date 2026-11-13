package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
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
		u.IsActive = false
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
			deactivateErr = users.UpdateKeepingAdmin(ctx, u, spare, "192.0.2.1")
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
	h.set(path, metadataDoc("https://example.com/someone-else"), nil, 0)
	if out := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); out.Code != 400 {
		t.Fatalf("invalid refetched document accepted: %d", out.Code)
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
	c.spent = 0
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

func TestMetadataFetchBudgetIsProcessWide(t *testing.T) {
	f := newFixture(t)
	h := newMetadataHost(t)
	f.s.cimd = h.dialer(true)
	ctx := context.Background()
	for i := 0; i < cimdFetchBudget; i++ {
		if _, _, err := f.s.cachedClientMetadata(ctx, h.set("/"+uuid.NewString(), "{}", nil, http.StatusNotFound)); err == nil {
			t.Fatal("missing document fetched")
		}
	}
	_, _, err := f.s.cachedClientMetadata(ctx, h.set("/"+uuid.NewString(), "{}", nil, http.StatusNotFound))
	if !isTransient(err) || !strings.Contains(err.Error(), errBudgetExceeded) || h.hits.Load() != cimdFetchBudget {
		t.Fatalf("over budget: %v hits=%d", err, h.hits.Load())
	}
	f.s.cimdCache.mu.Lock()
	f.s.cimdCache.windowStart = time.Now().Add(-cimdBudgetWindow)
	f.s.cimdCache.mu.Unlock()
	if _, _, err := f.s.cachedClientMetadata(ctx, h.set("/"+uuid.NewString(), "{}", nil, http.StatusNotFound)); err == nil || isTransient(err) || h.hits.Load() != cimdFetchBudget+1 {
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
