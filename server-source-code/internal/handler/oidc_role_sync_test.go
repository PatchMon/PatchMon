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

func TestSyncOidcRoleSessionRoleMatchesStoredRole(t *testing.T) {
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	h := &OidcHandler{users: users, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	seed := func(role string) *models.User {
		t.Helper()
		u := &models.User{ID: uuid.New().String(), Username: "s" + uuid.New().String()[:12], Email: "s" + uuid.New().String()[:8] + "@example.com", Role: role, IsActive: true}
		if err := users.Create(ctx, u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	stored := func(id string) string {
		t.Helper()
		u, err := users.GetByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return u.Role
	}
	r := httptest.NewRequest("GET", "/api/v1/auth/oidc/callback", nil)
	info := &oidc.UserInfo{Email: "x@example.com"}

	check := func(name string, u *models.User, mapped, wantRole, wantFail string) {
		t.Helper()
		role, fail := h.syncOidcRole(r, u, info, time.Now(), mapped)
		if role != wantRole || fail != wantFail {
			t.Fatalf("%s: role %q fail %q, want %q %q", name, role, fail, wantRole, wantFail)
		}
	}

	super := seed("superadmin")
	check("refused demotion", super, "user", "superadmin", "")
	if got := stored(super.ID); got != "superadmin" {
		t.Fatalf("refused demotion stored %q", got)
	}

	stale := seed("user")
	staleCopy := *stale
	staleCopy.Role = "admin"
	check("mapped equals stale role", &staleCopy, "admin", "admin", "")
	if got := stored(stale.ID); got != "admin" {
		t.Fatalf("mapped equals stale role: stored %q, want admin", got)
	}

	if _, err := d.Exec(ctx, `UPDATE users SET is_active = false WHERE role IN ('superadmin', 'admin')`); err != nil {
		t.Fatal(err)
	}
	lastAdmin := seed("admin")
	check("refused last admin demotion", lastAdmin, "user", "admin", "")
	if got := stored(lastAdmin.ID); got != "admin" {
		t.Fatalf("refused last admin demotion stored %q", got)
	}

	check("user deleted mid-login", &models.User{ID: uuid.New().String(), Role: "superadmin"}, "admin", "", "/login?error=Authentication+failed")

	off := seed("admin")
	if _, err := d.Exec(ctx, `UPDATE users SET is_active = false WHERE id = $1`, off.ID); err != nil {
		t.Fatal(err)
	}
	check("deactivated mid-login", off, "admin", "", "/login?error=Account+disabled")
}
