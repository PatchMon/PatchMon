package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
)

type discordUnlinkRig struct {
	t     *testing.T
	d     *database.DB
	h     *UsersHandler
	users *store.UsersStore
}

func newDiscordUnlinkRig(t *testing.T, d *database.DB, p database.DBProvider) *discordUnlinkRig {
	t.Helper()
	x := &discordUnlinkRig{t: t, d: d, users: store.NewUsersStore(p)}
	x.h = &UsersHandler{users: x.users, permissions: store.NewPermissionsStore(p), audit: store.NewAuditLogsStore(p)}
	return x
}

func (x *discordUnlinkRig) linked(ctx context.Context, id, role string) *models.User {
	x.t.Helper()
	u := &models.User{ID: id, Username: "u" + id[:12], Email: id[:8] + "@example.com", Role: role, IsActive: true}
	if err := x.users.Create(ctx, u); err != nil {
		x.t.Fatal(err)
	}
	x.exec(ctx, `UPDATE users SET password_hash = 'h', discord_id = $2, discord_username = 'someone', discord_avatar = 'https://cdn.example.com/a.png', discord_linked_at = NOW() WHERE id = $1`, id, "d-"+id)
	return u
}

func (x *discordUnlinkRig) db(ctx context.Context) *database.DB {
	if d := hostctx.DBFromContext(ctx); d != nil {
		return d
	}
	return x.d
}

func (x *discordUnlinkRig) exec(ctx context.Context, sql string, args ...any) {
	x.t.Helper()
	if _, err := x.db(ctx).Exec(ctx, sql, args...); err != nil {
		x.t.Fatal(err)
	}
}

func (x *discordUnlinkRig) text(ctx context.Context, sql string, args ...any) string {
	x.t.Helper()
	var v string
	if err := x.db(ctx).RawQueryRow(ctx, sql, args...).Scan(&v); err != nil {
		x.t.Fatal(err)
	}
	return v
}

func (x *discordUnlinkRig) discord(ctx context.Context, id string) string {
	x.t.Helper()
	return x.text(ctx, `SELECT concat_ws(' ', discord_id, discord_username, discord_avatar, discord_linked_at) FROM users WHERE id = $1`, id)
}

func (x *discordUnlinkRig) audit(ctx context.Context, id string) string {
	x.t.Helper()
	return x.text(ctx, `SELECT coalesce(string_agg(success::text || ' ' || coalesce(user_id, '') || ' ' || coalesce(details, ''), '; ' ORDER BY created_at), '') FROM audit_logs WHERE event = 'user_discord_unlink' AND target_user_id = $1`, id)
}

func (x *discordUnlinkRig) unlink(ctx context.Context, userID, callerRole, callerID string) int {
	x.t.Helper()
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("userId", userID)
	ctx = context.WithValue(ctx, chi.RouteCtxKey, rctx)
	ctx = context.WithValue(ctx, middleware.UserRoleKey, callerRole)
	ctx = context.WithValue(ctx, middleware.UserIDKey, callerID)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, liveSession(x.t, ctx, x.db(ctx), callerID))
	rec := httptest.NewRecorder()
	x.h.UnlinkDiscord(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx))
	return rec.Code
}

