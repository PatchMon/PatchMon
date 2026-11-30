package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	apiTokenTestPassword = "Router-Test-Pass-9!"
	tokenRouteRefused    = "not available to API tokens"
	tokenScopeRefused    = "missing a required scope"
)

type apiTokenEnv struct {
	t      *testing.T
	h      http.Handler
	d      *database.DB
	tokens *store.UserApiTokenStore
	hash   string
}

func newApiTokenEnv(t *testing.T) *apiTokenEnv {
	t.Helper()
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	// Let one test call every route without tripping the limiter.
	cfg.RateLimitMax, cfg.AuthRateLimitMax = 100000, 100000
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	hash, err := bcrypt.GenerateFromPassword([]byte(apiTokenTestPassword), 12)
	if err != nil {
		t.Fatal(err)
	}
	h, _ := NewRouter(context.Background(), cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, slog.New(slog.DiscardHandler), nil)
	return &apiTokenEnv{t, h, d, store.NewUserApiTokenStore(d), string(hash)}
}

func (e *apiTokenEnv) user(role string) *models.User {
	e.t.Helper()
	u := &models.User{
		ID: uuid.NewString(), Username: "tok" + uuid.NewString()[:8],
		Email: "tok-" + uuid.NewString()[:8] + "@example.com",
		Role:  role, IsActive: true, PasswordHash: &e.hash,
	}
	if err := store.NewUsersStore(e.d).Create(context.Background(), u); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _, _ = e.d.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, u.ID) })
	return u
}

