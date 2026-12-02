package handler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestSecurityChangesDeleteCalendarFeeds(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := store.NewUsersStore(d)
	sessions := store.NewSessionsStore(d)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	auth := &AuthHandler{users: users, sessions: sessions, log: log}
	uh := &UsersHandler{users: users, sessions: sessions, permissions: store.NewPermissionsStore(d), audit: store.NewAuditLogsStore(d),
		trustUnverifiedEmail: func(context.Context) bool { return false }}
	tfa := &TfaHandler{users: users, sessions: sessions, trustedDevices: store.NewTrustedDevicesStore(d), db: d, log: log}

	const password = "Current-Passw0rd-7x!Q"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	actor := seedEditUser(t, users, "superadmin")

	newUser := func(t *testing.T, oidcLinked, withTfa bool) string {
		t.Helper()
		var u *models.User
		if oidcLinked {
			id := uuid.NewString()
			u = &models.User{ID: id, Username: "u" + id[:12], Email: id[:8] + "@example.com", Role: "user", IsActive: true}
			if err := users.CreateOidcUser(ctx, u, "sub-"+id[:8], "idp.example.com", nil); err != nil {
				t.Fatal(err)
			}
		} else {
			u = seedEditUser(t, users, "user")
		}
		if err := users.UpdatePasswordRevoking(ctx, u.ID, string(hash), store.AccessRevocation{}); err != nil {
			t.Fatal(err)
		}
		if withTfa {
			codes := `[]`
			if err := users.UpdateTfaEnabledRevoking(ctx, u.ID, &codes, store.AccessRevocation{}); err != nil {
				t.Fatal(err)
			}
		}
		for i := 0; i < 2; i++ {
			if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, uuid.NewString(), u.ID); err != nil {
				t.Fatal(err)
			}
		}
		return u.ID
	}
	call := func(fn http.HandlerFunc, callerID, callerRole, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("userId", target)
		c := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
		c = context.WithValue(c, middleware.UserIDKey, callerID)
		c = context.WithValue(c, middleware.UserRoleKey, callerRole)
		c = context.WithValue(c, middleware.SessionIDKey, seedSession(t, sessions, callerID))
		rec := httptest.NewRecorder()
		fn(rec, req.WithContext(c))
		return rec
	}

	for _, c := range []struct {
		name, op  string
		oidc, tfa bool
		byAdmin   bool
		run       func(userID string) *httptest.ResponseRecorder
	}{
		{name: "own password change", op: "password_changed", run: func(u string) *httptest.ResponseRecorder {
			return call(auth.ChangePassword, u, "user", "", `{"currentPassword":"`+password+`","newPassword":"Changed-Passw0rd-8y!R"}`)
		}},
		{name: "sign out everywhere", op: "sessions_revoked", run: func(u string) *httptest.ResponseRecorder {
			return call(auth.RevokeAllSessions, u, "user", "", "")
		}},
		{name: "admin password reset", op: "password_reset", byAdmin: true, run: func(u string) *httptest.ResponseRecorder {
			return call(uh.ResetPassword, actor.ID, "superadmin", u, `{"newPassword":"Reset-Passw0rd-9z!T"}`)
		}},
		{name: "admin OIDC unlink", op: "oidc_unlinked", oidc: true, byAdmin: true, run: func(u string) *httptest.ResponseRecorder {
			return call(uh.UnlinkOidc, actor.ID, "superadmin", u, "")
		}},
		{name: "two-factor disabled", op: "tfa_disabled", tfa: true, run: func(u string) *httptest.ResponseRecorder {
			return call(tfa.Disable, u, "user", "", `{"password":"`+password+`"}`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := newUser(t, c.oidc, c.tfa)
			bystander := newUser(t, false, false)
			if rec := c.run(u); rec.Code != http.StatusOK {
				t.Fatalf("status %d %s", rec.Code, rec.Body.String())
			}
			var left, kept int
			if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE user_id = $1), COUNT(*) FILTER (WHERE user_id = $2) FROM calendar_feeds`, u, bystander).Scan(&left, &kept); err != nil {
				t.Fatal(err)
			}
			if left != 0 || kept != 2 {
				t.Fatalf("feeds left = %d, bystander feeds = %d", left, kept)
			}
			rows, err := d.Raw(ctx, `SELECT COALESCE(user_id, ''), details FROM audit_logs WHERE event = 'calendar_feed_deleted' AND target_user_id = $1`, u)
			if err != nil {
				t.Fatal(err)
			}
			defer rows.Close()
			wantActor := u
			if c.byAdmin {
				wantActor = actor.ID
			}
			n := 0
			for rows.Next() {
				var gotActor, raw string
				if err := rows.Scan(&gotActor, &raw); err != nil {
					t.Fatal(err)
				}
				var det map[string]string
				if err := json.Unmarshal([]byte(raw), &det); err != nil {
					t.Fatal(err)
				}
				if gotActor != wantActor || det["reason"] != "access_revoked" || det["op"] != c.op || det["feed_id"] == "" {
					t.Fatalf("audit actor=%q details=%s", gotActor, raw)
				}
				n++
			}
			if n != 2 {
				t.Fatalf("audit rows = %d, want 2", n)
			}
		})
	}
}
