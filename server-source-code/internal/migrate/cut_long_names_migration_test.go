package migrate_test

import (
	"context"
	"testing"
	"time"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestLongNamesAreCutByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	text := func(sql string) (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql).Scan(&v); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	migrateTo(t, pmmigrate.Open, dbURL, 131)
	exec(`CREATE TABLE names AS SELECT * FROM (VALUES ('over', repeat('é', 255) || 'x'), ('at', repeat('é', 255)), ('below', 'Büro 1')) v (id, name)`)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, status, updated_at) SELECT id, name, 'debian', '12', id, id, 'active', '2026-01-02' FROM names`)
	exec(`INSERT INTO users (id, username, email, first_name, last_name, updated_at) SELECT id, id, id || '@example.org', name, NULL, '2026-01-02' FROM names`)
	exec(`INSERT INTO users (id, username, email, first_name, last_name, updated_at) SELECT 'last-' || id, 'last-' || id, 'last-' || id || '@example.org', 'Zoë', name, '2026-01-02' FROM names`)
	exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, updated_at) SELECT id, 'webhook', name, '', '2026-01-02' FROM names`)
	exec(`INSERT INTO scheduled_reports (id, name, cron_expr, definition, destination_ids, updated_at) SELECT id, name, '0 8 * * *', '{}', '[]', '2026-01-02' FROM names`)

	const all = ` FROM (SELECT 'h' AS kind, id, friendly_name AS name, updated_at, xmin FROM hosts UNION ALL SELECT 'f', id, first_name, updated_at, xmin FROM users WHERE id NOT LIKE 'last-%'
		UNION ALL SELECT 'l', substr(id, 6), last_name, updated_at, xmin FROM users WHERE id LIKE 'last-%'
		UNION ALL SELECT 'd', id, display_name, updated_at, xmin FROM notification_destinations WHERE id IN (SELECT id FROM names)
		UNION ALL SELECT 'r', id, name, updated_at, xmin FROM scheduled_reports) rows`
	untouched := `SELECT string_agg(kind || id || xmin::text, ',' ORDER BY kind, id)` + all + ` WHERE id <> 'over'`
	changes := `SELECT COUNT(*)::text || ' ' || COALESCE(MAX(id), 0)::text FROM calendar_changes`
	rowsBefore, changesBefore := text(untouched), text(changes)
	migrateTo(t, pmmigrate.Open, dbURL, 132)
	if got := text(untouched); got != rowsBefore {
		t.Errorf("names within the limit were written: %s, before %s", got, rowsBefore)
	}
	if got := text(changes); got != changesBefore {
		t.Errorf("calendar changes %s, before %s", got, changesBefore)
	}
	if got := text(`SELECT COUNT(*)::text` + all + ` WHERE name = CASE id WHEN 'below' THEN 'Büro 1' ELSE repeat('é', 255) END AND updated_at = '2026-01-02'`); got != "15" {
		t.Errorf("%s of 15 names are right", got)
	}
	if got := text(`SELECT COUNT(*)::text FROM users WHERE id LIKE 'last-%' AND first_name = 'Zoë' OR id = 'over' AND last_name IS NULL`); got != "4" {
		t.Errorf("%s of 4 other names are as they were", got)
	}

	migrateTo(t, pmmigrate.Open, dbURL, 131)
	if got := text(`SELECT char_length(friendly_name)::text FROM hosts WHERE id = 'over'`); got != "255" {
		t.Errorf("after the down migration the name has %s characters", got)
	}
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, status, updated_at) SELECT n, repeat('é', 5000), 'debian', '12', n, n, 'active', NOW() FROM generate_series(1, 2000) n`)
	began := time.Now()
	migrateTo(t, pmmigrate.Open, dbURL, 132)
	t.Logf("2,000 hosts with long names took %s", time.Since(began).Round(time.Millisecond))
	if got := text(`SELECT MAX(char_length(friendly_name))::text FROM hosts`); got != "255" {
		t.Errorf("the longest name has %s characters", got)
	}
}
