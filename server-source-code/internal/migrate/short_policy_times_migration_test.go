package migrate_test

import (
	"context"
	"strings"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestLongPolicyTimesAreShortenedByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	schedule := func(table, key, id string) (start, fixed, zone string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT COALESCE(settings -> 'schedule' ->> 'window_start', ''), COALESCE(settings -> 'schedule' ->> 'fixed_time_utc', ''), COALESCE(settings -> 'schedule' ->> 'timezone', '')
			FROM `+table+` WHERE `+key+` = $1`, id).Scan(&start, &fixed, &zone); err != nil {
			t.Fatalf("%s %s: %v", table, id, err)
		}
		return
	}

	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) SELECT n, n, 'linux', '1', NOW(), n, n FROM unnest(ARRAY['h1', 'h2', 'h3']) n`)
	exec(`INSERT INTO patch_policies (id, name, patch_delay_type, fixed_time_utc, updated_at) VALUES ('tabs', 'tabs', 'fixed_time', repeat(E'\t', 250000) || '03:04', NOW()), ('zeros', 'zeros', 'fixed_time', '000000005:06', NOW())`)
	migrateTo(t, pmmigrate.Open, dbURL, 71)
	if _, fixed, _ := schedule("policies", "id", "tabs"); fixed != "03:04" {
		t.Errorf("the copy of an old policy has a time of %d characters", len(fixed))
	}

	migrateTo(t, pmmigrate.Open, dbURL, 132)
	times := map[string]string{"spaces": strings.Repeat(" ", 250000) + "8:00", "wide": "08:05:09" + strings.Repeat("\u00a0", 100000), "digits": strings.Repeat("0", 200000) + ":+007:0", "ten": " 10:20:30 ", "short": " 8:00"}
	for id, v := range times {
		if _, _, _, err := store.ParseHHMM(v); err != nil {
			t.Fatalf("%s was never accepted: %v", id, err)
		}
		exec(`INSERT INTO policies (id, name, settings, updated_at) VALUES ($1, $1, jsonb_build_object('version', 1, 'schedule', jsonb_build_object('trigger', 'recurring', 'recurrence', 'daily', 'window_start', $2::text, 'timezone', 'Europe/London')), '2026-01-02')`, id, v)
	}
	exec(`UPDATE host_policy_overrides SET settings = jsonb_build_object('version', 1, 'schedule', jsonb_build_object('window_start', $1::text, 'fixed_time_utc', $1::text, 'timezone', $2::text), 'reboot', '{"reboot_policy": "always"}'::jsonb), updated_at = '2026-01-02' WHERE host_id = 'h1'`,
		times["spaces"], "./Europe/"+strings.Repeat("./", 50)+"/London")
	exec(`UPDATE host_policy_overrides SET settings = jsonb_build_object('version', 1, 'schedule', jsonb_build_object('timezone', repeat('x', 65))), updated_at = '2026-01-02' WHERE host_id = 'h2'`)
	rows := func() (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT (SELECT string_agg(id || xmin::text, ',' ORDER BY id) FROM policies WHERE id IN ('short', 'policy-default')) || (SELECT xmin::text FROM host_policy_overrides WHERE host_id = 'h3')`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	before := rows()
	migrateTo(t, pmmigrate.Open, dbURL, 133)
	if got := rows(); got != before {
		t.Errorf("settings within the limits were written: %s, before %s", got, before)
	}
	for id, old := range times {
		start, _, zone := schedule("policies", "id", id)
		h, m, s, err := store.ParseHHMM(start)
		oh, om, os, _ := store.ParseHHMM(old)
		if err != nil || len(start) > 8 || h != oh || m != om || s != os || zone != "Europe/London" {
			t.Errorf("%s: %d characters, %.20q, zone %q, %v", id, len(start), start, zone, err)
		}
	}
	if _, fixed, _ := schedule("policies", "id", "zeros"); fixed != "05:06" {
		t.Errorf("the old policy with zeros has %q", fixed)
	}
	if start, fixed, zone := schedule("host_policy_overrides", "host_id", "h1"); start != "08:00" || fixed != "08:00" || zone != "Europe/London" {
		t.Errorf("override: %.20q %.20q %.80q", start, fixed, zone)
	}
	if _, _, zone := schedule("host_policy_overrides", "host_id", "h2"); zone != "" {
		t.Errorf("a zone that cannot be shortened stays: %q", zone)
	}
	var kept int
	if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM policies WHERE updated_at = '2026-01-02') + (SELECT COUNT(*) FROM host_policy_overrides WHERE updated_at = '2026-01-02' AND (host_id = 'h2' OR settings -> 'reboot' ->> 'reboot_policy' = 'always'))`).Scan(&kept); err != nil || kept != len(times)+2 {
		t.Errorf("%d rows keep their date and other settings, %v", kept, err)
	}
	assertValidSettings(t, conn)
}
