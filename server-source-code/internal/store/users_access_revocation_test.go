package store

import (
	"context"
	"errors"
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

func TestUpdateKeepingAdminRevokesSessionsAndGrantsWithActor(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	seedUser(t, s, "superadmin", true)
	a := newAccessFixture(t, d, s, "admin")
	u, err := s.GetByID(ctx, a.user)
	if err != nil {
		t.Fatal(err)
	}
	u.IsActive = false
	if err := s.UpdateKeepingAdmin(ctx, u, "actor-1", "192.0.2.9"); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant := a.state()
	if !keep || !other || !trust || !grant {
		t.Fatalf("deactivation state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actor, ip, ok := a.audit("deactivated"); !ok || actor != "actor-1" || ip != "192.0.2.9" {
		t.Fatalf("audit actor=%q ip=%q found=%v", actor, ip, ok)
	}

	b := newAccessFixture(t, d, s, "user")
	ub, err := s.GetByID(ctx, b.user)
	if err != nil {
		t.Fatal(err)
	}
	ub.Role = "admin"
	if err := s.UpdateKeepingAdmin(ctx, ub, "actor-2", "192.0.2.10"); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant = b.state()
	if !keep || !other || trust || !grant {
		t.Fatalf("role change state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	if actor, ip, ok := b.audit("role_changed"); !ok || actor != "actor-2" || ip != "192.0.2.10" {
		t.Fatalf("role change audit actor=%q ip=%q found=%v", actor, ip, ok)
	}
}

func TestUpdateOidcProfileRevokingSignsOutEverywhere(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	a := newAccessFixture(t, d, s, "user")
	if err := s.UpdateOidcProfileRevoking(ctx, a.user, time.Now(), nil, nil, nil, "admin", AccessRevocation{Sessions: true, MCP: MCPAuditEntry{Detail: "role_changed"}}); err != nil {
		t.Fatal(err)
	}
	keep, other, trust, grant := a.state()
	if !keep || !other || trust || !grant {
		t.Fatalf("SSO role change state keep=%v other=%v trust=%v grant=%v", keep, other, trust, grant)
	}
	u, err := s.GetByID(ctx, a.user)
	if err != nil || u.Role != "admin" {
		t.Fatalf("role %v %v", u, err)
	}
}
