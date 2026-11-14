package handler

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSsoRoleSyncKeepingALastAdministratorRaisesAnEvent(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	users := store.NewUsersStore(d)
	events := make(chan notifications.Event, 4)
	auth := &AuthHandler{db: d}
	auth.emitEvent = func(_ context.Context, _ *database.DB, _ string, ev notifications.Event) { events <- ev }
	h := &OidcHandler{users: users, auth: auth, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := httptest.NewRequest("GET", "/api/v1/auth/oidc/callback", nil)
	info := &oidc.UserInfo{Email: "x@example.com"}
	none := func() {
		t.Helper()
		select {
		case ev := <-events:
			t.Fatalf("unexpected event %q", ev.Type)
		case <-time.After(200 * time.Millisecond):
		}
	}

	super := seedEditUser(t, users, "superadmin")
	if role, fail := h.syncOidcRole(r, super, info, time.Now(), "user"); role != "superadmin" || fail != "" {
		t.Fatalf("refused demotion: %q %q", role, fail)
	}
	select {
	case ev := <-events:
		if ev.Type != "oidc_role_sync_refused" || ev.Severity != "warning" || ev.ReferenceID != super.ID ||
			ev.Metadata["stored_role"] != "superadmin" || ev.Metadata["mapped_role"] != "user" {
			t.Fatalf("event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event for a refused demotion")
	}

	second := seedEditUser(t, users, "superadmin")
	if role, fail := h.syncOidcRole(r, second, info, time.Now(), "admin"); role != "admin" || fail != "" {
		t.Fatalf("allowed demotion: %q %q", role, fail)
	}
	none()
	u := seedEditUser(t, users, "user")
	if _, fail := h.syncOidcRole(r, u, info, time.Now(), "user"); fail != "" {
		t.Fatalf("unchanged role: %q", fail)
	}
	none()
}
