package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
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
	in := "a\u2028b\u2029c\u0085d\u202ee\u200bf\nG\U000E0041h"
	if got := clean(in, 255); got != "abcdefGh" {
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
