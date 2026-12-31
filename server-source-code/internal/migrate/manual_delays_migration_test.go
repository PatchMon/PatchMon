package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

func seedLostDelays(t *testing.T, secondDelay bool) (string, *pgx.Conn) {
	t.Helper()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(context.Background(), sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, created_at, api_id, api_key)
		SELECT n, n, 'linux', '1', NOW(), '2026-01-01', n, n FROM unnest(ARRAY['pinned', 'elsewhere', 'excluded', 'kept', 'now']) n`)
	exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW()), ('g2', 'g2', NOW())`)
	exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m1', 'pinned', 'g'), ('m2', 'excluded', 'g'), ('m3', 'kept', 'g'), ('m4', 'now', 'g')`)
	exec(`INSERT INTO patch_policies (id, name, patch_delay_type, delay_minutes, fixed_time_utc, updated_at) VALUES
		('lost', 'lost', 'delayed', 30, NULL, NOW()), ('null', 'null', 'delayed', 30, NULL, NOW()), ('huge', 'huge', 'delayed', 600000, NULL, NOW()),
		('own', 'own', 'delayed', 30, NULL, NOW()), ('changed', 'changed', 'delayed', 30, NULL, NOW()), ('fixed', 'fixed', 'fixed_time', NULL, '02:00', NOW()),
		('zero', 'zero', 'delayed', 0, NULL, NOW()), ('other', 'other', 'delayed', 90, NULL, NOW())`)
	exec(`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ('a', 'lost', 'host_group', 'g', NOW())`)
	if secondDelay {
		exec(`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ('b', 'other', 'host_group', 'g2', NOW())`)
	}
	exec(`INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at) VALUES ('e', 'lost', 'excluded', NOW())`)
	migrateTo(t, pmmigrate.Open, dbURL, 134)

	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, created_at, api_id, api_key) VALUES ('later', 'later', 'linux', '1', NOW(), NOW() + interval '1 day', 'later', 'later')`)
	exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m5', 'later', 'g')`)
	exec(`INSERT INTO policies (id, name, settings) VALUES ('new', 'new', '{"version":1,"schedule":{"patch_delay_type":"delayed"}}')`)
	exec(`UPDATE policies SET settings = settings #- '{schedule,delay_minutes}' WHERE id IN ('lost', 'huge')`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,delay_minutes}', 'null') WHERE id = 'null'`)
	exec(`UPDATE policies SET settings = jsonb_set(settings, '{schedule,delay_minutes}', '45') WHERE id = 'own'`)
	exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"patch_delay_type":"immediate"}}' WHERE id = 'changed'`)
	exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"patch_delay_type":"delayed"}}' WHERE id = 'zero'`)
	exec(`INSERT INTO host_policy_overrides (host_id, settings) SELECT h, '{"version":1,"schedule":{"trigger":"manual","patch_delay_type":"delayed"},"reboot":{"reboot_policy":"never"}}'
		FROM unnest(ARRAY['pinned', 'elsewhere', 'excluded', 'later']) h ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings`)
	exec(`UPDATE host_policy_overrides SET settings = '{"version":1,"schedule":{"patch_delay_type":"delayed","delay_minutes":7}}' WHERE host_id = 'kept'`)
	exec(`UPDATE host_policy_overrides SET settings = '{"version":1,"schedule":{"patch_delay_type":"immediate"}}' WHERE host_id = 'now'`)
	return dbURL, conn
}

func delaysOf(t *testing.T, conn *pgx.Conn, sql string) map[string]int {
	t.Helper()
	rows, err := conn.Query(context.Background(), sql)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		out[id] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantDelays(t *testing.T, what string, got, want map[string]int) {
	t.Helper()
	for id, n := range want {
		if got[id] != n {
			t.Errorf("%s: %s = %d, want %d", what, id, got[id], n)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestLostManualDelaysAreRestored(t *testing.T) {
	const (
		policies  = `SELECT id, COALESCE((settings -> 'schedule' ->> 'delay_minutes')::int, -1) FROM policies`
		overrides = `SELECT host_id, COALESCE((settings -> 'schedule' ->> 'delay_minutes')::int, -1) FROM host_policy_overrides`
		notes     = `SELECT host_id, 1 FROM policy_upgrade_notes WHERE kind = 'delay_missing'`
		versions  = `SELECT id || xmin::text, 1 FROM policies UNION ALL SELECT host_id || xmin::text, 1 FROM host_policy_overrides`
	)
	for _, tc := range []struct {
		name        string
		secondDelay bool
		overrides   map[string]int
		notes       map[string]int
	}{
		{"one delay it can have been", false, map[string]int{"pinned": 30, "elsewhere": -1, "excluded": -1, "later": -1, "kept": 7, "now": -1}, map[string]int{"elsewhere": 1, "excluded": 1, "later": 1}},
		{"several delays", true, map[string]int{"pinned": -1, "elsewhere": -1, "excluded": -1, "later": -1, "kept": 7, "now": -1}, map[string]int{"pinned": 1, "elsewhere": 1, "excluded": 1, "later": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dbURL, conn := seedLostDelays(t, tc.secondDelay)
			check := func(when string) {
				t.Helper()
				wantDelays(t, when+", policies", delaysOf(t, conn, policies), map[string]int{"lost": 30, "null": 30, "huge": 525600, "own": 45,
					"changed": -1, "fixed": -1, "zero": -1, "other": 90, "new": -1, "policy-default": -1})
				wantDelays(t, when+", overrides", delaysOf(t, conn, overrides), tc.overrides)
				wantDelays(t, when+", notes", delaysOf(t, conn, notes), tc.notes)
			}
			migrateTo(t, pmmigrate.Open, dbURL, 135)
			check("up")
			before := delaysOf(t, conn, versions)

			m, err := pmmigrate.Open(dbURL)
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Migrate(134); err != nil && err != migrate.ErrNoChange {
				t.Fatal(err)
			}
			_, _ = m.Close()
			wantDelays(t, "down, notes", delaysOf(t, conn, notes), map[string]int{})
			migrateTo(t, pmmigrate.Open, dbURL, 135)
			check("up again")
			wantDelays(t, "rows written by the second run", delaysOf(t, conn, versions), before)

			var kept int
			if err := conn.QueryRow(context.Background(), `SELECT count(*) FROM host_policy_overrides WHERE settings -> 'reboot' ->> 'reboot_policy' = 'never' AND settings -> 'schedule' ->> 'trigger' = 'manual'`).Scan(&kept); err != nil || kept != 4 {
				t.Errorf("%d overrides keep their other settings, want 4: %v", kept, err)
			}
			if _, err := conn.Exec(context.Background(), `UPDATE policies SET settings = settings #- '{schedule,delay_minutes}' WHERE id = 'null'`); err != nil {
				t.Fatal(err)
			}
			assertValidSettings(t, conn)
		})
	}
}
