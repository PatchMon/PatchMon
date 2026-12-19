package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	eemigrations "github.com/PatchMon/PatchMon/server-source-code/ee/migrations"
	pmmigrate "github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/golang-migrate/migrate/v4"
	"github.com/jackc/pgx/v5"
)

const (
	lastCoreBeforePolicies = 69
	lastEEBeforePolicies   = 7
)

func scratchDatabase(t *testing.T) (string, *pgx.Conn) {
	t.Helper()
	base := os.Getenv(pgtest.EnvURL)
	if base == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s must be set when CI is set", pgtest.EnvURL)
		}
		t.Skipf("%s not set", pgtest.EnvURL)
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := "patchmon_test_policies_" + hex.EncodeToString(b[:])
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		_ = admin.Close(context.Background())
	})
	u, _ := url.Parse(base)
	u.Path = "/" + name
	dbURL := u.String()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return dbURL, conn
}

func migrateTo(t *testing.T, open func(string) (*migrate.Migrate, error), dbURL string, version uint) {
	t.Helper()
	m, err := open(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Migrate(version); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		t.Fatalf("migrate to %d: %v", version, err)
	}
}

func upAll(t *testing.T, dbURL string) {
	t.Helper()
	for _, open := range []func(string) (*migrate.Migrate, error){pmmigrate.Open, pmmigrate.OpenEE} {
		m, err := open(dbURL)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			_, _ = m.Close()
			t.Fatalf("up: %v", err)
		}
		_, _ = m.Close()
	}
}

