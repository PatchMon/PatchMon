package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/jackc/pgx/v5"
)

const lastCoreBefore2156 = 86

func TestRolloutHaltedGetsADefaultInternalAlertRule(t *testing.T) {
	ctx := context.Background()
	count := func(t *testing.T, conn *pgx.Conn, exact bool) int {
		t.Helper()
		q := `SELECT count(*) FROM notification_routes WHERE destination_id = 'internal-alerts' AND event_types @> '["rollout_halted"]'::jsonb`
		if exact {
			q = `SELECT count(*) FROM notification_routes WHERE destination_id = 'internal-alerts' AND event_types = '["rollout_halted"]'::jsonb AND enabled`
		}
		var n int
		if err := conn.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	dbURL, conn := scratchDatabase(t)
	upAll(t, dbURL)
	if n := count(t, conn, true); n != 1 {
		t.Errorf("an upgrade adds one enabled Internal Alerts rule for rollout_halted: %d", n)
	}
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBefore2156)
	if n := count(t, conn, false); n != 0 {
		t.Errorf("down removes the rule: %d", n)
	}

	dbURL, conn = scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBefore2156)
	if _, err := conn.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at)
		VALUES ('mine', 'internal-alerts', '["patch_run_failed", "rollout_halted"]'::jsonb, 'error', '[]'::jsonb, '[]'::jsonb, true, NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	upAll(t, dbURL)
	if n := count(t, conn, false); n != 1 {
		t.Errorf("an admin's own rule for rollout_halted is not doubled: %d", n)
	}

	dbURL, conn = scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBefore2156)
	if _, err := conn.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at)
		VALUES ('all', 'internal-alerts', '["*"]'::jsonb, 'error', '[]'::jsonb, '[]'::jsonb, true, NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	upAll(t, dbURL)
	if n := count(t, conn, true); n != 0 {
		t.Errorf("a catch-all Internal Alerts rule already covers rollout_halted: %d", n)
	}
}