// token stores a token directly, bypassing the create handler's checks.
func (e *apiTokenEnv) token(userID string, scopes ...string) string {
	e.t.Helper()
	raw := middleware.UserApiTokenPrefix + uuid.NewString()
	_, err := e.tokens.Create(context.Background(), db.CreateUserApiTokenParams{
		ID: uuid.NewString(), UserID: userID, Name: "t", TokenHash: middleware.HashUserApiToken(raw), Scopes: scopes,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return raw
}

func (e *apiTokenEnv) do(method, path, bearer, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *apiTokenEnv) login(u *models.User) string {
	e.t.Helper()
	rec := e.do(http.MethodPost, "/auth/login", "", `{"username":"`+u.Username+`","password":"`+apiTokenTestPassword+`"}`)
	var resp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Token == "" {
		e.t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	return resp.Token
}

func (e *apiTokenEnv) want(rec *httptest.ResponseRecorder, code int, contains string) {
	e.t.Helper()
	if rec.Code != code || !strings.Contains(rec.Body.String(), contains) {
		e.t.Fatalf("got %d %s, want %d containing %q", rec.Code, rec.Body.String(), code, contains)
	}
}

var routeParam = regexp.MustCompile(`\{[^}]+\}`)

// takesApiTokens reports whether the route runs AuthWithUserApiToken.
func takesApiTokens(mws []func(http.Handler) http.Handler) bool {
	return slices.ContainsFunc(mws, func(mw func(http.Handler) http.Handler) bool {
		return strings.Contains(runtime.FuncForPC(reflect.ValueOf(mw).Pointer()).Name(), "AuthWithUserApiToken")
	})
}

// Walks every route that accepts tokens, in both directions: nothing outside
// the allowlist answers one, and every allowlist entry is a real, gated route.
// Routes without the token middleware are not called: they are public and some
// reach outside services.
func TestApiTokenReachesOnlyAllowlistedRoutes(t *testing.T) {
	e := newApiTokenEnv(t)
	// A scope no route asks for, so no handler behind a permission ever runs.
	tok := e.token(e.user("superadmin").ID, "none")
	seen := map[string]bool{}
	refused := 0
	err := chi.Walk(e.h.(chi.Routes), func(method, route string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		if !takesApiTokens(mws) {
			return nil
		}
		path := strings.TrimPrefix(route, "/api/v1")
		want := tokenRouteRefused
		if middleware.ApiTokenRouteAllowed(method, path) {
			seen[method+" "+path] = true
			if path == "/version/current" || path == "/agent/version" {
				return nil
			}
			want = tokenScopeRefused
		} else {
			refused++
		}
		rec := e.do(method, routeParam.ReplaceAllString(path, uuid.NewString()), tok, "{}")
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s %s: got %d %s, want %q", method, path, rec.Code, rec.Body.String(), want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range middleware.ApiTokenRouteList() {
		if !seen[r] {
			t.Errorf("allowlist entry %q matches no route", r)
		}
	}
	if refused == 0 {
		t.Error("no route refused the token; the walk is not exercising the router")
	}
	t.Logf("%d allowed, %d refused", len(seen), refused)
}

func TestApiTokenRefusedOnSensitiveRoutes(t *testing.T) {
	e := newApiTokenEnv(t)
	tok := e.token(e.user("superadmin").ID, append([]string{"can_manage_settings", "can_manage_users"}, middleware.ApiTokenScopes...)...)
	id := uuid.NewString()
	for _, r := range [][2]string{
		{"GET", "/search?q=a"}, {"POST", "/hosts/create"}, {"POST", "/hosts/" + id + "/regenerate-credentials"},
		{"PATCH", "/hosts/" + id + "/connection"}, {"GET", "/api-tokens"}, {"POST", "/api-tokens"},
		{"DELETE", "/api-tokens/" + id}, {"GET", "/auth/profile"}, {"PUT", "/auth/change-password"},
		{"GET", "/auth/admin/users"}, {"GET", "/settings"}, {"GET", "/auto-enrollment/tokens"}, {"POST", "/ai/assist"},
	} {
		rec := e.do(r[0], r[1], tok, "{}")
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), tokenRouteRefused) {
			t.Errorf("%s %s: got %d %s", r[0], r[1], rec.Code, rec.Body.String())
		}
	}
}

// Calls every allowlisted GET with every scope and looks for a host's stored
// agent credential in the answer.
func TestApiTokenReadsNoAgentCredential(t *testing.T) {
	e := newApiTokenEnv(t)
	ctx := context.Background()
	id, secret := uuid.NewString(), "agent-secret-"+uuid.NewString()
	host := &models.Host{ID: id, FriendlyName: "cred-" + id, ApiID: "patchmon_" + id[:8], ApiKey: secret, Status: "active"}
	if err := store.NewHostsStore(e.d).Create(ctx, host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.d.Exec(ctx, `DELETE FROM hosts WHERE id = $1`, id) })
	tok := e.token(e.user("superadmin").ID, middleware.ApiTokenScopes...)
	get := func(path string) (rec *httptest.ResponseRecorder) {
		// Handlers that need a queue or agent registry panic without one.
		defer func() {
			if recover() != nil {
				rec = nil
			}
		}()
		return e.do(http.MethodGet, path, tok, "")
	}
	answered, sawHost := 0, 0
	for _, r := range middleware.ApiTokenRouteList() {
		path, ok := strings.CutPrefix(r, "GET ")
		if !ok || path == "/agent/version" || path == "/version/current" {
			continue
		}
		rec := get(routeParam.ReplaceAllString(path, id))
		if rec == nil || rec.Code >= 500 {
			t.Logf("not checked: %s", r)
			continue
		}
		answered++
		body := rec.Body.String()
		if strings.Contains(body, id) {
			sawHost++
		}
		if strings.Contains(body, secret) || regexp.MustCompile(`(?i)"(api_?key|token_?secret)[^"]*"\s*:`).MatchString(body) {
			t.Errorf("%s returns a credential: %s", r, body)
		}
	}
	t.Logf("%d answered, %d included the host", answered, sawHost)
	if sawHost < 3 {
		t.Error("the host never showed up; this test is not checking anything")
	}
}

func TestApiTokenIsLimitedByScopeAndRole(t *testing.T) {
	e := newApiTokenEnv(t)
	admin := e.user("superadmin")
	e.want(e.do("GET", "/hosts", e.token(admin.ID, "can_view_hosts"), ""), 200, "")
	e.want(e.do("GET", "/packages", e.token(admin.ID, "can_view_hosts"), ""), 403, tokenScopeRefused)
	e.want(e.do("GET", "/version/current", e.token(admin.ID, "can_view_hosts"), ""), 200, "")

	// The role is read live: a scope the role lacks gives nothing.
	u := e.user("superadmin")
	tok := e.token(u.ID, "can_manage_hosts", "can_view_hosts")
	body := `{"groupIds":[]}`
	path := "/hosts/" + uuid.NewString() + "/groups"
	if rec := e.do("PUT", path, tok, body); rec.Code == 403 {
		t.Fatalf("superadmin token refused: %s", rec.Body.String())
	}
	if _, err := e.d.Exec(context.Background(), `UPDATE users SET role = 'readonly' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if rec := e.do("PUT", path, tok, body); rec.Code != 403 || strings.Contains(rec.Body.String(), tokenScopeRefused) {
		t.Fatalf("demoted owner: got %d %s", rec.Code, rec.Body.String())
	}
}

func TestApiTokenAuthenticationStates(t *testing.T) {
	e := newApiTokenEnv(t)
	ctx := context.Background()
	u := e.user("superadmin")
	tok := e.token(u.ID, "can_view_hosts")
	hash := middleware.HashUserApiToken(tok)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	e.want(e.do("GET", "/hosts", tok+"x", ""), 401, "Invalid API token")

	// Header only: a cookie must not authenticate.
	req := httptest.NewRequest("GET", "/api/v1/hosts", nil)
	req.AddCookie(&http.Cookie{Name: "token", Value: tok})
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	e.want(rec, 401, "")

	e.want(e.do("GET", "/hosts", tok, ""), 200, "")
	var used time.Time
	if err := e.d.RawQueryRow(ctx, `SELECT last_used_at FROM user_api_tokens WHERE token_hash = $1`, hash).Scan(&used); err != nil {
		t.Fatalf("last_used_at not set: %v", err)
	}
	e.want(e.do("GET", "/hosts", tok, ""), 200, "")
	var again time.Time
	if err := e.d.RawQueryRow(ctx, `SELECT last_used_at FROM user_api_tokens WHERE token_hash = $1`, hash).Scan(&again); err != nil || !again.Equal(used) {
		t.Fatalf("last_used_at written on every request: %v %v %v", used, again, err)
	}

	exec(`UPDATE users SET tfa_enrolment_required = true WHERE id = $1`, u.ID)
	e.want(e.do("GET", "/hosts", tok, ""), 403, middleware.TfaEnrolmentRequiredCode)
	exec(`UPDATE users SET tfa_enrolment_required = false, password_change_required = true WHERE id = $1`, u.ID)
	e.want(e.do("GET", "/hosts", tok, ""), 403, middleware.PasswordChangeRequiredCode)
	exec(`UPDATE users SET password_change_required = false, is_active = false WHERE id = $1`, u.ID)
	e.want(e.do("GET", "/hosts", tok, ""), 401, "inactive")
	exec(`UPDATE users SET is_active = true WHERE id = $1`, u.ID)
	exec(`UPDATE user_api_tokens SET expires_at = NOW() - interval '1 second' WHERE token_hash = $1`, hash)
	e.want(e.do("GET", "/hosts", tok, ""), 401, "expired")
}

func TestApiTokenLookupFailureIsNotAnAuthFailure(t *testing.T) {
	e := newApiTokenEnv(t)
	tok := e.token(e.user("superadmin").ID, "can_view_hosts")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", "/api/v1/hosts", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+tok)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized || rec.Code < 500 {
		t.Fatalf("database error reported as %d", rec.Code)
	}
}

func TestApiTokenLifecycle(t *testing.T) {
	e := newApiTokenEnv(t)
	admin := e.user("superadmin")
	reader := e.user("readonly")
	as, ro := e.login(admin), e.login(reader)

	for name, body := range map[string]string{
		"no scopes":      `{"name":"a"}`,
		"no name":        `{"name":"  ","scopes":["can_view_hosts"]}`,
		"unknown scope":  `{"name":"a","scopes":["nope"]}`,
		"settings scope": `{"name":"a","scopes":["can_manage_settings"]}`,
		"users scope":    `{"name":"a","scopes":["can_manage_users"]}`,
		"remote access":  `{"name":"a","scopes":["can_use_remote_access"]}`,
		"past expiry":    `{"name":"a","scopes":["can_view_hosts"],"expires_at":"2020-01-01T00:00:00Z"}`,
		"local expiry":   `{"name":"a","scopes":["can_view_hosts"],"expires_at":"2099-01-01T00:00"}`,
		"long name":      `{"name":"` + strings.Repeat("a", 101) + `","scopes":["can_view_hosts"]}`,
		"nul in name":    `{"name":"a\u0000","scopes":["can_view_hosts"]}`,
		"bad json":       `nope`,
	} {
		if rec := e.do("POST", "/api-tokens", as, body); rec.Code != 400 {
			t.Errorf("%s: got %d %s", name, rec.Code, rec.Body.String())
		}
	}
	e.want(e.do("POST", "/api-tokens", ro, `{"name":"a","scopes":["can_manage_hosts"]}`), 403, "can_manage_hosts")

	// 100 characters, not bytes.
	rec := e.do("POST", "/api-tokens", as, `{"name":"`+strings.Repeat("é", 100)+`","scopes":["can_view_hosts","can_view_hosts"],"expires_at":"2099-01-01T00:00:00+02:00"}`)
	e.want(rec, 201, `"scopes":["can_view_hosts"]`)
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("token response may be cached")
	}
	var created struct {
		ID, Token string
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if !created.ExpiresAt.Equal(time.Date(2098, 12, 31, 22, 0, 0, 0, time.UTC)) {
		t.Errorf("expiry shifted: %v", created.ExpiresAt)
	}
	e.want(e.do("GET", "/hosts", created.Token, ""), 200, "")
	list := e.do("GET", "/api-tokens", as, "")
	e.want(list, 200, created.ID)
	if strings.Contains(list.Body.String(), created.Token) || strings.Contains(list.Body.String(), middleware.HashUserApiToken(created.Token)) {
		t.Error("list exposes the token or its hash")
	}
	e.want(e.do("GET", "/api-tokens", ro, ""), 200, "[]")

	// Nobody else can revoke it, not even a superadmin, and nothing reveals it exists.
	e.want(e.do("DELETE", "/api-tokens/"+created.ID, ro, ""), 404, "")
	e.want(e.do("DELETE", "/api-tokens/"+created.ID, e.login(e.user("superadmin")), ""), 404, "")
	e.want(e.do("DELETE", "/api-tokens/not-a-uuid", as, ""), 404, "")
	e.want(e.do("GET", "/hosts", created.Token, ""), 200, "")
	e.want(e.do("DELETE", "/api-tokens/"+created.ID, as, ""), 200, "")
	e.want(e.do("DELETE", "/api-tokens/"+created.ID, as, ""), 404, "")
	e.want(e.do("GET", "/hosts", created.Token, ""), 401, "Invalid API token")

	var audits int
	if err := e.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE user_id = $1 AND event IN ('api_token_created','api_token_revoked')`, admin.ID).Scan(&audits); err != nil || audits != 2 {
		t.Errorf("audit rows = %d, err %v; want 2", audits, err)
	}
}

func TestApiTokenCapHoldsUnderConcurrency(t *testing.T) {
	e := newApiTokenEnv(t)
	u := e.user("superadmin")
	s := e.login(u)
	codes := make([]int, store.MaxUserApiTokens+10)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() {
			codes[i] = e.do("POST", "/api-tokens", s, `{"name":"a","scopes":["can_view_hosts"]}`).Code
		})
	}
	wg.Wait()
	got := map[int]int{}
	for _, c := range codes {
		got[c]++
	}
	if got[201] != store.MaxUserApiTokens || got[409] != 10 {
		t.Fatalf("status counts %v", got)
	}
}

