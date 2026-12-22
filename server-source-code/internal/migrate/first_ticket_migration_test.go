package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestFirstTicketMigrationUpDownUp(t *testing.T) {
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
	migrateTo(t, pmmigrate.Open, dbURL, 123)
	exec(`INSERT INTO users (id, username, email, role, is_active, updated_at) VALUES ('m1', 'm1', 'm1@example.com', 'admin', true, NOW())`)
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, 124)
		if n := count(`SELECT count(*) FROM users WHERE id = 'm1' AND email_set_by IS NULL`); n != 1 {
			t.Error("an older account says who set its email")
		}
		exec(`INSERT INTO account_link_enrolments (user_id, client_id, enrolment_id, status, expires_at) VALUES ('m1', 'c', 'enr_1', 'awaiting_owner', NOW())`)
		exec(`UPDATE users SET email = 'x' || email WHERE id = 'm1'`)
		if n := count(`SELECT count(*) FROM account_link_outbox WHERE kind = 'enrolment' AND enrolment_id = 'enr_1' AND user_id = 'm1'`); n != 1 {
			t.Errorf("%d withdrawals queued", n)
		}
		migrateTo(t, pmmigrate.Open, dbURL, 123)
		if n := count(`SELECT (SELECT count(*) FROM account_link_outbox) + (SELECT count(*) FROM pg_class WHERE relname LIKE 'account_link_enrolment%')
			+ (SELECT count(*) FROM pg_proc WHERE proname LIKE 'account_link_enrolment%')`); n != 0 {
			t.Errorf("%d things left after going down", n)
		}
		exec(`INSERT INTO account_link_users (user_id, client_id, grant_id, status, origin, contact_email, linked_user_email, scopes, refresh_token_enc) VALUES ('m1', 'c', 'g', 'linked', 'assertion', 'e', 'e', 'plan', 'r')`)
		exec(`UPDATE users SET email = 'y' || email WHERE id = 'm1'`)
		if n := count(`SELECT count(*) FROM account_link_users`); n != 0 {
			t.Error("the old trigger does not end links")
		}
		exec(`DELETE FROM account_link_outbox`)
	}
}
