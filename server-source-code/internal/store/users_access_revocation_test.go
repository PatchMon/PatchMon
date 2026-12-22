package store

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

type accessFixture struct {
	t                     *testing.T
	d                     *database.DB
	user, keep, other, td string
	grant                 string
}

func newAccessFixture(t *testing.T, d *database.DB, s *UsersStore, role string) *accessFixture {
	t.Helper()
	ctx := context.Background()
	u := seedUser(t, s, role, true)
	sessions := NewSessionsStore(d)
	mk := func() string {
		sess, err := sessions.Create(ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sess.ID
	}
	td, err := NewTrustedDevicesStore(d).Create(ctx, CreateTrustedDeviceParams{UserID: u.ID, TokenHash: uuid.NewString(), DeviceID: uuid.NewString(), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	grant := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO mcp_oauth_grants (id,user_id,client_id,resource,scopes,expires_at) VALUES ($1,$2,'c','r','[]',now()+interval '1 hour')`, grant, u.ID); err != nil {
		t.Fatal(err)
	}
	return &accessFixture{t: t, d: d, user: u.ID, keep: mk(), other: mk(), td: td, grant: grant}
}

func (a *accessFixture) state() (keepRevoked, otherRevoked, trustRevoked, grantRevoked bool) {
	a.t.Helper()
	ctx := context.Background()
	q := func(sql string, args ...any) bool {
		var v bool
		if err := a.d.RawQueryRow(ctx, sql, args...).Scan(&v); err != nil {
			a.t.Fatal(err)
		}
		return v
	}
	return q(`SELECT is_revoked FROM user_sessions WHERE id=$1`, a.keep),
		q(`SELECT is_revoked FROM user_sessions WHERE id=$1`, a.other),
		q(`SELECT is_revoked FROM user_trusted_devices WHERE id=$1`, a.td),
		q(`SELECT revoked_at IS NOT NULL FROM mcp_oauth_grants WHERE id=$1`, a.grant)
}

func (a *accessFixture) audit(detail string) (actor, ip string, ok bool) {
	a.t.Helper()
	err := a.d.RawQueryRow(context.Background(), `SELECT COALESCE(actor_id,''), COALESCE(ip,'') FROM mcp_oauth_audit WHERE user_id=$1 AND detail=$2`, a.user, detail).Scan(&actor, &ip)
	return actor, ip, err == nil
}

func TestUpdatePasswordRevokingIsAtomic(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	a := newAccessFixture(t, d, s, "user")
	revoke := AccessRevocation{Sessions: true, KeepSessionID: a.keep, TrustedDevices: true, MCP: MCPAuditEntry{ActorID: a.user, Detail: "password_changed", IP: "192.0.2.7"}}
	if err := s.UpdatePasswordRevoking(ctx, a.user, "new-hash", revoke); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant := a.state()
	if keep || !other || !trust || !grant {
		t.Fatalf("revocation state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actor, ip, ok := a.audit("password_changed"); !ok || actor != a.user || ip != "192.0.2.7" {
		t.Fatalf("audit actor=%q ip=%q found=%v", actor, ip, ok)
	}

	b := newAccessFixture(t, d, s, "user")
	boom := errors.New("change failed")
	err := s.revoking(ctx, b.user, AccessRevocation{Sessions: true, TrustedDevices: true, MCP: MCPAuditEntry{Detail: "x"}}, func(*db.Queries) error { return boom })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	keep, other, trust, grant = b.state()
	if keep || other || trust || grant {
		t.Fatal("a failed change still revoked access")
	}
}

func TestApplyAdminEditRevokesSessionsAndGrantsWithActor(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	actor := seedUser(t, s, "superadmin", true)
	caller := CallerExpect{ID: actor.ID, Role: actor.Role, IP: "192.0.2.9"}
	a := newAccessFixture(t, d, s, "admin")
	off := false
	if _, _, err := s.ApplyAdminEdit(ctx, a.user, AdminEditExpect{Role: "admin", IsActive: true}, caller, AdminUserChanges{IsActive: &off}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant := a.state()
	if !keep || !other || !trust || !grant {
		t.Fatalf("deactivation state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actorID, ip, ok := a.audit("deactivated"); !ok || actorID != actor.ID || ip != "192.0.2.9" {
		t.Fatalf("audit actor=%q ip=%q found=%v", actorID, ip, ok)
	}

	b := newAccessFixture(t, d, s, "user")
	role := "admin"
	caller.IP = "192.0.2.10"
	if _, _, err := s.ApplyAdminEdit(ctx, b.user, AdminEditExpect{Role: "user", IsActive: true}, caller, AdminUserChanges{Role: &role}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant = b.state()
	if !keep || !other || trust || !grant {
		t.Fatalf("role change state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actorID, ip, ok := b.audit("role_changed"); !ok || actorID != actor.ID || ip != "192.0.2.10" {
		t.Fatalf("role change audit actor=%q ip=%q found=%v", actorID, ip, ok)
	}

	c := newAccessFixture(t, d, s, "user")
	name := "renamed-" + c.user[:8]
	if _, _, err := s.ApplyAdminEdit(ctx, c.user, AdminEditExpect{Role: "user", IsActive: true}, caller, AdminUserChanges{Username: &name}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant = c.state()
	if keep || other || trust || grant {
		t.Fatalf("rename revoked access keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
}

func TestApplyOidcRoleSyncSignsOutEverywhereOnRoleChange(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	seedUser(t, s, "superadmin", true)
	same := newAccessFixture(t, d, s, "user")
	if _, err := s.ApplyOidcRoleSync(ctx, same.user, OidcLoginProfile{LastLogin: time.Now()}, "user", AuditEntry{}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant := same.state()
	if keep || other || trust || grant {
		t.Fatalf("unchanged SSO role revoked access keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	a := newAccessFixture(t, d, s, "user")
	if _, err := s.ApplyOidcRoleSync(ctx, a.user, OidcLoginProfile{LastLogin: time.Now()}, "admin", AuditEntry{IPAddress: "192.0.2.11"}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant = a.state()
	if !keep || !other || trust || !grant {
		t.Fatalf("SSO role change state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actorID, ip, ok := a.audit("role_changed"); !ok || actorID != a.user || ip != "192.0.2.11" {
		t.Fatalf("SSO audit actor=%q ip=%q found=%v", actorID, ip, ok)
	}
	u, err := s.GetByID(ctx, a.user)
	if err != nil || u.Role != "admin" {
		t.Fatalf("role %v %v", u, err)
	}
}

func TestUsersStoreHasNoPasswordWriteThatSkipsRevocation(t *testing.T) {
	t.Parallel()
	typ := reflect.TypeOf(&UsersStore{})
	for i := 0; i < typ.NumMethod(); i++ {
		if name := typ.Method(i).Name; strings.Contains(name, "Password") && !strings.HasSuffix(name, "Revoking") && name != "UpgradePasswordHash" {
			t.Errorf("UsersStore.%s writes a password without revoking access", name)
		}
	}
}

func TestEveryRevocationDeletesCalendarFeeds(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	codes := `[]`
	for _, c := range []struct {
		op  string
		run func(userID string, a AccessRevocation) error
	}{
		{"password_changed", func(u string, a AccessRevocation) error { return s.UpdatePasswordRevoking(ctx, u, "h", a) }},
		{"sessions_revoked", func(u string, a AccessRevocation) error { return s.RevokeAccess(ctx, u, a) }},
		{"tfa_enabled", func(u string, a AccessRevocation) error { return s.UpdateTfaEnabledRevoking(ctx, u, &codes, a) }},
		{"backup_codes_regenerated", func(u string, a AccessRevocation) error { return s.UpdateTfaBackupCodesRevoking(ctx, u, &codes, a) }},
		{"tfa_disabled", func(u string, a AccessRevocation) error { return s.DisableTfaRevoking(ctx, u, a) }},
		{"oidc_unlinked", func(u string, a AccessRevocation) error { _, err := s.ClearOidcLinkRevoking(ctx, u, a); return err }},
		{"discord_unlinked", func(u string, a AccessRevocation) error {
			if _, err := d.Exec(ctx, `UPDATE users SET discord_id = $1, password_hash = 'h' WHERE id = $1`, u); err != nil {
				return err
			}
			_, err := s.ClearDiscordLinkRevoking(ctx, u, a, AuditEntry{Event: "user_discord_unlink", ActorUserID: u, TargetUserID: u})
			return err
		}},
		{"password_set", func(u string, a AccessRevocation) error {
			sess, err := NewSessionsStore(d).Create(ctx, u, uuid.NewString(), uuid.NewString(), "127.0.0.1", "t", "", "", time.Now().Add(time.Hour), false, nil)
			if err != nil {
				return err
			}
			a.KeepSessionID = sess.ID
			return s.SetFirstPasswordRevoking(ctx, u, sess.ID, time.Now(), "h", a, AuditEntry{Event: "user_password_set", ActorUserID: u, TargetUserID: u})
		}},
	} {
		t.Run(c.op, func(t *testing.T) {
			u := seedUser(t, s, "user", true)
			feed := uuid.NewString()
			if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, feed, u.ID); err != nil {
				t.Fatal(err)
			}
			if err := c.run(u.ID, AccessRevocation{MCP: MCPAuditEntry{ActorID: u.ID, Detail: c.op, IP: "192.0.2.5"}}); err != nil {
				t.Fatal(err)
			}
			var left int
			var actor, ip, details string
			if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = $1`, u.ID).Scan(&left); err != nil || left != 0 {
				t.Fatalf("feeds left = %d %v", left, err)
			}
			if err := d.RawQueryRow(ctx, `SELECT user_id, ip_address, details FROM audit_logs WHERE event = 'calendar_feed_deleted' AND target_user_id = $1`, u.ID).Scan(&actor, &ip, &details); err != nil {
				t.Fatal(err)
			}
			if actor != u.ID || ip != "192.0.2.5" || !strings.Contains(details, `"feed_id" : "`+feed+`"`) || !strings.Contains(details, `"op" : "`+c.op+`"`) || !strings.Contains(details, `"reason" : "access_revoked"`) {
				t.Fatalf("audit actor=%q ip=%q details=%s", actor, ip, details)
			}
		})
	}

	u := seedUser(t, s, "user", true)
	if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, uuid.NewString(), u.ID); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("change failed")
	if err := s.revoking(ctx, u.ID, AccessRevocation{}, func(*db.Queries) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	var left int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = $1`, u.ID).Scan(&left); err != nil || left != 1 {
		t.Fatalf("a failed change deleted feeds: left = %d %v", left, err)
	}
}
