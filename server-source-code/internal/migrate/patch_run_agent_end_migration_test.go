package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestPatchRunAgentEndMigration(t *testing.T) {
	for _, zone := range []string{"UTC", "Asia/Tokyo", "America/New_York"} {
		t.Run(zone, func(t *testing.T) { testPatchRunAgentEndMigration(t, zone) })
	}
}

func testPatchRunAgentEndMigration(t *testing.T, zone string) {
	const version = 127
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER DATABASE ` + conn.Config().Database + ` SET timezone = '` + zone + `'`)
	runs := map[string]struct {
		status, started, completed string
		waits                      bool
	}{
		"disconnected-recent":  {"agent_disconnected", "2 hours", "1 hour", true},
		"disconnected-old":     {"agent_disconnected", "7 hours", "1 hour", false},
		"disconnected-unknown": {"agent_disconnected", "", "1 hour", true},
		"cancelled":            {"cancelled", "2 hours", "1 hour", false},
		"completed":            {"completed", "2 hours", "1 hour", false},
		"running":              {"running", "2 hours", "", false},
	}
	migrateTo(t, pmmigrate.Open, dbURL, version-1)
	for id, r := range runs {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1, 'linux', '1', NOW(), $1, $1)`, id)
		exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, started_at, completed_at, updated_at)
			VALUES ($1, $1, $1, 'patch_all', $2, NOW() AT TIME ZONE 'UTC' - NULLIF($3, '')::interval, NOW() AT TIME ZONE 'UTC' - NULLIF($4, '')::interval, NOW())`, id, r.status, r.started, r.completed)
	}
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, version)
		for id, r := range runs {
			var waits bool
			if err := conn.QueryRow(ctx, `SELECT agent_end_pending FROM patch_runs WHERE id = $1`, id).Scan(&waits); err != nil || waits != r.waits {
				t.Errorf("%s: agent_end_pending = %v %v, want %v", id, waits, err, r.waits)
			}
		}
		migrateTo(t, pmmigrate.Open, dbURL, version-1)
		var left int
		if err := conn.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM information_schema.columns WHERE table_name = 'patch_runs' AND column_name = 'agent_end_pending')
			+ (SELECT COUNT(*) FROM pg_indexes WHERE indexname = 'patch_runs_agent_end_pending')`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("the way back leaves %d objects: %v", left, err)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, version)
	var kept int
	if err := conn.QueryRow(ctx, `SELECT COUNT(*) FROM patch_runs`).Scan(&kept); err != nil || kept != len(runs) {
		t.Fatalf("%d runs left of %d: %v", kept, len(runs), err)
	}
}
