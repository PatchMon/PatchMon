package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestLongAgentTextsAreCutByTheUpgrade(t *testing.T) {
	ctx := context.Background()
	dbURL, conn := scratchDatabase(t)
	exec := func(sql string) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	migrateTo(t, pmmigrate.Open, dbURL, 128)
	for _, h := range []struct{ id, text, ifaces string }{{"long", `repeat('é<', 1000000)`, `'[{"name":"eth0"}]'`}, {"usual", `repeat('x', 500)`, `NULL`}} {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at, cpu_model, kernel_version, system_uptime, hostname, network_interfaces, compliance_scanner_status)
			VALUES ('` + h.id + `', '` + h.id + `', 'debian', ` + h.text + `, '` + h.id + `', '` + h.id + `', NOW(), ` + h.text + `, NULL, ` + h.text + `, 'web-1', ` + h.ifaces + `,
			jsonb_build_object('status', 'ready', 'install_events', jsonb_build_array(jsonb_build_object('message', ` + h.text + `))))`)
		exec(`INSERT INTO docker_containers (id, host_id, container_id, name, image_name, status, created_at, updated_at, labels) VALUES ('` + h.id + `', '` + h.id + `', 'c', 'n', 'i', 'running', NOW(), NOW(),
			jsonb_build_object('a', ` + h.text + `))`)
		exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, error_message, shell_output, created_at, updated_at) VALUES ('` + h.id + `', '` + h.id + `', 'j', 'patch_all', 'failed', ` + h.text + `, repeat(` + h.text + `, 4), NOW(), NOW())`)
		exec(`INSERT INTO packages (id, name, description, updated_at) VALUES ('` + h.id + `', '` + h.id + `', ` + h.text + `, NOW())`)
	}
	versions := func() (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT string_agg(xmin::text, ',' ORDER BY k) FROM (SELECT xmin, 'h' || id AS k FROM hosts UNION ALL SELECT xmin, 'd' || id FROM docker_containers
			UNION ALL SELECT xmin, 'r' || id FROM patch_runs UNION ALL SELECT xmin, 'p' || id FROM packages) rows`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	usual := func() (v string) {
		t.Helper()
		if err := conn.QueryRow(ctx, `SELECT (SELECT xmin::text FROM hosts WHERE id = 'usual') || ',' || (SELECT xmin::text FROM docker_containers WHERE id = 'usual') || ','
			|| (SELECT xmin::text FROM patch_runs WHERE id = 'usual') || ',' || (SELECT xmin::text FROM packages WHERE id = 'usual')`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return
	}
	untouched := usual()
	migrateTo(t, pmmigrate.Open, dbURL, 129)
	if got := usual(); got != untouched {
		t.Errorf("rows within the limits were written: %s, before %s", got, untouched)
	}
	size := func(sql string) (n int) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	for sql, want := range map[string]int{
		`SELECT length(os_version) FROM hosts WHERE id = 'long'`:                                                      512,
		`SELECT length(cpu_model) FROM hosts WHERE id = 'long'`:                                                       512,
		`SELECT length(system_uptime) FROM hosts WHERE id = 'long'`:                                                   512,
		`SELECT count(*) FROM hosts WHERE id = 'long' AND hostname = 'web-1' AND kernel_version IS NULL`:              1,
		`SELECT count(*) FROM hosts WHERE id = 'long' AND network_interfaces = '[{"name":"eth0"}]'`:                   1,
		`SELECT count(*) FROM hosts WHERE id = 'long' AND compliance_scanner_status = '{"status":"ready"}'`:           1,
		`SELECT count(*) FROM docker_containers WHERE id = 'long' AND labels IS NULL`:                                 1,
		`SELECT length(error_message) FROM patch_runs WHERE id = 'long'`:                                              16384,
		`SELECT length(description) FROM packages WHERE id = 'long'`:                                                  131072,
		`SELECT count(*) FROM patch_runs WHERE id = 'long' AND shell_output LIKE '%The rest was left out%'`:           1,
		`SELECT length(os_version) FROM hosts WHERE id = 'usual'`:                                                     500,
		`SELECT length(shell_output) FROM patch_runs WHERE id = 'usual'`:                                              2000,
		`SELECT length(description) FROM packages WHERE id = 'usual'`:                                                 500,
		`SELECT count(*) FROM docker_containers WHERE id = 'usual' AND labels IS NOT NULL`:                            1,
		`SELECT count(*) FROM hosts WHERE id = 'usual' AND compliance_scanner_status -> 'install_events' IS NOT NULL`: 1,
	} {
		if got := size(sql); got != want {
			t.Errorf("%s = %d, want %d", sql, got, want)
		}
	}
	once := versions()
	migrateTo(t, pmmigrate.Open, dbURL, 128)
	migrateTo(t, pmmigrate.Open, dbURL, 129)
	if twice := versions(); twice != once {
		t.Errorf("the second run wrote rows: %s, before %s", twice, once)
	}
}
