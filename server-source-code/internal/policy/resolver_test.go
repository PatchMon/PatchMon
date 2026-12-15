package policy_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t   *testing.T
	d   *database.DB
	r   *policy.Resolver
	ctx context.Context
}

func newFixture(t *testing.T) *fixture {
	d := pgtest.OpenEmpty(t)
	return &fixture{t: t, d: d, r: policy.NewResolver(store.NewPoliciesStore(d)), ctx: context.Background()}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) host(id string, perms string) {
	f.t.Helper()
	var p any
	if perms != "" {
		p = perms
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, agent_permissions)
	        VALUES ($1, $1, 'linux', '1', NOW(), $1, $1, $2::jsonb)`, id, p)
}

func (f *fixture) group(id string, hosts ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1 || '-name', NOW())`, id)
	for _, h := range hosts {
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1 || '-' || $2, $1, $2)`, h, id)
	}
}

type pol struct {
	id, trigger, reboot string
	priority            int
	created             time.Time
	docker, vuln        *bool
}

func (f *fixture) policy(p pol) {
	f.t.Helper()
	if p.created.IsZero() {
		p.created = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	s := policy.Settings{
		Schedule:     &policy.ScheduleDoc{Trigger: &p.trigger},
		Reboot:       &policy.RebootDoc{RebootPolicy: &p.reboot},
		Integrations: &policy.IntegrationsDoc{DockerEnabled: p.docker, VulnScanningEnabled: p.vuln},
	}
	raw, err := s.Marshal()
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := policy.ParseForWrite(raw); err != nil {
		f.t.Fatalf("fixture %s: %v", p.id, err)
	}
	f.exec(`INSERT INTO policies (id, name, priority, created_at, settings) VALUES ($1, $1 || '-name', $2, $3, $4)`, p.id, p.priority, p.created, raw)
}

func (f *fixture) assign(policyID, targetType, targetID string) {
	f.t.Helper()
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, $2, $3)`, policyID, targetType, targetID)
}

func (f *fixture) resolve(hostID string) *policy.Effective {
	f.t.Helper()
	e, err := f.r.ForHost(f.ctx, hostID)
	if err != nil {
		f.t.Fatalf("ForHost(%s): %v", hostID, err)
	}
	return e
}

func ptr[T any](v T) *T { return &v }

func boolStr(b *bool) string {
	switch {
	case b == nil:
		return "nil"
	case *b:
		return "true"
	}
	return "false"
}

func TestDefaultPolicyAppliesWhenNothingElseDoes(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	e := f.resolve("h1")
	if e.Schedule.Trigger != "manual" || e.Reboot.RebootPolicy != "never" {
		t.Errorf("schedule/reboot = %+v / %+v", e.Schedule, e.Reboot)
	}
	if e.Integrations.VulnScanningEnabled == nil || *e.Integrations.VulnScanningEnabled {
		t.Errorf("vuln = %s, want false", boolStr(e.Integrations.VulnScanningEnabled))
	}
	if e.Integrations.DockerEnabled != nil {
		t.Errorf("docker = %s, want nil (leave as is)", boolStr(e.Integrations.DockerEnabled))
	}
	src := e.Sources["integrations.vuln_scanning_enabled"]
	if src.Kind != policy.SourceDefault || src.PolicyID != "policy-default" {
		t.Errorf("vuln source = %+v", src)
	}
}

