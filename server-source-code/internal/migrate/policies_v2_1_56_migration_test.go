package migrate_test

import (
	"context"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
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

func TestMigratedIntegrationOverridesRaiseAnUpgradeNote(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBefore2156)
	for _, s := range []string{
		`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		 SELECT 'n' || n, 'note-' || n, 'linux', '1', NOW(), 'n' || n, 'n' || n FROM generate_series(1, 4) n`,
		`INSERT INTO host_policy_overrides (host_id, settings, legacy_copy) VALUES
		 ('n1', '{"version": 1, "integrations": {"docker_enabled": true}}', true),
		 ('n2', '{"version": 1, "integrations": {"docker_enabled": false}}', true),
		 ('n3', '{"version": 1, "integrations": {"docker_enabled": true}}', false),
		 ('n4', '{"version": 1, "schedule": {"patch_delay_type": "immediate"}}', true)`,
	} {
		if _, err := conn.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	upAll(t, dbURL)

	q := db.New(conn)
	hosts := func() []string {
		t.Helper()
		rows, err := q.ListUnacknowledgedPolicyUpgradeNotes(ctx, 1000)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			if r.Kind == "legacy_integrations" {
				out = append(out, r.HostID)
			}
		}
		return out
	}
	if got := hosts(); len(got) != 2 || got[0] != "n1" || got[1] != "n2" {
		t.Fatalf("only hosts whose upgrade copy still sets integrations get a note: %v", got)
	}
	if _, err := conn.Exec(ctx, `UPDATE host_policy_overrides SET settings = jsonb_set(settings, '{integrations}', '{}') WHERE host_id = 'n2'`); err != nil {
		t.Fatal(err)
	}
	if got := hosts(); len(got) != 1 || got[0] != "n1" {
		t.Errorf("a note drops out once its override no longer sets integrations: %v", got)
	}
	if n, err := q.CountUnacknowledgedPolicyUpgradeNotes(ctx); err != nil || n != 1 {
		t.Errorf("the count matches the list: %d %v", n, err)
	}

	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBefore2156)
	var left int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM policy_upgrade_notes WHERE kind = 'legacy_integrations'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("down removes the notes: %d %v", left, err)
	}
}
