package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestRouterLogoutRefusesOtherOrigins(t *testing.T) {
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

	const password = "Router-Logout-Pass-9!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	hashStr := string(hash)
	u := &models.User{
		ID: uuid.New().String(), Username: "logout" + uuid.New().String()[:6], Email: "logout-" + uuid.New().String()[:8] + "@example.com",
		Role: "superadmin", IsActive: true, PasswordHash: &hashStr,
	}
	if err := store.NewUsersStore(d).Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	h := NewRouter(ctx, cfg, d, rdb, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	send := func(method, path, body, origin string, cookies []*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://a.example.com"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := send(http.MethodPost, "/api/v1/auth/login", `{"username":"`+u.Username+`","password":"`+password+`"}`, "http://a.example.com", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	profile := func() int { return send(http.MethodGet, "/api/v1/auth/profile", "", "", cookies).Code }
	if c := profile(); c != http.StatusOK {
		t.Fatalf("profile after login: %d", c)
	}

	if rec := send(http.MethodPost, "/api/v1/auth/logout", "", "http://b.example.com", cookies); rec.Code != http.StatusForbidden {
		t.Fatalf("logout from a sibling subdomain: %d %s, want 403", rec.Code, rec.Body.String())
	}
	if c := profile(); c != http.StatusOK {
		t.Fatalf("session ended by a sibling subdomain's sign-out: profile %d", c)
	}
	if rec := send(http.MethodPost, "/api/v1/auth/logout", "", "http://a.example.com", cookies); rec.Code != http.StatusOK {
		t.Fatalf("same-origin logout: %d %s", rec.Code, rec.Body.String())
	}
	if c := profile(); c != http.StatusUnauthorized {
		t.Fatalf("profile after same-origin logout: %d, want 401", c)
	}
}
