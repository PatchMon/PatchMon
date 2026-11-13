package migrate_test

import (
	"context"
	"testing"

	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
)

func TestPolicyIntegrationsMigrationNeverLeavesALockedIntegrationOn(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, 77)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	host := func(id string, docker, compliance bool, perms string) {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, docker_enabled, compliance_enabled, agent_permissions)
		      VALUES ($1, $1, 'linux', '1', NOW(), $1, $1, $2, $3, $4::jsonb)`, id, docker, compliance, perms)
	}
	host("docker-on-locked", true, false, `{"allow_docker_socket": false}`)
	host("pending-on-locked", false, false, `{"allow_docker_socket": false, "allow_compliance": false}`)
	host("compliance-on-locked", false, true, `{"allow_compliance": false}`)
	host("unlocked", true, true, `{"allow_docker_socket": true}`)
	exec(`INSERT INTO host_pending_config (host_id, docker_enabled, compliance_enabled, compliance_on_demand_only) VALUES
	      ('pending-on-locked', true, true, true), ('unlocked', true, NULL, NULL)`)
	migrateTo(t, pmmigrate.Open, dbURL, 78)

	type pending struct{ docker, compliance, onDemand, openscap, bench *bool }
	read := func(id string) (pending, bool) {
		var p pending
		err := conn.QueryRow(ctx, `SELECT docker_enabled, compliance_enabled, compliance_on_demand_only, compliance_openscap_enabled, compliance_docker_bench_enabled
		      FROM host_pending_config WHERE host_id = $1`, id).Scan(&p.docker, &p.compliance, &p.onDemand, &p.openscap, &p.bench)
		return p, err == nil
	}
	isFalse := func(b *bool) bool { return b != nil && !*b }
	if p, ok := read("docker-on-locked"); !ok || !isFalse(p.docker) {
		t.Errorf("Docker on where policy.yaml forbids it: %+v %v", p, ok)
	}
	if p, ok := read("pending-on-locked"); !ok || p.docker != nil || p.compliance != nil || p.onDemand == nil {
		t.Errorf("a pending change that turns a locked integration on is cleared, the rest kept: %+v %v", p, ok)
	}
	if p, ok := read("compliance-on-locked"); !ok || !isFalse(p.compliance) || !isFalse(p.openscap) {
		t.Errorf("compliance on where policy.yaml forbids it: %+v %v", p, ok)
	}
	if p, ok := read("unlocked"); !ok || p.docker == nil || !*p.docker {
		t.Errorf("an unlocked host's pending change is untouched: %+v %v", p, ok)
	}
}
