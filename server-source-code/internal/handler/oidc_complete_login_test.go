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