func TestPrecedenceHostOverGroupOverDefault(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.group("g1", "h1", "h2")
	f.policy(pol{id: "pg", trigger: "recurring", reboot: "if_required", priority: 10, docker: ptr(true)})
	f.assign("pg", "group", "g1")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '{"version":1,"schedule":{"trigger":"on_available"}}')`)

	e := f.resolve("h2")
	if e.Schedule.Trigger != "recurring" || e.Reboot.RebootPolicy != "if_required" || boolStr(e.Integrations.DockerEnabled) != "true" {
		t.Errorf("h2 effective = %+v %+v docker=%s", e.Schedule, e.Reboot, boolStr(e.Integrations.DockerEnabled))
	}
	want := policy.Source{Kind: policy.SourceGroup, PolicyID: "pg", PolicyName: "pg-name", GroupID: "g1", GroupName: "g1-name"}
	if got := e.Sources["schedule.trigger"]; got != want {
		t.Errorf("h2 trigger source = %+v, want %+v", got, want)
	}
	if got := e.Sources["integrations.vuln_scanning_enabled"]; got.Kind != policy.SourceDefault || boolStr(e.Integrations.VulnScanningEnabled) != "false" {
		t.Errorf("unset group integration should inherit the default: %+v %s", got, boolStr(e.Integrations.VulnScanningEnabled))
	}

	e = f.resolve("h1")
	if e.Schedule.Trigger != "on_available" {
		t.Errorf("h1 trigger = %s, want the override", e.Schedule.Trigger)
	}
	if got := e.Sources["schedule.trigger"]; got != (policy.Source{Kind: policy.SourceHost}) {
		t.Errorf("h1 trigger source = %+v", got)
	}
	if e.Reboot.RebootPolicy != "if_required" || e.Sources["reboot.reboot_policy"].Kind != policy.SourceGroup {
		t.Errorf("h1 fields without an override should still come from the group: %s %+v", e.Reboot.RebootPolicy, e.Sources["reboot.reboot_policy"])
	}
}

func TestLowestPriorityWinsWholeWithoutMerging(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.group("g1", "h1")
	f.group("g2", "h1")
	f.policy(pol{id: "p-loose", trigger: "recurring", reboot: "always", priority: 20, docker: ptr(true)})
	f.policy(pol{id: "p-strict", trigger: "on_available", reboot: "never", priority: 10})
	f.assign("p-loose", "group", "g1")
	f.assign("p-strict", "group", "g2")

	e := f.resolve("h1")
	if e.Schedule.Trigger != "on_available" || e.Reboot.RebootPolicy != "never" {
		t.Errorf("winner fields = %s/%s, want on_available/never", e.Schedule.Trigger, e.Reboot.RebootPolicy)
	}
	if e.Integrations.DockerEnabled != nil {
		t.Errorf("docker = %s: the losing policy's value leaked in", boolStr(e.Integrations.DockerEnabled))
	}
	if src := e.Sources["schedule.trigger"]; src.PolicyID != "p-strict" || src.GroupID != "g2" {
		t.Errorf("trigger source = %+v", src)
	}
}

func TestPriorityTieGoesToOldest(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.group("g1", "h1")
	f.group("g2", "h1")
	base := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	f.policy(pol{id: "p-new", trigger: "recurring", reboot: "never", priority: 10, created: base.Add(time.Hour)})
	f.policy(pol{id: "p-old", trigger: "on_available_delay", reboot: "never", priority: 10, created: base})
	f.assign("p-new", "group", "g1")
	f.assign("p-old", "group", "g2")

	if e := f.resolve("h1"); e.Schedule.Trigger != "on_available_delay" || e.Sources["schedule.trigger"].PolicyID != "p-old" {
		t.Errorf("tie went to %+v (%s)", e.Sources["schedule.trigger"], e.Schedule.Trigger)
	}
}

func TestDirectHostAssignmentBeatsGroups(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.group("g1", "h1")
	f.policy(pol{id: "p-group", trigger: "recurring", reboot: "never", priority: 1})
	f.policy(pol{id: "p-host", trigger: "on_available", reboot: "never", priority: 50})
	f.assign("p-group", "group", "g1")
	f.assign("p-host", "host", "h1")

	e := f.resolve("h1")
	want := policy.Source{Kind: policy.SourceHost, PolicyID: "p-host", PolicyName: "p-host-name"}
	if e.Schedule.Trigger != "on_available" || e.Sources["schedule.trigger"] != want {
		t.Errorf("trigger = %s from %+v", e.Schedule.Trigger, e.Sources["schedule.trigger"])
	}
}

func TestHostLockOverridesPolicyAndOverride(t *testing.T) {
	f := newFixture(t)
	f.host("h1", `{"mode":"full","allow_reboot":false,"allow_package_cleanup":true,"allow_docker_socket":false,"allow_vuln_inventory":false,"allow_compliance":false}`)
	f.group("g1", "h1")
	f.policy(pol{id: "pg", trigger: "manual", reboot: "always", priority: 10, docker: ptr(true), vuln: ptr(true)})
	f.assign("pg", "group", "g1")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1',
	        '{"version":1,"integrations":{"docker_enabled":true,"vuln_scanning_enabled":true,"compliance_mode":"scheduled","openscap_enabled":true},"run_options":{"autoremove":true}}')`)

	e := f.resolve("h1")
	lock := policy.Source{Kind: policy.SourceHostLock}
	for key, got := range map[string]string{
		"integrations.docker_enabled":        boolStr(e.Integrations.DockerEnabled),
		"integrations.vuln_scanning_enabled": boolStr(e.Integrations.VulnScanningEnabled),
		"integrations.openscap_enabled":      boolStr(e.Integrations.OpenSCAPEnabled),
		"integrations.docker_bench_enabled":  boolStr(e.Integrations.DockerBenchEnabled),
	} {
		if got != "false" || e.Sources[key] != lock {
			t.Errorf("%s = %s from %+v, want false from host_lock", key, got, e.Sources[key])
		}
	}
	if e.Integrations.ComplianceMode == nil || *e.Integrations.ComplianceMode != "off" || e.Sources["integrations.compliance_mode"] != lock {
		t.Errorf("compliance_mode not locked off: %v %+v", e.Integrations.ComplianceMode, e.Sources["integrations.compliance_mode"])
	}
	if e.Reboot.RebootPolicy != "never" || e.Sources["reboot.reboot_policy"] != lock {
		t.Errorf("reboot = %s from %+v", e.Reboot.RebootPolicy, e.Sources["reboot.reboot_policy"])
	}
	if !e.RunOptions.Autoremove || e.Sources["run_options.autoremove"].Kind != policy.SourceHost {
		t.Errorf("allow_package_cleanup is true, so the override should stand: %v %+v", e.RunOptions.Autoremove, e.Sources["run_options.autoremove"])
	}
	if allowed, ok := e.HostLocks["allow_reboot"]; !ok || allowed {
		t.Errorf("HostLocks = %v", e.HostLocks)
	}
	if _, ok := e.HostLocks["mode"]; ok {
		t.Errorf("HostLocks should only carry allow_* keys: %v", e.HostLocks)
	}

	on, err := f.r.VulnScanningEnabled(f.ctx, "h1")
	if err != nil || on {
		t.Errorf("gate = %v, %v; want false, nil under the host lock", on, err)
	}
}

