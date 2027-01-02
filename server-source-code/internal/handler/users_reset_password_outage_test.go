package handler

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestResetPasswordLookupFailureIsUnavailable(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newTfaResetHarness(t, d, d)
	resetPassword := func(actor *tfaTestUser, targetID string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/admin/users/"+targetID+"/reset-password", strings.NewReader(`{"newPassword":"Another-Passw0rd!"}`))
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", targetID)
		c := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		c = context.WithValue(c, middleware.UserIDKey, actor.ID)
		c = context.WithValue(c, middleware.UserRoleKey, actor.Role)
		c = context.WithValue(c, middleware.SessionIDKey, liveSession(t, c, d, actor.ID))
		rec := httptest.NewRecorder()
		x.h.ResetPassword(rec, req.WithContext(c))
		return rec
	}
	super := x.mkUser(ctx, "superadmin", false)
	target := x.mkUser(ctx, "admin", true)
	if rec := x.post(ctx, super, target.ID, map[string]string{"password": tfaResetTestPassword}); rec.Code != http.StatusOK {
		t.Fatalf("two-factor reset: %d %s", rec.Code, rec.Body.String())
	}
	before := x.reload(ctx, target.ID)

	x.h.users = store.NewUsersStore(pgtest.FailingAfter(d, 1, errDBDown))
	wantUnavailable(t, resetPassword(super, target.ID))

	x.h.users = x.users
	var perms map[string]bool
	if err := json.Unmarshal([]byte(allPermsJSON), &perms); err != nil {
		t.Fatal(err)
	}
	cols := slices.Sorted(maps.Keys(perms))
	if _, err := d.Exec(ctx, `INSERT INTO role_permissions (id, role, created_at, updated_at, `+strings.Join(cols, ", ")+`)
		VALUES (gen_random_uuid()::text, 'outage_full', now(), now()`+strings.Repeat(", true", len(cols))+`) ON CONFLICT (role) DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	full := x.mkUser(ctx, "outage_full", false)
	superBefore := x.reload(ctx, super.ID)
	x.h.users = store.NewUsersStore(pgtest.Failing(errDBDown))
	wantUnavailable(t, resetPassword(full, super.ID))
	x.h.users = x.users
	for n := range int64(3) {
		x.h.permissions = store.NewPermissionsStore(pgtest.FailingAfter(d, n, errDBDown))
		wantUnavailable(t, resetPassword(full, super.ID))
	}
	x.h.permissions = x.perms
	if after := x.reload(ctx, super.ID); !sameHash(superBefore.PasswordHash, after.PasswordHash) {
		t.Fatal("a superadmin password changed although the caller's permissions could not be read")
	}
	if rec := resetPassword(full, super.ID); rec.Code != http.StatusOK {
		t.Fatalf("with the database back: status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if after := x.reload(ctx, target.ID); !sameHash(before.PasswordHash, after.PasswordHash) {
		t.Fatal("the password changed although the caller could not be checked")
	}
}
