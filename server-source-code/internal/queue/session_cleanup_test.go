package queue

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

func TestSessionCleanupHashesTokensStoredByThePreviousRelease(t *testing.T) {
	ctx := context.Background()
	const hostA, hostB = "a.example.test", "b.example.test"
	dbs := map[string]*database.DB{"": pgtest.OpenEmpty(t), hostA: pgtest.OpenEmpty(t), hostB: pgtest.OpenEmpty(t)}
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "a", Slug: "a", Host: hostA, DatabaseURL: "postgresql://u:p@127.0.0.1:1/a"},
		&hostctx.Entry{ID: "b", Slug: "b", Host: hostB, DatabaseURL: "postgresql://u:p@127.0.0.1:1/b"})
	h := NewSessionCleanupHandler(dbs[""], hostctxtest.PoolCache(reg, dbs), slog.New(slog.NewTextHandler(io.Discard, nil)))
	seed := func() {
		t.Helper()
		for host, d := range dbs {
			for _, sql := range []string{
				`DELETE FROM users`,
				`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('u', 'u', 'u@example.com', 'user', true, NOW())`,
				`INSERT INTO user_sessions (id, user_id, refresh_token, expires_at) VALUES ('old', 'u', 'eyJ.raw', NOW() + interval '1 hour'), ('gone', 'u', 'eyJ.gone', NOW() - interval '1 hour')`,
			} {
				if _, err := d.Exec(ctx, sql); err != nil {
					t.Fatalf("%q: %v", host, err)
				}
			}
			if _, err := d.Exec(ctx, `INSERT INTO user_sessions (id, user_id, refresh_token, expires_at) VALUES ('new', 'u', $1, NOW() + interval '1 hour')`, store.HashRefreshToken("eyJ.new")); err != nil {
				t.Fatal(err)
			}
		}
	}
	check := func(host string, hashed bool) {
		t.Helper()
		var got string
		if err := dbs[host].RawQueryRow(ctx, `SELECT string_agg(id || ' ' || refresh_token, ',' ORDER BY id) FROM user_sessions`).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if want := "new " + store.HashRefreshToken("eyJ.new") + ",old " + store.HashRefreshToken("eyJ.raw"); (got == want) != hashed {
			t.Errorf("%q: %s", host, got)
		}
	}
	seed()
	for range 2 {
		if err := h.ProcessTask(ctx, asynq.NewTask("session-cleanup", nil)); err != nil {
			t.Fatal(err)
		}
		for host := range dbs {
			check(host, true)
		}
	}
	seed()
	if err := h.ProcessTask(ctx, asynq.NewTask("session-cleanup", []byte(`{"host":"`+hostA+`"}`))); err != nil {
		t.Fatal(err)
	}
	check(hostA, true)
	check(hostB, false)
}
