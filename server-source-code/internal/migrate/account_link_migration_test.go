package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestAccountLinkMigrationUpDownUp(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	objects := func() (tables, triggers, functions int) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM pg_class WHERE relkind = 'r' AND relname LIKE 'account_link_%'),
			(SELECT count(*) FROM pg_trigger WHERE tgname LIKE 'account_link_%'),
			(SELECT count(*) FROM pg_proc WHERE proname LIKE 'account_link_%')`).Scan(&tables, &triggers, &functions); err != nil {
			t.Fatal(err)
		}
		return
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, step := range []struct {
		version                     uint
		tables, triggers, functions int
	}{{121, 0, 0, 0}, {122, 3, 2, 2}, {121, 0, 0, 0}, {122, 3, 2, 2}} {
		migrateTo(t, pmmigrate.Open, dbURL, step.version)
		if a, b, c := objects(); a != step.tables || b != step.triggers || c != step.functions {
			t.Fatalf("at %d: %d tables, %d triggers, %d functions", step.version, a, b, c)
		}
		exec(`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('m1', 'm1', 'm1@example.com', 'admin', true, NOW()) ON CONFLICT (id) DO NOTHING`)
		exec(`UPDATE users SET email = 'moved' || email WHERE id = 'm1'`)
	}
	exec(`INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes, refresh_token_enc) VALUES ('m1', 'c', 'g', 'linked', 'assertion', 'e', 'e', 'plan', 'r')`)
	exec(`UPDATE users SET is_active = false WHERE id = 'm1'`)
	var links, queued int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM account_link_users), (SELECT count(*) FROM account_link_outbox)`).Scan(&links, &queued); err != nil {
		t.Fatal(err)
	}
	if links != 0 || queued != 1 {
		t.Errorf("links %d, queued %d", links, queued)
	}
}
