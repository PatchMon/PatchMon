package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestSetFirstPasswordRechecksTheSessionInTheTransaction(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	s := NewUsersStore(d)
	sessions := NewSessionsStore(d)
	for _, c := range []struct {
		name  string
		after string
		want  error
	}{
		{"revoked session", `UPDATE user_sessions SET is_revoked = true WHERE id = $1`, ErrSessionEnded},
		{"sign-in 16 minutes old", `UPDATE user_sessions SET authenticated_at = NOW() - interval '16 minutes' WHERE id = $1`, ErrReauthRequired},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := seedUser(t, s, "user", true)
			sess, err := sessions.Create(ctx, u.ID, uuid.NewString(), uuid.NewString(), "127.0.0.1", "t", "", "", time.Now().Add(time.Hour), false, nil)
			if err != nil {
				t.Fatal(err)
			}
			if err := sessions.SessionReauthState(ctx, sess.ID, u.ID, time.Now()); err != nil {
				t.Fatalf("handler pre-check: %v", err)
			}
			if _, err := d.Exec(ctx, c.after, sess.ID); err != nil {
				t.Fatal(err)
			}
			err = s.SetFirstPasswordRevoking(ctx, u.ID, sess.ID, time.Now(), "h", AccessRevocation{KeepSessionID: sess.ID}, AuditEntry{Event: "user_password_set", ActorUserID: u.ID, TargetUserID: u.ID})
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			var hasHash bool
			if err := d.RawQueryRow(ctx, `SELECT password_hash IS NOT NULL FROM users WHERE id = $1`, u.ID).Scan(&hasHash); err != nil || hasHash {
				t.Fatalf("password_hash written: %v %v", hasHash, err)
			}
		})
	}
}