func TestPoliciesMigrationCopiesLegacyState(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	migrateTo(t, pmmigrate.OpenEE, dbURL, lastEEBeforePolicies)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	host := func(id string, docker, compliance, onDemand, openscap, bench bool) {
		exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key,
		        docker_enabled, compliance_enabled, compliance_on_demand_only, compliance_openscap_enabled, compliance_docker_bench_enabled)
		      VALUES ($1, $1, 'linux', '1', NOW(), $1, $1, $2, $3, $4, $5, $6)`, id, docker, compliance, onDemand, openscap, bench)
	}
	host("h-plain", false, false, true, true, false)
	host("h-docker", true, true, true, true, false)
	host("h-sched", false, true, false, false, true)
	host("h-cve", false, false, true, true, false)
	exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g1', 'web', NOW())`)

	older := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)
	exec(`INSERT INTO patch_policies (id, name, description, patch_delay_type, delay_minutes, fixed_time_utc, timezone, created_at, updated_at)
	      VALUES ('pp-a', 'Nightly', 'night', 'fixed_time', NULL, '02:30', 'Europe/London', $1, $1),
	             ('pp-b', 'Delayed', NULL, 'delayed', 45, NULL, NULL, $2, $2),
	             ('pp-c', 'Odd', NULL, 'weird', -5, NULL, NULL, $2, $2)`, older, newer)
	exec(`INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at)
	      VALUES ('a1', 'pp-a', 'host_group', 'g1', NOW()), ('a2', 'pp-b', 'host', 'h-plain', NOW())`)
	exec(`INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at) VALUES ('e1', 'pp-a', 'h-docker', NOW())`)
	exec(`INSERT INTO vuln_inventories (host_id, collected_at, inventory) VALUES ('h-cve', NOW(), '{}'::jsonb)`)

	upAll(t, dbURL)

	type sched struct {
		name, trigger, delayType string
		delay                    *int32
		fixed, tz                *string
		priority                 int32
		createdAt                time.Time
	}
	read := func(id string) sched {
		var s sched
		err := conn.QueryRow(ctx, `SELECT name, priority, created_at, settings -> 'schedule' ->> 'trigger', settings -> 'schedule' ->> 'patch_delay_type',
		        (settings -> 'schedule' ->> 'delay_minutes')::INTEGER, settings -> 'schedule' ->> 'fixed_time_utc', settings -> 'schedule' ->> 'timezone'
		    FROM policies WHERE id = $1`, id).
			Scan(&s.name, &s.priority, &s.createdAt, &s.trigger, &s.delayType, &s.delay, &s.fixed, &s.tz)
		if err != nil {
			t.Fatalf("policy %s: %v", id, err)
		}
		return s
	}
	a, b, c := read("pp-a"), read("pp-b"), read("pp-c")
	if a.name != "Nightly" || a.trigger != "manual" || a.delayType != "fixed_time" || a.fixed == nil || *a.fixed != "02:30" || a.tz != nil {
		t.Errorf("pp-a copied as %+v", a)
	}
	if !a.createdAt.Equal(older) {
		t.Errorf("pp-a created_at = %v, want %v", a.createdAt, older)
	}
	if b.delayType != "delayed" || b.delay == nil || *b.delay != 45 {
		t.Errorf("pp-b copied as %+v", b)
	}
	if c.delayType != "immediate" || c.delay != nil {
		t.Errorf("pp-c copied as %+v", c)
	}
	if a.priority >= b.priority {
		t.Errorf("priority order: a=%d b=%d", a.priority, b.priority)
	}

	var assigned int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM policy_assignments
	    WHERE (policy_id, target_type, target_id) IN (('pp-a', 'group', 'g1'), ('pp-b', 'host', 'h-plain'))`).Scan(&assigned); err != nil || assigned != 2 {
		t.Errorf("assignments copied = %d, %v", assigned, err)
	}

	var defaults int
	var defaultVuln *bool
	if err := conn.QueryRow(ctx, `SELECT count(*), bool_or((settings -> 'integrations' -> 'vuln_scanning_enabled')::BOOLEAN) FROM policies WHERE is_default`).Scan(&defaults, &defaultVuln); err != nil {
		t.Fatal(err)
	}
	if defaults != 1 || defaultVuln == nil || *defaultVuln {
		t.Errorf("default policies = %d, vuln = %v", defaults, defaultVuln)
	}
	assertValidSettings(t, conn)

	type override struct {
		trigger, mode     *string
		docker, osc, bnch *bool
		vuln              *bool
	}
	ov := func(id string) override {
		var o override
		if err := conn.QueryRow(ctx, `SELECT settings -> 'schedule' ->> 'trigger', settings -> 'integrations' ->> 'compliance_mode',
		        (settings -> 'integrations' -> 'docker_enabled')::BOOLEAN, (settings -> 'integrations' -> 'openscap_enabled')::BOOLEAN,
		        (settings -> 'integrations' -> 'docker_bench_enabled')::BOOLEAN, (settings -> 'integrations' -> 'vuln_scanning_enabled')::BOOLEAN
		    FROM host_policy_overrides WHERE host_id = $1`, id).Scan(&o.trigger, &o.mode, &o.docker, &o.osc, &o.bnch, &o.vuln); err != nil {
			t.Fatalf("override %s: %v", id, err)
		}
		return o
	}
	str := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	bl := func(p *bool) string {
		if p == nil {
			return "<nil>"
		}
		if *p {
			return "true"
		}
		return "false"
	}
	cases := []struct {
		host, trigger, mode, docker, osc, bench, vuln string
	}{
		{"h-plain", "<nil>", "off", "false", "true", "false", "<nil>"},
		{"h-docker", "<nil>", "on_demand", "true", "true", "false", "<nil>"},
		{"h-sched", "<nil>", "scheduled", "false", "false", "true", "<nil>"},
		{"h-cve", "<nil>", "off", "false", "true", "false", "true"},
	}
	for _, tc := range cases {
		o := ov(tc.host)
		got := []string{str(o.trigger), str(o.mode), bl(o.docker), bl(o.osc), bl(o.bnch), bl(o.vuln)}
		want := []string{tc.trigger, tc.mode, tc.docker, tc.osc, tc.bench, tc.vuln}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s override = %v, want %v", tc.host, got, want)
				break
			}
		}
	}

	var before int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM policies) + (SELECT count(*) FROM policy_assignments) + (SELECT count(*) FROM host_policy_overrides)`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE hosts SET docker_enabled = true, compliance_enabled = true, compliance_on_demand_only = false WHERE id = 'h-plain'`)
	migrateTo(t, pmmigrate.OpenEE, dbURL, lastEEBeforePolicies)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	var exists *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('policies')::text`).Scan(&exists); err != nil || exists != nil {
		t.Fatalf("policies still exists after down: %v %v", exists, err)
	}
	upAll(t, dbURL)
	var after int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM policies) + (SELECT count(*) FROM policy_assignments) + (SELECT count(*) FROM host_policy_overrides)`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("rows after down and up = %d, want %d", after, before)
	}
	if got := ov("h-plain"); bl(got.docker) != "true" || str(got.mode) != "scheduled" {
		t.Errorf("h-plain override after down and up = docker %s mode %s, want the host's current true/scheduled", bl(got.docker), str(got.mode))
	}
	if got := ov("h-cve"); got.vuln == nil || !*got.vuln {
		t.Errorf("h-cve vuln after re-up = %v", got.vuln)
	}
}

func TestPoliciesCopyIsIdempotent(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	if _, err := conn.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h1', 'h1', 'linux', '1', NOW(), 'h1', 'h1');
	    INSERT INTO host_groups (id, name, updated_at) VALUES ('g1', 'web', NOW());
	    INSERT INTO patch_policies (id, name, patch_delay_type, updated_at) VALUES ('pp', 'P', 'immediate', NOW());
	    INSERT INTO patch_policy_assignments (id, patch_policy_id, target_type, target_id, updated_at) VALUES ('a', 'pp', 'host_group', 'g1', NOW());
	    INSERT INTO patch_policy_exclusions (id, patch_policy_id, host_id, updated_at) VALUES ('e', 'pp', 'h1', NOW());`); err != nil {
		t.Fatal(err)
	}
	upAll(t, dbURL)
	body, err := os.ReadFile("migrations/000071_v2-1-55_policies_copy.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM policies) + (SELECT count(*) FROM policy_assignments)
		    + (SELECT count(*) FROM host_policy_overrides)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	first := count()
	if _, err := conn.Exec(ctx, string(body)); err != nil {
		t.Fatalf("re-run copy: %v", err)
	}
	if again := count(); again != first {
		t.Errorf("re-running the copy changed row counts from %d to %d", first, again)
	}
}

