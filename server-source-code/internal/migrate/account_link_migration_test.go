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

func TestAccountLinkBrowsersMigration(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return
	}
	migrateTo(t, pmmigrate.Open, dbURL, 122)
	exec(`INSERT INTO users (id, username, email, role, is_active, portal_subject, updated_at) VALUES
		('m1', 'm1', 'm1@example.com', 'admin', true, 'contact:1', NOW()), ('m2', 'm2', 'm2@example.com', 'admin', true, NULL, NOW())`)
	exec(`INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes, refresh_token_enc)
		SELECT id, 'c', 'g', 'linked', 'assertion', 'e', 'e', 'plan', 'r' FROM users WHERE id IN ('m1', 'm2')`)
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, 123)
		if n := count(`SELECT count(DISTINCT browser_key) FROM account_link_users WHERE length(browser_key) = 36`); n != 2 {
			t.Errorf("different keys: %d", n)
		}
		if n := count(`SELECT count(*) FROM account_link_users WHERE (user_id = 'm1' AND contact_subject = 'contact:1') OR (user_id = 'm2' AND contact_subject IS NULL)`); n != 2 {
			t.Errorf("contacts: %d", n)
		}
		migrateTo(t, pmmigrate.Open, dbURL, 122)
		if n := count(`SELECT count(*) FROM account_link_users WHERE status = 'linked' AND refresh_token_enc = 'r'`); n != 2 {
			t.Errorf("links after going down: %d", n)
		}
	}
	exec(`UPDATE users SET discord_id = 'd1' WHERE id = 'm1'`)
	if n := count(`SELECT count(*) FROM account_link_users`); n != 2 {
		t.Errorf("the old trigger did not come back: %d links", n)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 123)
	exec(`UPDATE users SET discord_id = 'd2' WHERE id = 'm1'`)
	exec(`UPDATE users SET discord_id = NULL WHERE id = 'm1'`)
	if links, queued := count(`SELECT count(*) FROM account_link_users`), count(`SELECT count(*) FROM account_link_outbox WHERE user_id = 'm1'`); links != 1 || queued != 1 {
		t.Errorf("links %d, queued %d", links, queued)
	}
}