func TestForHostUnknownHost(t *testing.T) {
	f := newFixture(t)
	if _, err := f.r.ForHost(f.ctx, "missing"); !errors.Is(err, policy.ErrHostNotFound) {
		t.Fatalf("err = %v, want ErrHostNotFound", err)
	}
}

func TestVulnScanGateMatchesResolver(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"h-default", "h-override-on", "h-override-off", "h-group-on", "h-direct-on", "h-locked"} {
		perms := ""
		if h == "h-locked" {
			perms = `{"mode":"full","allow_vuln_inventory":false}`
		}
		f.host(h, perms)
	}
	f.host("h-allowed", `{"mode":"full","allow_vuln_inventory":true}`)
	f.group("g-on", "h-group-on", "h-override-off", "h-locked", "h-allowed")
	f.policy(pol{id: "p-on", trigger: "manual", reboot: "never", priority: 10, vuln: ptr(true)})
	f.policy(pol{id: "p-direct", trigger: "manual", reboot: "never", priority: 99, vuln: ptr(true)})
	f.assign("p-on", "group", "g-on")
	f.assign("p-direct", "host", "h-direct-on")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES
	        ('h-override-on', '{"version":1,"integrations":{"vuln_scanning_enabled":true}}'),
	        ('h-override-off', '{"version":1,"integrations":{"vuln_scanning_enabled":false}}')`)

	want := map[string]bool{
		"h-default": false, "h-override-on": true, "h-override-off": false, "h-group-on": true,
		"h-direct-on": true, "h-locked": false, "h-allowed": true, "no-such-host": false,
	}
	ids := make([]string, 0, len(want))
	for id := range want {
		ids = append(ids, id)
	}
	got, err := f.r.VulnScanningEnabledFor(f.ctx, append(ids, "h-group-on"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("batch returned %d hosts, want %d: %v", len(got), len(want), got)
	}
	for id, w := range want {
		if v, ok := got[id]; !ok || v != w {
			t.Errorf("batch[%s] = %v (present %v), want %v", id, v, ok, w)
		}
		single, err := f.r.VulnScanningEnabled(f.ctx, id)
		if err != nil || single != w {
			t.Errorf("single(%s) = %v, %v; want %v", id, single, err, w)
		}
		if id == "no-such-host" {
			continue
		}
		e := f.resolve(id)
		if r := e.Integrations.VulnScanningEnabled != nil && *e.Integrations.VulnScanningEnabled; r != w {
			t.Errorf("resolver(%s) = %v, gate = %v", id, r, w)
		}
	}

	empty, err := f.r.VulnScanningEnabledFor(f.ctx, nil)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Errorf("empty batch = %v, %v", empty, err)
	}
}

func TestVulnScanGateFailsClosedOnDBError(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '{"version":1,"integrations":{"vuln_scanning_enabled":true}}')`)
	ctx, cancel := context.WithCancel(f.ctx)
	cancel()
	on, err := f.r.VulnScanningEnabled(ctx, "h1")
	if err == nil || on {
		t.Errorf("single on a failed query = %v, %v; want false and an error", on, err)
	}
	m, err := f.r.VulnScanningEnabledFor(ctx, []string{"h1"})
	if err == nil || m != nil {
		t.Errorf("batch on a failed query = %v, %v; want nil and an error", m, err)
	}
}

type failingStore struct{ policy.Store }

func (failingStore) VulnScanningEnabledFor(context.Context, []string) (map[string]bool, error) {
	return map[string]bool{"h1": true}, errors.New("boom")
}

