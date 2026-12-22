package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestFeedCreateQueuedBehindARevocationIsRefused(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	users := NewUsersStore(d)
	cal := NewCalendarStore(d)
	role := "cal_race_" + uuid.NewString()[:8]
	if _, err := d.Exec(ctx, `INSERT INTO role_permissions (id, role, can_view_calendar, can_subscribe_calendar, updated_at) VALUES ($1, $2, true, true, NOW())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	u := seedUser(t, users, role, true)
	sess, err := NewSessionsStore(d).Create(ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	err = users.revoking(ctx, u.ID, AccessRevocation{Sessions: true}, func(*db.Queries) error {
		go func() {
			_, err := cal.CreateFeed(ctx, uuid.NewString(), u.ID, sess.ID, "Late", []byte{1}, []byte(`{}`), "minimal", 25)
			done <- err
		}()
		time.Sleep(300 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrCalendarAccessRevoked) {
		t.Fatalf("create after revocation: err = %v", err)
	}
	var n int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = $1`, u.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("feeds = %d %v", n, err)
	}
}

func TestRevocationWaitsForAnAdminEditHoldingTheUserRow(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	u := seedUser(t, s, "admin", true)
	if _, err := NewSessionsStore(d).Create(ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "test", "", "", time.Now().Add(time.Hour), false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, uuid.NewString(), u.ID); err != nil {
		t.Fatal(err)
	}
	admin, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Rollback(ctx) }()
	if _, err := admin.Exec(ctx, `SELECT id FROM users WHERE id = $1 FOR UPDATE`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `DELETE FROM calendar_feeds WHERE user_id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- s.RevokeAccess(ctx, u.ID, AccessRevocation{Sessions: true, MCP: MCPAuditEntry{ActorID: u.ID, Detail: "sessions_revoked"}})
	}()
	time.Sleep(300 * time.Millisecond)
	if _, err := admin.Exec(ctx, `UPDATE user_sessions SET is_revoked = true WHERE user_id = $1`, u.ID); err != nil {
		t.Fatalf("admin side: %v", err)
	}
	if err := admin.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("revocation: %v", err)
	}
}

func TestAdminTfaResetDeletesCalendarFeeds(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	admin := seedUser(t, s, "superadmin", true)
	u := seedUser(t, s, "user", true)
	if _, err := d.Exec(ctx, `UPDATE users SET tfa_enabled = true, tfa_secret = 'x' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO calendar_feeds (id, user_id, name, secret_hash) VALUES ($1, $2, 'Ops', '\x00')`, uuid.NewString(), u.ID); err != nil {
		t.Fatal(err)
	}
	reset, _, err := s.AdminResetTfa(ctx, u.ID, nil, nil, AuditEntry{ActorUserID: admin.ID, IPAddress: "192.0.2.7", Event: "tfa_reset_by_admin", TargetUserID: u.ID})
	if err != nil || !reset {
		t.Fatalf("reset = %v %v", reset, err)
	}
	var left int
	var details string
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = $1`, u.ID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("feeds left = %d %v", left, err)
	}
	if err := d.RawQueryRow(ctx, `SELECT details FROM audit_logs WHERE event = 'calendar_feed_deleted' AND target_user_id = $1 AND user_id = $2`, u.ID, admin.ID).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"op" : "tfa_reset"`) {
		t.Fatalf("details = %s", details)
	}
}