func TestUnlinkDiscordAgainstPostgres(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	x := newDiscordUnlinkRig(t, d, d)
	callers := map[string]string{}
	for _, role := range []string{"superadmin", "admin", "host_manager"} {
		callers[role] = seedEditUser(t, x.users, role).ID
	}

	for _, tc := range []struct {
		target, caller string
		want           int
	}{
		{"admin", "host_manager", http.StatusForbidden},
		{"admin", "admin", http.StatusForbidden},
		{"host_manager", "host_manager", http.StatusForbidden},
		{"superadmin", "admin", http.StatusForbidden},
		{"user", "admin", http.StatusOK},
		{"admin", "superadmin", http.StatusOK},
		{"superadmin", "superadmin", http.StatusOK},
	} {
		t.Run(tc.caller+" unlinking "+tc.target, func(t *testing.T) {
			u := x.linked(ctx, uuid.NewString(), tc.target)
			before := x.discord(ctx, u.ID)
			if code := x.unlink(ctx, u.ID, tc.caller, callers[tc.caller]); code != tc.want {
				t.Fatalf("status %d, want %d", code, tc.want)
			}
			wantDiscord, wantAudit := "", `true `+callers[tc.caller]+` {"previous_discord_id":"d-`+u.ID+`"}`
			if tc.want != http.StatusOK {
				wantDiscord, wantAudit = before, `false `+callers[tc.caller]+` {"reason":"insufficient_role"}`
			}
			if got := x.discord(ctx, u.ID); got != wantDiscord {
				t.Errorf("Discord columns %q, want %q", got, wantDiscord)
			}
			if got := x.audit(ctx, u.ID); got != wantAudit {
				t.Errorf("audit %q, want %q", got, wantAudit)
			}
		})
	}

	t.Run("own account", func(t *testing.T) {
		u := x.linked(ctx, uuid.NewString(), "superadmin")
		if code := x.unlink(ctx, u.ID, "superadmin", u.ID); code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		if x.discord(ctx, u.ID) == "" || x.audit(ctx, u.ID) != `false `+u.ID+` {"reason":"self"}` {
			t.Fatalf("Discord %q, audit %q", x.discord(ctx, u.ID), x.audit(ctx, u.ID))
		}
	})

	t.Run("not linked", func(t *testing.T) {
		u := x.linked(ctx, uuid.NewString(), "user")
		x.exec(ctx, `UPDATE users SET discord_id = NULL WHERE id = $1`, u.ID)
		if code := x.unlink(ctx, u.ID, "admin", callers["admin"]); code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400", code)
		}
		if got := x.audit(ctx, u.ID); got != `false `+callers["admin"]+` {"reason":"not_linked"}` {
			t.Fatalf("audit %q", got)
		}
	})

	t.Run("unknown user", func(t *testing.T) {
		missing := uuid.NewString()
		if code := x.unlink(ctx, missing, "admin", callers["admin"]); code != http.StatusNotFound {
			t.Fatalf("status %d, want 404", code)
		}
		if got := x.audit(ctx, missing); got != `false `+callers["admin"]+` {"reason":"target_not_found"}` {
			t.Fatalf("audit %q", got)
		}
	})

	t.Run("only a Discord sign-in", func(t *testing.T) {
		for _, role := range []string{"user", "superadmin"} {
			u := x.linked(ctx, uuid.NewString(), role)
			x.exec(ctx, `UPDATE users SET password_hash = NULL WHERE id = $1`, u.ID)
			before, sessionID := x.discord(ctx, u.ID), seedSession(t, d, u.ID)
			if code := x.unlink(ctx, u.ID, "superadmin", callers["superadmin"]); code != http.StatusConflict {
				t.Fatalf("%s: status %d, want 409", role, code)
			}
			if got := x.audit(ctx, u.ID); got != `false `+callers["superadmin"]+` {"reason":"no_other_sign_in"}` {
				t.Errorf("%s: audit %q", role, got)
			}
			if x.discord(ctx, u.ID) != before || x.text(ctx, `SELECT is_revoked::text FROM user_sessions WHERE id = $1`, sessionID) != "false" {
				t.Errorf("%s: a refused unlink changed the user", role)
			}
			x.exec(ctx, `UPDATE users SET tfa_enabled = true WHERE id = $1`, u.ID)
			if code := x.unlink(ctx, u.ID, "superadmin", callers["superadmin"]); code != http.StatusConflict || x.discord(ctx, u.ID) != before {
				t.Errorf("%s with only two-factor authentication: status %d, want 409", role, code)
			}
			for _, way := range []string{`password_hash = 'h'`, `oidc_sub = id`, `oidc_provider = 'idp.example.com'`, `portal_subject = id`} {
				other := x.linked(ctx, uuid.NewString(), role)
				x.exec(ctx, `UPDATE users SET password_hash = NULL WHERE id = $1`, other.ID)
				x.exec(ctx, `UPDATE users SET `+way+` WHERE id = $1`, other.ID)
				if code := x.unlink(ctx, other.ID, "superadmin", callers["superadmin"]); code != http.StatusOK {
					t.Errorf("%s with %s: status %d, want 200", role, way, code)
				}
			}
		}
	})

	t.Run("ends sessions, trusted devices, MCP connections, the account link and terminals", func(t *testing.T) {
		u, bystander := x.linked(ctx, uuid.NewString(), "user"), x.linked(ctx, uuid.NewString(), "user")
		tc := NewTerminalConns()
		x.h.terminals = tc
		t.Cleanup(func() { x.h.terminals = nil })
		closed := newCloseRecorder(t)
		closed.open(tc, ctx, u.ID, "target")
		closed.open(tc, ctx, bystander.ID, "bystander")
		for _, id := range []string{u.ID, bystander.ID} {
			seedSession(t, d, id)
			if _, err := storetest.TrustedDevice(ctx, d, id, uuid.NewString()); err != nil {
				t.Fatal(err)
			}
			x.exec(ctx, `INSERT INTO mcp_oauth_grants (id,user_id,client_id,resource,scopes,expires_at) VALUES ($1,$2,'c','r','[]',now()+interval '1 hour')`, uuid.NewString(), id)
			x.exec(ctx, `INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes) VALUES ($1,'c','g','linked','assertion','e','e','plan')`, id)
		}
		if code := x.unlink(ctx, u.ID, "admin", callers["admin"]); code != http.StatusOK {
			t.Fatalf("status %d", code)
		}
		closed.expect("target:" + TerminalCloseAccountChanged)
		for id, want := range map[string]string{u.ID: "0 0 0 0", bystander.ID: "1 1 1 1"} {
			if got := x.text(ctx, `SELECT concat_ws(' ', (SELECT COUNT(*) FROM user_sessions WHERE user_id = $1 AND NOT is_revoked),
				(SELECT COUNT(*) FROM user_trusted_devices WHERE user_id = $1 AND NOT is_revoked), (SELECT COUNT(*) FROM mcp_oauth_grants WHERE user_id = $1 AND revoked_at IS NULL),
				(SELECT COUNT(*) FROM account_link_users WHERE user_id = $1))`, id); got != want {
				t.Errorf("live sessions, devices, grants, account links of %s: %s, want %s", id, got, want)
			}
		}
	})

	t.Run("a link that finishes at the same moment does not stay", func(t *testing.T) {
		for range 20 {
			u := x.linked(ctx, uuid.NewString(), "user")
			sessionID := seedSession(t, d, u.ID)
			var linkErr error
			var code int
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				linkErr = x.users.LinkDiscord(ctx, u.ID, sessionID, "new-"+u.ID, "new", nil, store.AuditEntry{Event: auditEventDiscordLinked, ActorUserID: u.ID, TargetUserID: u.ID, Success: true})
			}()
			go func() {
				defer wg.Done()
				code = x.unlink(ctx, u.ID, "admin", callers["admin"])
			}()
			wg.Wait()
			if code != http.StatusOK || (!errors.Is(linkErr, store.ErrDiscordLinked) && !errors.Is(linkErr, store.ErrSessionEnded)) {
				t.Fatalf("unlink %d, link %v", code, linkErr)
			}
			if got := x.discord(ctx, u.ID); got != "" {
				t.Fatalf("Discord %q", got)
			}
		}
	})
}

