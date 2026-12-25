package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestRefreshTokensAreStoredHashed(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	sessions := NewSessionsStore(d)
	u := &models.User{ID: uuid.NewString(), Username: "rt" + uuid.NewString()[:8], Email: uuid.NewString()[:8] + "@example.com", Role: "user", IsActive: true}
	if err := NewUsersStore(d).Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	row := func(id string) (v string) {
		t.Helper()
		if err := d.RawQueryRow(ctx, `SELECT to_jsonb(s)::text FROM user_sessions s WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	signIn := func(token string) string {
		t.Helper()
		out, err := sessions.SignIn(ctx, u, NewSession{RefreshToken: token, DeviceID: "d1", ExpiresAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return out.Session.ID
	}

	first, second := "eyJ.first."+uuid.NewString(), "eyJ.second."+uuid.NewString()
	id := signIn(first)
	if again := signIn(second); again != id {
		t.Fatal("the same device did not reuse its session")
	}
	if r := row(id); strings.Contains(r, first) || strings.Contains(r, second) || !strings.Contains(r, HashRefreshToken(second)) {
		t.Errorf("stored: %s", r)
	}
	if s, err := sessions.GetByRefreshToken(ctx, second); err != nil || s.ID != id {
		t.Errorf("current token: %v %v", s, err)
	}
	for name, token := range map[string]string{"replaced token": first, "stored value": HashRefreshToken(second), "empty": ""} {
		if s, err := sessions.GetByRefreshToken(ctx, token); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("%s finds %v, %v", name, s, err)
		}
	}
}

// A server of the previous release still running during an upgrade stores tokens as they are.
func TestARefreshTokenStoredByThePreviousReleaseIsHashedOnUse(t *testing.T) {
	ctx := context.Background()
	d := pgtest.Open(t)
	sessions := NewSessionsStore(d)
	u := &models.User{ID: uuid.NewString(), Username: "rt" + uuid.NewString()[:8], Email: uuid.NewString()[:8] + "@example.com", Role: "user", IsActive: true}
	if err := NewUsersStore(d).Create(ctx, u); err != nil {
		t.Fatal(err)
	}
	id, token := uuid.NewString(), "eyJ.old."+uuid.NewString()
	insert := func(id, token string, revoked bool) {
		t.Helper()
		if _, err := d.Exec(ctx, `INSERT INTO user_sessions (id, user_id, refresh_token, expires_at, is_revoked) VALUES ($1, $2, $3, NOW() + interval '1 hour', $4)`, id, u.ID, token, revoked); err != nil {
			t.Fatal(err)
		}
	}
	insert(id, token, false)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if s, err := sessions.GetByRefreshToken(ctx, token); err != nil || s.ID != id {
				t.Errorf("%v %v", s, err)
			}
		})
	}
	wg.Wait()
	var stored string
	if err := d.RawQueryRow(ctx, `SELECT refresh_token FROM user_sessions WHERE id = $1`, id).Scan(&stored); err != nil || stored != HashRefreshToken(token) {
		t.Errorf("stored %q %v", stored, err)
	}

	insert(uuid.NewString(), token+"x", true)
	if s, err := sessions.GetByRefreshToken(ctx, token+"x"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("a revoked session is found: %v %v", s, err)
	}
}
