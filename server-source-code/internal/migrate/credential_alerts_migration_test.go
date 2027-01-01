package migrate_test

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/jackc/pgx/v5"
)

// credentialAlertsVersion reads the migration's version from its file name.
func credentialAlertsVersion(t *testing.T) uint {
	t.Helper()
	files, err := filepath.Glob("migrations/*_credential_alerts.up.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("%v %v", files, err)
	}
	digits, _, _ := strings.Cut(filepath.Base(files[0]), "_")
	v, err := strconv.ParseUint(digits, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	return uint(v)
}

var credentialAlerts = []string{"api_credential_created", "mcp_client_added"}

func alertConfigRow(t *testing.T, conn *pgx.Conn, alertType string) string {
	t.Helper()
	var got string
	err := conn.QueryRow(context.Background(), `SELECT concat_ws(' ', is_enabled, default_severity, notification_enabled, category) FROM alert_config WHERE alert_type = $1`, alertType).Scan(&got)
	if err != nil && err != pgx.ErrNoRows {
		t.Fatal(err)
	}
	return got
}

func TestCredentialAlertsAreOnAndRoutedToInternalAlerts(t *testing.T) {
	ctx := context.Background()
	version := credentialAlertsVersion(t)
	before := func(t *testing.T, sql string) (string, *pgx.Conn) {
		dbURL, conn := scratchDatabase(t)
		migrateTo(t, pmmigrate.Open, dbURL, version-1)
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		return dbURL, conn
	}
	everything := `SELECT coalesce(string_agg(x, E'\n' ORDER BY x), '') FROM (
		SELECT row_to_json(c)::text x FROM alert_config c UNION ALL SELECT row_to_json(r)::text FROM notification_routes r) s`
	snapshot := func(t *testing.T, conn *pgx.Conn) string {
		var s string
		if err := conn.QueryRow(ctx, everything).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	t.Run("up adds both and down removes only them", func(t *testing.T) {
		dbURL, conn := before(t, `UPDATE alert_config SET is_enabled = false, default_severity = 'critical', alert_delay_seconds = 60 WHERE alert_type = 'user_created';
			INSERT INTO notification_routes (id, destination_id, event_types, min_severity, enabled) VALUES ('mine', 'internal-alerts', '["user_created", "host_down"]', 'error', false);
			INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('hook', 'webhook', 'Hook');
			INSERT INTO notification_routes (id, destination_id, event_types) VALUES ('hook-all', 'hook', '["*"]')`)
		old := snapshot(t, conn)
		migrateTo(t, pmmigrate.Open, dbURL, version)
		for _, ev := range credentialAlerts {
			if got := alertConfigRow(t, conn, ev); got != "t warning t security" {
				t.Errorf("%s settings: %q", ev, got)
			}
			if covering, exact := internalRulesFor(t, conn, ev); covering != 1 || exact != 1 {
				t.Errorf("%s: %d covering rules, %d default rules, want 1 and 1", ev, covering, exact)
			}
		}
		migrateTo(t, pmmigrate.Open, dbURL, version-1)
		if got := snapshot(t, conn); got != old {
			t.Errorf("after down:\n%s\nwant:\n%s", got, old)
		}
	})

	t.Run("down keeps a default rule that an admin edited", func(t *testing.T) {
		for name, edit := range map[string]string{
			"other events":        `event_types = '["api_credential_created", "user_created"]'`,
			"another destination": `destination_id = 'hook'`,
		} {
			dbURL, conn := before(t, `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ('hook', 'webhook', 'Hook')`)
			migrateTo(t, pmmigrate.Open, dbURL, version)
			if _, err := conn.Exec(ctx, `UPDATE notification_routes SET `+edit+` WHERE id = 'default-api-credential-created'`); err != nil {
				t.Fatal(err)
			}
			migrateTo(t, pmmigrate.Open, dbURL, version-1)
			var left string
			if err := conn.QueryRow(ctx, `SELECT coalesce(string_agg(id, ' '), '') FROM notification_routes WHERE id LIKE 'default-%'`).Scan(&left); err != nil || left != "default-api-credential-created" {
				t.Errorf("%s: %q is left, %v", name, left, err)
			}
			migrateTo(t, pmmigrate.Open, dbURL, version)
		}
	})

	t.Run("existing settings and rules stay", func(t *testing.T) {
		dbURL, conn := before(t, `INSERT INTO alert_config (id, alert_type, is_enabled, default_severity, category, updated_at) VALUES ('own', 'api_credential_created', false, 'error', 'security', NOW());
			INSERT INTO notification_routes (id, destination_id, event_types, min_severity, enabled) VALUES ('own', 'internal-alerts', '["api_credential_created"]', 'critical', false)`)
		old := snapshot(t, conn)
		migrateTo(t, pmmigrate.Open, dbURL, version)
		if got := alertConfigRow(t, conn, "api_credential_created"); got != "f error t security" {
			t.Errorf("settings changed to %q", got)
		}
		if covering, exact := internalRulesFor(t, conn, "api_credential_created"); covering != 1 || exact != 0 {
			t.Errorf("%d covering rules, %d added", covering, exact)
		}
		migrateTo(t, pmmigrate.Open, dbURL, version-1)
		if got := snapshot(t, conn); got != old {
			t.Errorf("after down:\n%s\nwant:\n%s", got, old)
		}
	})

	for name, sql := range map[string]string{
		"a rule for all events covers both":    `INSERT INTO notification_routes (id, destination_id, event_types) VALUES ('all', 'internal-alerts', '["*"]')`,
		"no rule without the internal channel": `DELETE FROM notification_destinations WHERE id = 'internal-alerts'`,
	} {
		t.Run(name, func(t *testing.T) {
			dbURL, conn := before(t, sql)
			migrateTo(t, pmmigrate.Open, dbURL, version)
			for _, ev := range credentialAlerts {
				if got := alertConfigRow(t, conn, ev); got != "t warning t security" {
					t.Errorf("%s settings: %q", ev, got)
				}
				if _, exact := internalRulesFor(t, conn, ev); exact != 0 {
					t.Errorf("%s: %d rules added", ev, exact)
				}
			}
		})
	}
}
