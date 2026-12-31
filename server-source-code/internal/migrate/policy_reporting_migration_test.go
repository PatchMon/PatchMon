package migrate_test

import (
	"context"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestHostDownSettingsMoveIntoTheOverride(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	has := func(when, host, want string) {
		t.Helper()
		var got string
		if err := conn.QueryRow(ctx, `SELECT COALESCE((SELECT settings::text FROM host_policy_overrides WHERE host_id = $1), 'none')`, host).Scan(&got); err != nil {
			t.Fatal(err)
		}
		var same bool
		if got == "none" || want == "none" {
			same = got == want
		} else if err := conn.QueryRow(ctx, `SELECT $1::text::jsonb = $2::text::jsonb`, got, want).Scan(&same); err != nil {
			t.Fatal(err)
		}
		if !same {
			t.Errorf("%s: %s has %s, want %s", when, host, got, want)
		}
	}

	migrateTo(t, pmmigrate.Open, dbURL, 133)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, host_down_alerts_enabled)
		SELECT n, n, 'linux', '1', NOW(), n, n, v FROM (VALUES ('inherits', NULL), ('on', true), ('off', false), ('own', false), ('plain', NULL)) x(n, v)`)
	exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('own', '{"version": 1, "reboot": {"reboot_policy": "always"}, "integrations": {"docker_enabled": true}}'), ('plain', '{"version": 1, "reboot": {"reboot_policy": "never"}}')`)

	moved := func(when string) {
		t.Helper()
		has(when, "inherits", "none")
		has(when, "on", `{"version": 1, "reporting": {"host_down_alerts": true}}`)
		has(when, "off", `{"version": 1, "reporting": {"host_down_alerts": false}}`)
		has(when, "own", `{"version": 1, "reboot": {"reboot_policy": "always"}, "integrations": {"docker_enabled": true}, "reporting": {"host_down_alerts": false}}`)
		has(when, "plain", `{"version": 1, "reboot": {"reboot_policy": "never"}}`)
		assertValidSettings(t, conn)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 134)
	moved("up")

	exec(`UPDATE policies SET settings = settings || '{"reporting": {"host_down_threshold_seconds": 60}}' WHERE is_default`)
	migrateTo(t, pmmigrate.Open, dbURL, 133)
	has("down", "on", "none")
	has("down", "off", "none")
	has("down", "own", `{"version": 1, "reboot": {"reboot_policy": "always"}, "integrations": {"docker_enabled": true}}`)
	has("down", "plain", `{"version": 1, "reboot": {"reboot_policy": "never"}}`)
	var left, kept int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM policies WHERE settings ? 'reporting'), (SELECT count(*) FROM hosts WHERE host_down_alerts_enabled IS NOT NULL)`).Scan(&left, &kept); err != nil || left != 0 || kept != 3 {
		t.Errorf("down: %d policies keep the section, %d hosts keep their old value, %v", left, kept, err)
	}

	migrateTo(t, pmmigrate.Open, dbURL, 134)
	moved("up again")
}

func TestMovingHostDownSettingsOfManyHostsIsQuick(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, 133)
	if _, err := conn.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, host_down_alerts_enabled)
		SELECT 'h' || n, 'h' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n, n % 2 = 0 FROM generate_series(1, 50000) n`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	migrateTo(t, pmmigrate.Open, dbURL, 134)
	took := time.Since(start)
	t.Logf("50000 hosts in %s", took)
	if took > 30*time.Second {
		t.Errorf("50000 hosts took %s", took)
	}
	var n int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM host_policy_overrides o JOIN hosts h ON h.id = o.host_id WHERE o.settings -> 'reporting' -> 'host_down_alerts' = to_jsonb(h.host_down_alerts_enabled)`).Scan(&n); err != nil || n != 50000 {
		t.Errorf("%d hosts moved, %v", n, err)
	}
}
