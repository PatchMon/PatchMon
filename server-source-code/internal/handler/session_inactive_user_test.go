package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/go-chi/chi/v5"
)

func TestSessionOfDeactivatedUserIsRefused(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	cfg := &config.Config{JWTSecret: "inactive-test-secret-0123456789abcdef"}
	mint := &AuthHandler{cfg: cfg}

	r := chi.NewRouter()
	r.With(middleware.AuthWithSessionCheck(cfg, x.sessions, nil, nil)).Get("/api/v1/hosts", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	u := x.mkUser(ctx, "user", false)
	sid := x.mkSession(ctx, u.ID)
	tok, err := mint.createAccessToken(u.ID, u.Role, sid, 600)
	if err != nil {
		t.Fatal(err)
	}
	do := func() int {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/hosts", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	if got := do(); got != http.StatusOK {
		t.Fatalf("active user: %d, want 200", got)
	}
	if _, err := d.Exec(ctx, `UPDATE users SET is_active = false WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if got := do(); got != http.StatusUnauthorized {
		t.Fatalf("deactivated user with a live session: %d, want 401", got)
	}
	if _, err := x.sessions.GetAuthState(ctx, sid, u.ID); err == nil {
		t.Fatal("GetAuthState returned a state for a deactivated user")
	}
}
