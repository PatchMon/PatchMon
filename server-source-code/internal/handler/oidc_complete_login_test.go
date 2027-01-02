package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestCompleteOidcLoginRefusesWithoutSession(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{cfg: &config.Config{JWTSecret: jtiTestSecret, JWTExpiresIn: "15m"}, sessions: store.NewSessionsStore(d), users: users}

	call := func(u *models.User) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.CompleteOidcLogin(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil), u, "")
		return w
	}

	gone := call(&models.User{ID: uuid.New().String(), Username: "gone", Role: "superadmin", IsActive: true})
	if gone.Code != http.StatusFound || gone.Header().Get("Location") != "/login?error=Authentication+failed" {
		t.Fatalf("user without a row: %d %q, want 302 to the login error", gone.Code, gone.Header().Get("Location"))
	}
	if c := gone.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Fatalf("user without a row got cookies: %v", c)
	}

	u := &models.User{ID: uuid.New().String(), Username: "c" + uuid.New().String()[:12], Email: "c" + uuid.New().String()[:8] + "@example.com", Role: "user", IsActive: true}
	if err := users.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	ok := call(u)
	if ok.Code != http.StatusFound || strings.HasPrefix(ok.Header().Get("Location"), "/login?error") {
		t.Fatalf("existing user: %d %q, want a successful redirect", ok.Code, ok.Header().Get("Location"))
	}
	if !strings.Contains(strings.Join(ok.Header().Values("Set-Cookie"), "\n"), "token=") {
		t.Fatalf("existing user got no token cookie: %v", ok.Header().Values("Set-Cookie"))
	}
}

func TestPasswordAndDiscordLoginsRefuseWithoutSession(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := &AuthHandler{cfg: &config.Config{JWTSecret: jtiTestSecret, JWTExpiresIn: "15m"}, sessions: store.NewSessionsStore(d), users: users}
	gone := &models.User{ID: uuid.New().String(), Username: "gone", Role: "superadmin", IsActive: true}

	w := httptest.NewRecorder()
	h.completeLogin(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil), gone, false, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("password login of a user who is gone: %d, want 401", w.Code)
	}
	if c := w.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Fatalf("password login without a session got cookies: %v", c)
	}

	w = httptest.NewRecorder()
	h.CompleteDiscordLogin(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/callback", nil), gone, "")
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?error=Authentication+failed" {
		t.Fatalf("discord login without a session: %d %q", w.Code, w.Header().Get("Location"))
	}
	if c := w.Header().Values("Set-Cookie"); len(c) != 0 {
		t.Fatalf("discord login without a session got cookies: %v", c)
	}

	u := &models.User{ID: uuid.New().String(), Username: "p" + uuid.New().String()[:12], Email: "p" + uuid.New().String()[:8] + "@example.com", Role: "user", IsActive: true}
	if err := users.Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	h.completeLogin(w, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil), u, false, "", "")
	if w.Code != http.StatusOK || !strings.Contains(strings.Join(w.Header().Values("Set-Cookie"), "\n"), "token=") {
		t.Fatalf("password login: %d %v", w.Code, w.Header().Values("Set-Cookie"))
	}
	w = httptest.NewRecorder()
	h.CompleteDiscordLogin(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord/callback", nil), u, "")
	if w.Code != http.StatusFound || strings.HasPrefix(w.Header().Get("Location"), "/login?error") {
		t.Fatalf("discord login: %d %q", w.Code, w.Header().Get("Location"))
	}
}
