package migrate_test

import (
	"context"
	"os"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/jackc/pgx/v5"
)

const (
	failureEventsMigration = 110
	failureEventsUpFile    = "migrations/000110_v2-1-57_failure_events_internal_alerts.up.sql"
)

var failureEvents = []string{"patch_run_failed", "host_reboot_failed", "compliance_scan_failed"}

func internalRulesFor(t *testing.T, conn *pgx.Conn, event string) (covering, exactEnabled int) {
	t.Helper()
	ctx := context.Background()
	if err := conn.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE event_types @> jsonb_build_array($1::text) OR event_types @> '["*"]'::jsonb),
		count(*) FILTER (WHERE event_types = jsonb_build_array($1::text) AND enabled AND min_severity = 'informational'
			AND host_group_ids = '[]'::jsonb AND host_ids = '[]'::jsonb)
		FROM notification_routes WHERE destination_id = 'internal-alerts'`, event).Scan(&covering, &exactEnabled); err != nil {
		t.Fatal(err)
	}
	return covering, exactEnabled
}

func TestFailureEventsRoutedToInternalAlerts(t *testing.T) {
	ctx := context.Background()
	upSQL, err := os.ReadFile(failureEventsUpFile)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("fresh install and rerun", func(t *testing.T) {
		dbURL, conn := scratchDatabase(t)
		upAll(t, dbURL)
		if _, err := conn.Exec(ctx, string(upSQL)); err != nil {
			t.Fatalf("second run: %v", err)
		}
		for _, ev := range failureEvents {
			if covering, exact := internalRulesFor(t, conn, ev); covering != 1 || exact != 1 {
				t.Errorf("%s: %d covering rules, %d default rules, want 1 and 1", ev, covering, exact)
			}
		}
		migrateTo(t, pmmigrate.Open, dbURL, failureEventsMigration-1)
		migrateTo(t, pmmigrate.Open, dbURL, failureEventsMigration)
		for _, ev := range failureEvents {
			if covering, _ := internalRulesFor(t, conn, ev); covering != 1 {
				t.Errorf("%s after down and up: %d covering rules, want 1", ev, covering)
			}
		}
	})

	t.Run("upgrade keeps an admin's rules", func(t *testing.T) {
		dbURL, conn := scratchDatabase(t)
		migrateTo(t, pmmigrate.Open, dbURL, failureEventsMigration-1)
		if _, err := conn.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at) VALUES
			('mine', 'internal-alerts', '["patch_run_failed", "rollout_halted"]'::jsonb, 'error', '[]'::jsonb, '["h1"]'::jsonb, true, NOW(), NOW()),
			('off', 'internal-alerts', '["host_reboot_failed"]'::jsonb, 'critical', '[]'::jsonb, '[]'::jsonb, false, NOW(), NOW())`); err != nil {
			t.Fatal(err)
		}
		upAll(t, dbURL)
		if _, err := conn.Exec(ctx, string(upSQL)); err != nil {
			t.Fatalf("second run: %v", err)
		}
		for _, ev := range []string{"patch_run_failed", "host_reboot_failed"} {
			if covering, exact := internalRulesFor(t, conn, ev); covering != 1 || exact != 0 {
				t.Errorf("%s: %d covering rules, %d added, want the admin's rule only", ev, covering, exact)
			}
		}
		if covering, exact := internalRulesFor(t, conn, "compliance_scan_failed"); covering != 1 || exact != 1 {
			t.Errorf("compliance_scan_failed: %d covering, %d added, want it added", covering, exact)
		}
		var sev string
		var enabled bool
		if err := conn.QueryRow(ctx, `SELECT min_severity, enabled FROM notification_routes WHERE id = 'off'`).Scan(&sev, &enabled); err != nil {
			t.Fatal(err)
		}
		if sev != "critical" || enabled {
			t.Errorf("the admin's disabled rule changed: severity %q enabled %v", sev, enabled)
		}
	})

	t.Run("catch-all rule covers every event", func(t *testing.T) {
		dbURL, conn := scratchDatabase(t)
		migrateTo(t, pmmigrate.Open, dbURL, failureEventsMigration-1)
		if _, err := conn.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at)
			VALUES ('all', 'internal-alerts', '["*"]'::jsonb, 'error', '[]'::jsonb, '[]'::jsonb, true, NOW(), NOW())`); err != nil {
			t.Fatal(err)
		}
		upAll(t, dbURL)
		for _, ev := range failureEvents {
			if _, exact := internalRulesFor(t, conn, ev); exact != 0 {
				t.Errorf("%s: a catch-all rule already covers it, %d added", ev, exact)
			}
		}
	})

	t.Run("rule for another destination does not count", func(t *testing.T) {
		dbURL, conn := scratchDatabase(t)
		migrateTo(t, pmmigrate.Open, dbURL, failureEventsMigration-1)
		if _, err := conn.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled, created_at, updated_at)
			VALUES ('hook', 'webhook', 'Hook', '{}', true, NOW(), NOW())`); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, `INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled, created_at, updated_at)
			VALUES ('ext', 'hook', '["patch_run_failed"]'::jsonb, 'informational', '[]'::jsonb, '[]'::jsonb, true, NOW(), NOW())`); err != nil {
			t.Fatal(err)
		}
		upAll(t, dbURL)
		if _, exact := internalRulesFor(t, conn, "patch_run_failed"); exact != 1 {
			t.Errorf("a webhook rule does not put failures on the Alerts page: %d Internal Alerts rules added", exact)
		}
	})
}
