package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestOidcLoginWithoutRoleSyncUsesTheStoredRole(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	h := &OidcHandler{users: users, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := httptest.NewRequest("GET", "/api/v1/auth/oidc/callback", nil)
	given := "Given"
	info := &oidc.UserInfo{Email: "x@example.com", GivenName: given}

	u := seedEditUser(t, users, "user")
	if _, err := d.Exec(ctx, `UPDATE users SET role = 'readonly' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	role, fail := h.recordOidcLoginKeepRole(r, u, info, time.Now())
	if role != "readonly" || fail != "" {
		t.Fatalf("role %q fail %q, want the stored role readonly", role, fail)
	}
	got, err := users.GetByID(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "readonly" || got.FirstName == nil || *got.FirstName != given || got.LastLogin == nil {
		t.Fatalf("login not recorded or role changed: role %q first %v last %v", got.Role, got.FirstName, got.LastLogin)
	}

	off := seedEditUser(t, users, "admin")
	if _, err := d.Exec(ctx, `UPDATE users SET is_active = false WHERE id = $1`, off.ID); err != nil {
		t.Fatal(err)
	}
	if role, fail := h.recordOidcLoginKeepRole(r, off, info, time.Now()); role != "" || fail != "/login?error=Account+disabled" {
		t.Fatalf("deactivated mid-login: role %q fail %q", role, fail)
	}
	if got, _ := users.GetByID(ctx, off.ID); got.LastLogin != nil {
		t.Fatal("login recorded for an inactive user")
	}

	gone := &models.User{ID: uuid.New().String(), Role: "superadmin"}
	if role, fail := h.recordOidcLoginKeepRole(r, gone, info, time.Now()); role != "" || fail != "/login?error=Authentication+failed" {
		t.Fatalf("deleted mid-login: role %q fail %q", role, fail)
	}
}
