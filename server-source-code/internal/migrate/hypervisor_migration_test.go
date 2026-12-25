package migrate_test

import (
	"context"
	"fmt"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestHypervisorLinksMigrationUpDownUp(t *testing.T) {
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
	migrateTo(t, pmmigrate.Open, dbURL, 126)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at)
		VALUES ('n', 'n', 'debian', '13', 'n', 'n', NOW()), ('a', 'a', 'debian', '13', 'a', 'a', NOW()), ('b', 'b', 'debian', '13', 'b', 'b', NOW())`)
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, 127)
		exec(`INSERT INTO hypervisors (host_id, platform, platform_name, version, id_label, node_name, cluster_key, reported_at) VALUES ('n', 'p', 'P', '1', 'ID', 'n', 'k', NOW())`)
		exec(`INSERT INTO hypervisor_guests (id, node_host_id, external_id, name, kind, state, first_seen_at, last_seen_at) VALUES ('g', 'n', '1', 'g', 'vm', 'running', NOW(), NOW())`)
		exec(`INSERT INTO host_hypervisor_links (host_id, guest_id, method, created_at, updated_at) VALUES ('a', 'g', 'uuid', NOW(), NOW())`)
		if _, err := conn.Exec(ctx, `INSERT INTO host_hypervisor_links (host_id, guest_id, method, created_at, updated_at) VALUES ('b', 'g', 'uuid', NOW(), NOW())`); err == nil {
			t.Error("one guest linked to two hosts")
		}
		exec(`DELETE FROM hypervisors WHERE host_id = 'n'`)
		if n := count(`SELECT count(*) FROM host_hypervisor_links WHERE host_id = 'a' AND guest_id IS NULL`); n != 1 {
			t.Error("removing a node did not release the link")
		}
		migrateTo(t, pmmigrate.Open, dbURL, 126)
		if n := count(`SELECT count(*) FROM pg_class WHERE relname LIKE '%hypervisor%'`); n != 0 {
			t.Errorf("%d things left after going down", n)
		}
	}
}

func TestGuestSnapshotsMigrationUpDownUp(t *testing.T) {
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
	migrateTo(t, pmmigrate.Open, dbURL, 127)
	exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at) VALUES ('n', 'n', 'debian', '13', 'n', 'n', NOW()), ('a', 'a', 'debian', '13', 'a', 'a', NOW())`)
	exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ('r', 'a', 'r', 'patch_all', 'running', NOW())`)
	job := `INSERT INTO guest_jobs (id, node_host_id, host_id, op, request, status, deadline_at, created_at) VALUES ('%s', 'n', 'a', 'snapshot_%s', '{}', 'sent', NOW(), NOW())`
	for range 2 {
		migrateTo(t, pmmigrate.Open, dbURL, 128)
		if n := count(`SELECT count(*) FROM patch_runs WHERE actions IS NULL AND phase IS NULL`); n != 1 {
			t.Error("an existing run got a phase")
		}
		if n := count(`SELECT count(*) FROM alert_config WHERE alert_type IN ('guest_snapshot_overdue', 'guest_storage_high') AND default_severity = 'warning'`); n != 2 {
			t.Errorf("%d alert types", n)
		}
		if n := count(`SELECT count(*) FROM alert_config WHERE alert_type = 'guest_snapshot_stuck' AND default_severity = 'critical'`); n != 1 {
			t.Errorf("%d critical alert types", n)
		}
		exec(fmt.Sprintf(job, "1", "create"))
		if _, err := conn.Exec(ctx, fmt.Sprintf(job, "2", "delete")); err == nil {
			t.Error("a node can make and remove snapshots at once")
		}
		migrateTo(t, pmmigrate.Open, dbURL, 127)
		if n := count(`SELECT (SELECT count(*) FROM pg_class WHERE relname LIKE 'guest_%' OR relname LIKE 'patch_run_steps%')
			+ (SELECT count(*) FROM alert_config WHERE alert_type LIKE 'guest_%') + (SELECT count(*) FROM information_schema.columns WHERE (table_name = 'patch_runs' AND column_name IN ('actions', 'phase')) OR column_name = 'proved_guest_id')`); n != 0 {
			t.Errorf("%d things left after going down", n)
		}
	}
}
