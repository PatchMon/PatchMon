package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var routeParam = regexp.MustCompile(`\{[^}]+\}`)

func TestRouterCookieWritesMustComeFromTheAppsOrigin(t *testing.T) {
	t.Setenv("ENV_FILE", "/nonexistent")
	t.Setenv("DATABASE_URL", pgtest.URL(t))
	t.Setenv("JWT_SECRET", "router-test-secret-0123456789abcdef")
	t.Setenv("AI_ENCRYPTION_KEY", "router-test-encryption-key-0123456")
	t.Setenv("APP_ENV", "development")
	t.Setenv("CORS_ORIGIN", "http://a.example.com")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	const password = "Router-Origin-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	u := &models.User{ID: uuid.NewString(), Username: "origin" + uuid.NewString()[:6], Email: "origin-" + uuid.NewString()[:8] + "@example.com",
		Role: "superadmin", IsActive: true, PasswordHash: &hashStr}
	if err := store.NewUsersStore(d).Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	send := func(method, path, origin string, cookies []*http.Cookie, bearer string) *httptest.ResponseRecorder {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		req := httptest.NewRequest(method, "http://a.example.com"+path, strings.NewReader(`{"username":"`+u.Username+`","password":"`+password+`"}`)).WithContext(reqCtx)
		req.Header.Set("Content-Type", "text/plain")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	login := send(http.MethodPost, "/api/v1/auth/login", "http://a.example.com", nil, "")
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	cookies := login.Result().Cookies()
	var token string
	for _, c := range cookies {
		if c.Name == "token" {
			token = c.Value
		}
	}
	refused := func(rec *httptest.ResponseRecorder) bool {
		return rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), `"origin_mismatch"`)
	}

	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("router is %T, not chi.Routes", h)
	}
	type route struct{ method, path string }
	var unsafe []route
	if err := chi.Walk(routes, func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if changesStateMethod(method) && strings.HasPrefix(pattern, "/api/v1/") {
			path := strings.ReplaceAll(routeParam.ReplaceAllString(pattern, "00000000-0000-0000-0000-000000000000"), "*", "x")
			unsafe = append(unsafe, route{method, path})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	stale := []*http.Cookie{{Name: "token", Value: "not-a-token"}}
	checked := 0
	for _, rt := range unsafe {
		anon := send(rt.method, rt.path, "", nil, "")
		if anon.Code != http.StatusUnauthorized || strings.TrimSpace(anon.Body.String()) != `{"error":"Unauthorized"}` {
			continue
		}
		checked++
		if rec := send(rt.method, rt.path, "http://b.example.com", stale, ""); !refused(rec) {
			t.Errorf("%s %s with a session cookie from another origin: %d %s", rt.method, rt.path, rec.Code, rec.Body.String())
		}
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"a session cookie from the app's origin": send(rt.method, rt.path, "http://a.example.com", stale, ""),
			"a session cookie and no Origin":         send(rt.method, rt.path, "", stale, ""),
			"a bearer token from another origin":     send(rt.method, rt.path, "http://b.example.com", nil, "not-a-token"),
		} {
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("%s %s with %s: %d %s, want 401 from token validation", rt.method, rt.path, name, rec.Code, rec.Body.String())
			}
		}
	}
	if checked < 100 {
		t.Fatalf("only %d state-changing session routes found; the walk is not reaching the router", checked)
	}
	t.Logf("checked %d state-changing session routes", checked)
	if rec := send(http.MethodPost, "/api/v1/host-groups", "http://b.example.com", cookies, ""); !refused(rec) {
		t.Errorf("signed-in write from another origin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(http.MethodPost, "/api/v1/host-groups", "http://a.example.com", cookies, ""); rec.Code != http.StatusBadRequest && rec.Code != http.StatusCreated {
		t.Errorf("signed-in write from the app's origin: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(http.MethodPost, "/api/v1/host-groups", "http://b.example.com", nil, token); refused(rec) {
		t.Errorf("bearer write from another origin was refused")
	}
	if rec := send(http.MethodPost, "/api/v1/auth/logout", "http://b.example.com", cookies, ""); !refused(rec) {
		t.Errorf("sign-out from another origin: %d", rec.Code)
	}
	if rec := send(http.MethodPost, "/api/v1/auth/refresh", "http://b.example.com", cookies, ""); !refused(rec) {
		t.Errorf("refresh from another origin: %d", rec.Code)
	}
}

func changesStateMethod(m string) bool {
	switch m {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}