func (failingStore) HostAgentPermissions(context.Context, string) ([]byte, bool, error) {
	return nil, false, errors.New("boom")
}

func TestVulnScanGateNeverReturnsTrueWithAnError(t *testing.T) {
	r := policy.NewResolver(failingStore{})
	if on, err := r.VulnScanningEnabled(context.Background(), "h1"); err == nil || on {
		t.Errorf("single = %v, %v", on, err)
	}
	if m, err := r.VulnScanningEnabledFor(context.Background(), []string{"h1"}); err == nil || m != nil {
		t.Errorf("batch = %v, %v", m, err)
	}
	if e, err := r.ForHost(context.Background(), "h1"); err == nil || e != nil {
		t.Errorf("ForHost = %v, %v", e, err)
	}
}

func TestResolverReadsAFutureVersionDocument(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.group("g1", "h1")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p-next', 'Next', 10,
	        '{"version":2,"schedule":{"trigger":"recurring","jitter_minutes":5},"agent":{"update_interval":60}}')`)
	f.assign("p-next", "group", "g1")
	e := f.resolve("h1")
	if e.Schedule.Trigger != "recurring" || e.Sources["schedule.trigger"].PolicyID != "p-next" {
		t.Errorf("trigger = %s from %+v", e.Schedule.Trigger, e.Sources["schedule.trigger"])
	}
	if e.Reboot.RebootPolicy != "never" || e.Sources["reboot.reboot_policy"].Kind != policy.SourceDefault {
		t.Errorf("a section the newer document leaves out inherits the default: %s %+v", e.Reboot.RebootPolicy, e.Sources["reboot.reboot_policy"])
	}
}

func TestSettingsRejectANonBooleanVulnScanningValue(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	for _, sql := range []string{
		`INSERT INTO policies (id, name, settings) VALUES ('p-bad', 'Bad', '{"version":1,"integrations":{"vuln_scanning_enabled":"yes"}}')`,
		`INSERT INTO policies (id, name, settings) VALUES ('p-null', 'Null', '{"version":1,"integrations":{"vuln_scanning_enabled":null}}')`,
		`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '{"version":1,"integrations":{"vuln_scanning_enabled":1}}')`,
		`INSERT INTO policies (id, name, settings) VALUES ('p-arr', 'Array', '[]')`,
	} {
		if _, err := f.d.Exec(f.ctx, sql); err == nil {
			t.Errorf("accepted: %s", sql)
		}
	}
}

func TestApproverMustDifferForMatchesForHost(t *testing.T) {
	f := newFixture(t)
	setApproval := func(table, where string, on bool, args ...any) {
		t.Helper()
		v := "false"
		if on {
			v = "true"
		}
		f.exec(`UPDATE `+table+` SET settings = settings || jsonb_build_object('approval', jsonb_build_object('approver_must_differ', `+v+`::boolean)) WHERE `+where, args...)
	}
	for _, h := range []string{"plain", "grouped", "direct", "overridden", "both"} {
		f.host(h, "")
	}
	f.group("g1", "grouped", "both")
	f.policy(pol{id: "strict", trigger: "manual", reboot: "never", priority: 10})
	f.policy(pol{id: "loose", trigger: "manual", reboot: "never", priority: 20})
	setApproval("policies", "id = $1", true, "strict")
	setApproval("policies", "id = $1", false, "loose")
	f.assign("strict", "group", "g1")
	f.assign("loose", "host", "direct")
	f.assign("loose", "host", "both")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('overridden', '{"approval":{"approver_must_differ":true}}')`)
	ids := []string{"plain", "grouped", "direct", "overridden", "both", "missing"}

	for _, defaultOn := range []bool{false, true} {
		setApproval("policies", "is_default", defaultOn)
		got, err := f.r.ApproverMustDifferFor(f.ctx, ids)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := got["missing"]; ok || len(got) != 5 {
			t.Fatalf("default %v: %v", defaultOn, got)
		}
		for _, h := range ids[:5] {
			if want := f.resolve(h).Approval.ApproverMustDiffer; got[h] != want {
				t.Errorf("default %v, host %s: batch %v, ForHost %v", defaultOn, h, got[h], want)
			}
		}
	}
	if got, err := f.r.ApproverMustDifferFor(f.ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no hosts: %v %v", got, err)
	}

	f.host("broken", "")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('broken', '{"approval":{"approver_must_differ":"yes"}}')`)
	if _, err := f.r.ForHost(f.ctx, "broken"); err == nil {
		t.Fatal("the fixture override should not parse")
	}
	got, err := f.r.ApproverMustDifferFor(f.ctx, []string{"plain", "broken"})
	if _, ok := got["broken"]; err != nil || ok || len(got) != 1 {
		t.Fatalf("one unreadable override fails only its host: %v %v", got, err)
	}
}