func TestUnlinkDiscordStaysInItsContext(t *testing.T) {
	da, db := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	x := newDiscordUnlinkRig(t, da, &hostctx.DBResolver{Default: da})
	a := hostctx.WithDB(hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-a", Host: "a.example"}), da)
	b := hostctx.WithDB(hostctx.WithEntry(context.Background(), &hostctx.Entry{ID: "ctx-b", Host: "b.example"}), db)
	tc := NewTerminalConns()
	x.h.terminals = tc
	closed := newCloseRecorder(t)

	id := uuid.NewString()
	for name, c := range map[string]context.Context{"a": a, "b": b} {
		x.linked(c, id, "user")
		seedSession(t, x.db(c), id)
		closed.open(tc, c, id, name)
	}
	caller := &models.User{ID: uuid.NewString(), Username: "boss", Email: "boss@example.com", Role: "admin", IsActive: true}
	if err := x.users.Create(a, caller); err != nil {
		t.Fatal(err)
	}
	before := x.discord(b, id)
	if code := x.unlink(a, id, "admin", caller.ID); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	closed.expect("a:" + TerminalCloseAccountChanged)
	const live = `SELECT COUNT(*)::text FROM user_sessions WHERE user_id = $1 AND NOT is_revoked`
	if x.discord(a, id) != "" || x.text(a, live, id) != "0" || x.audit(a, id) == "" {
		t.Errorf("a: Discord %q, live sessions %s, audit %q", x.discord(a, id), x.text(a, live, id), x.audit(a, id))
	}
	if x.discord(b, id) != before || x.text(b, live, id) != "1" || x.audit(b, id) != "" {
		t.Errorf("b: Discord %q, live sessions %s, audit %q", x.discord(b, id), x.text(b, live, id), x.audit(b, id))
	}
}
