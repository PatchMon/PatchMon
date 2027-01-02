package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestRefreshTokenHashMigration(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	stored := func(id string) (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT refresh_token FROM user_sessions WHERE id = $1 AND NOT is_revoked`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	tokens := map[string]string{
		"jwt":     "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJtMSJ9.c2lnbmF0dXJl_-",
		"unicode": "tök€n \\x41 'quoted'",
		"uuid":    "0b3c0d8e-7c43-4a55-9b57-0a8c1f0f7f11",
	}
	migrateTo(t, pmmigrate.Open, dbURL, 124)
	exec(`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('m1', 'm1', 'm1@example.com', 'admin', true, NOW())`)
	for id, token := range tokens {
		exec(`INSERT INTO user_sessions (id, user_id, refresh_token, expires_at) VALUES ($1, 'm1', $2, NOW() + INTERVAL '1 day')`, id, token)
	}
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, 125)
		for id, token := range tokens {
			if got, want := stored(id), store.HashRefreshToken(token); got != want {
				t.Errorf("%s: %q, want the hash Go computes, %q", id, got, want)
			}
		}
		migrateTo(t, pmmigrate.Open, dbURL, 124)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 125)
}