func TestApiTokensDieWithAccountChanges(t *testing.T) {
	e := newApiTokenEnv(t)
	admin := e.user("superadmin")
	as := e.login(admin)
	const next = "Another-Pass-77!x"
	for name, change := range map[string]func(u *models.User) *httptest.ResponseRecorder{
		"deactivation": func(u *models.User) *httptest.ResponseRecorder {
			return e.do("PUT", "/auth/admin/users/"+u.ID, as, `{"is_active":false}`)
		},
		"admin password reset": func(u *models.User) *httptest.ResponseRecorder {
			return e.do("POST", "/auth/admin/users/"+u.ID+"/reset-password", as, `{"newPassword":"`+next+`"}`)
		},
		"tfa reset": func(u *models.User) *httptest.ResponseRecorder {
			if _, err := e.d.Exec(context.Background(), `UPDATE users SET tfa_enabled = true, tfa_secret = 'x' WHERE id = $1`, u.ID); err != nil {
				t.Fatal(err)
			}
			return e.do("POST", "/auth/admin/users/"+u.ID+"/reset-tfa", as, `{"password":"`+apiTokenTestPassword+`","reason":"test"}`)
		},
		"own password change": func(u *models.User) *httptest.ResponseRecorder {
			return e.do("PUT", "/auth/change-password", e.login(u), `{"currentPassword":"`+apiTokenTestPassword+`","newPassword":"`+next+`"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := e.user("user")
			tok := e.token(u.ID, "can_view_hosts")
			if rec := change(u); rec.Code != 200 {
				t.Fatalf("change: %d %s", rec.Code, rec.Body.String())
			}
			// Reactivating must not bring the token back.
			if _, err := e.d.Exec(context.Background(), `UPDATE users SET is_active = true WHERE id = $1`, u.ID); err != nil {
				t.Fatal(err)
			}
			if rec := e.do("GET", "/hosts", tok, ""); rec.Code != 401 {
				t.Fatalf("token survived: %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// On a route that accepts either of two permissions, the token and the role
// must agree on the same one.
func TestApiTokenScopeAndRoleMustShareAPermission(t *testing.T) {
	e := newApiTokenEnv(t)
	ctx := context.Background()
	role := "only-hosts-" + uuid.NewString()[:8]
	if _, err := e.d.Exec(ctx, `INSERT INTO role_permissions (id, role, can_view_hosts, can_view_dashboard, updated_at) VALUES ($1, $2, true, false, NOW())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = e.d.Exec(ctx, `DELETE FROM role_permissions WHERE role = $1`, role) })
	u := e.user("superadmin")
	if _, err := e.d.Exec(ctx, `UPDATE users SET role = $2 WHERE id = $1`, u.ID, role); err != nil {
		t.Fatal(err)
	}
	mw := middleware.AuthWithUserApiToken(nil, nil, nil, e.tokens, nil)
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(mw)
		r.With(middleware.RequireAnyPermission(store.NewPermissionsStore(e.d), "can_view_hosts", "can_view_dashboard")).
			Get("/api/v1/hosts", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	})
	for scope, want := range map[string]int{"can_view_hosts": 204, "can_view_dashboard": 403} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts", nil)
		req.Header.Set("Authorization", "Bearer "+e.token(u.ID, scope))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("scope %s: got %d, want %d", scope, rec.Code, want)
		}
	}
}