func TestOneDefaultPolicy(t *testing.T) {
	d := pgtest.Open(t)
	_, err := d.Exec(context.Background(), `INSERT INTO policies (id, name, is_default) VALUES ('second-default', 'Second', true)`)
	if err == nil {
		t.Fatal("a second default policy was accepted")
	}
}

func TestEEUpAloneBeforeCorePoliciesIsClean(t *testing.T) {
	dbURL, _ := scratchDatabase(t)
	migrateTo(t, pmmigrate.Open, dbURL, lastCoreBeforePolicies)
	m, err := pmmigrate.OpenEE(dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil {
		t.Fatalf("ee up with core at %d: %v", lastCoreBeforePolicies, err)
	}
	if v, dirty, err := m.Version(); err != nil || dirty || v != latestEEVersion(t) {
		t.Fatalf("ee version %d dirty %v err %v", v, dirty, err)
	}
}

func latestEEVersion(t *testing.T) uint {
	t.Helper()
	entries, err := fs.ReadDir(eemigrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var latest uint
	for _, e := range entries {
		head, _, ok := strings.Cut(e.Name(), "_")
		if !ok || !strings.HasSuffix(e.Name(), ".up.sql") {
			continue
		}
		n, err := strconv.ParseUint(head, 10, 32)
		if err != nil {
			t.Fatalf("migration %s: %v", e.Name(), err)
		}
		latest = max(latest, uint(n))
	}
	if latest <= lastEEBeforePolicies {
		t.Fatalf("latest EE migration %d is not past %d", latest, lastEEBeforePolicies)
	}
	return latest
}

func assertValidSettings(t *testing.T, conn *pgx.Conn) {
	t.Helper()
	rows, err := conn.Query(context.Background(), `SELECT 'policy ' || id, settings FROM policies UNION ALL SELECT 'override ' || host_id, settings FROM host_policy_overrides`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var name string
		var raw []byte
		if err := rows.Scan(&name, &raw); err != nil {
			t.Fatal(err)
		}
		n++
		if _, err := policy.ParseForWrite(raw); err != nil {
			t.Errorf("%s has settings the API would refuse: %v (%s)", name, err, raw)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no settings documents to check")
	}
}

func TestPolicyPermissionMigration(t *testing.T) {
	dbURL, conn := scratchDatabase(t)
	ctx := context.Background()
	migrateTo(t, pmmigrate.Open, dbURL, 71)
	for _, sql := range []string{
		`INSERT INTO role_permissions (id, role, can_manage_patching, updated_at) VALUES ('r1', 'patchers', true, NOW()), ('r2', 'viewers', false, NOW())`,
		`INSERT INTO policies (id, name, priority) VALUES ('p1', 'P', 10)`,
		`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p1', 'host', 'gone-host'), ('p1', 'group', 'gone-group')`,
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	upAll(t, dbURL)
	var patchers, viewers bool
	if err := conn.QueryRow(ctx, `SELECT (SELECT can_manage_policies FROM role_permissions WHERE role = 'patchers'), (SELECT can_manage_policies FROM role_permissions WHERE role = 'viewers')`).Scan(&patchers, &viewers); err != nil {
		t.Fatal(err)
	}
	if !patchers || viewers {
		t.Errorf("can_manage_policies: patchers=%v viewers=%v, want true/false", patchers, viewers)
	}
	var orphans int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM policy_assignments WHERE policy_id = 'p1'`).Scan(&orphans); err != nil || orphans != 0 {
		t.Errorf("orphaned assignments left: %d %v", orphans, err)
	}
	migrateTo(t, pmmigrate.Open, dbURL, 72)
	var leases *string
	if err := conn.QueryRow(ctx, `SELECT to_regclass('policy_scheduler_leases')::text`).Scan(&leases); err != nil || leases != nil {
		t.Errorf("down of 000073 left the scheduler tables: %v %v", leases, err)
	}
	var rebootsCol *string
	if err := conn.QueryRow(ctx, `SELECT column_name::text FROM information_schema.columns WHERE table_name = 'settings' AND column_name = 'reboots_enabled'`).Scan(&rebootsCol); err == nil {
		t.Errorf("down of 000074 left settings.reboots_enabled")
	}
	migrateTo(t, pmmigrate.Open, dbURL, 71)
	var col *string
	if err := conn.QueryRow(ctx, `SELECT column_name::text FROM information_schema.columns WHERE table_name = 'role_permissions' AND column_name = 'can_manage_policies'`).Scan(&col); err == nil {
		t.Errorf("down left can_manage_policies")
	}
	upAll(t, dbURL)
}
