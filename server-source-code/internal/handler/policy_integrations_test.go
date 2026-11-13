package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func pendingOf(t *testing.T, ctx context.Context, d *database.DB, hostID string) map[string]any {
	t.Helper()
	var raw []byte
	err := d.RawQueryRow(ctx, `SELECT jsonb_strip_nulls(jsonb_build_object('docker', docker_enabled, 'compliance', compliance_enabled,
		'on_demand', compliance_on_demand_only, 'openscap', compliance_openscap_enabled, 'docker_bench', compliance_docker_bench_enabled))
		FROM host_pending_config WHERE host_id = $1`, hostID).Scan(&raw)
	if err != nil {
		return nil
	}
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	return m
}

func (f *policiesFixture) pending(hostID string) map[string]any {
	f.t.Helper()
	return pendingOf(f.t, f.ctx, f.d, hostID)
}

func (f *policiesFixture) update(id, body string) {
	f.t.Helper()
	if rec := f.do(f.h.Update, http.MethodPut, "/", body, "policyId", id); rec.Code != http.StatusOK {
		f.t.Fatalf("update %s: %d %s", body, rec.Code, rec.Body.String())
	}
}

func TestPolicyChangesWritePendingConfigOnlyForChangedHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	p := f.create(`{"name":"Docker","settings":{"version":1,"integrations":{"docker_enabled":true}}}`)
	if rec := f.assign(p.ID, "host", "h1"); rec.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.pending("h1"); got["docker"] != true {
		t.Fatalf("h1 pending %v", got)
	}
	if got := f.pending("h2"); got != nil {
		t.Errorf("h2 is not under the policy: %v", got)
	}
	f.exec(`UPDATE hosts SET docker_enabled = true WHERE id = 'h1'`)
	f.exec(`DELETE FROM host_pending_config`)
	f.update(p.ID, `{"name":"Docker renamed","settings":{"version":1,"integrations":{"docker_enabled":true}}}`)
	if got := f.pending("h1"); got != nil {
		t.Errorf("a change that leaves the integrations as they were wrote %v", got)
	}
	f.update(p.ID, `{"name":"Docker renamed","settings":{"version":1,"integrations":{"docker_enabled":false}}}`)
	if got := f.pending("h1"); got["docker"] != false {
		t.Errorf("turning Docker off: %v", got)
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE host_id <> 'h1'`); n != 0 {
		t.Errorf("pending config for %d other hosts", n)
	}
}

func TestAHostLockIsWrittenAsOff(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("on")
	f.host("off")
	f.exec(`UPDATE hosts SET agent_permissions = '{"allow_docker_socket": false}', docker_enabled = (id = 'on')`)
	p := f.create(`{"name":"All on","settings":{"version":1,"integrations":{"docker_enabled":true,"compliance_mode":"scheduled"}}}`)
	f.assign(p.ID, "host", "on")
	f.assign(p.ID, "host", "off")
	if got := f.pending("on"); got["docker"] != false || got["compliance"] != true {
		t.Errorf("a host whose policy.yaml forbids Docker must be asked to turn it off: %v", got)
	}
	if got := f.pending("off"); got["docker"] != nil {
		t.Errorf("Docker is already off where policy.yaml forbids it: %v", got)
	}
}

func TestAReorderThatChangesTheWinnerWritesPendingConfig(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h")
	f.group("g", "h")
	a := f.create(`{"name":"A","priority":1,"settings":{"version":1,"integrations":{"docker_enabled":true}}}`)
	b := f.create(`{"name":"B","priority":2,"settings":{"version":1,"integrations":{"docker_enabled":false}}}`)
	f.assign(a.ID, "group", "g")
	f.assign(b.ID, "group", "g")
	if got := f.pending("h"); got["docker"] != true {
		t.Fatalf("A wins: %v", got)
	}
	f.exec(`UPDATE hosts SET docker_enabled = true`)
	f.exec(`DELETE FROM host_pending_config`)
	if rec := f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+b.ID+`","`+a.ID+`"]}`); rec.Code != http.StatusOK {
		t.Fatalf("reorder: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.pending("h"); got["docker"] != false {
		t.Errorf("B wins after the reorder: %v", got)
	}
}

func TestTurningCVEScanningOnStampsTheHost(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	p := f.create(`{"name":"Scan","settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`)
	f.assign(p.ID, "host", "h1")
	f.update(p.ID, `{"name":"Scan","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	if n := f.count(`SELECT count(*) FROM hosts WHERE id = 'h1' AND vuln_scan_enabled_at IS NOT NULL`); n != 1 {
		t.Error("h1's scanning was turned on but the host was not stamped")
	}
	if n := f.count(`SELECT count(*) FROM hosts WHERE id = 'h2' AND vuln_scan_enabled_at IS NOT NULL`); n != 0 {
		t.Error("h2 was stamped")
	}
}

func TestPerHostIntegrationRoutesWriteTheHostOverride(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h")
	f.host("locked")
	f.exec(`UPDATE hosts SET agent_permissions = '{"allow_docker_socket": false}' WHERE id = 'locked'`)
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, store.NewPendingConfigStore(f.d), f.d, nil).
		WithPolicies(store.NewPoliciesStore(f.d)).WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	call := func(fn http.HandlerFunc, host, integration, body string) string {
		t.Helper()
		rec := f.do(fn, http.MethodPost, "/", body, "hostId", host, "integrationName", integration)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", host, body, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	override := func(host string) policy.IntegrationsDoc {
		t.Helper()
		var raw []byte
		if err := f.d.RawQueryRow(f.ctx, `SELECT settings FROM host_policy_overrides WHERE host_id = $1`, host).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		s, err := policy.Parse(raw)
		if err != nil || s.Integrations == nil {
			t.Fatalf("override %s: %v", raw, err)
		}
		return *s.Integrations
	}
	if body := call(hh.ToggleIntegration, "h", "docker", `{"enabled":true}`); !strings.Contains(body, "(pending apply)") || !strings.Contains(body, `"enabled":true`) {
		t.Errorf("toggle response: %s", body)
	}
	if o := override("h"); o.DockerEnabled == nil || !*o.DockerEnabled {
		t.Errorf("override after the toggle: %+v", o)
	}
	if got := f.pending("h"); got["docker"] != true {
		t.Errorf("pending after the toggle: %v", got)
	}
	call(hh.SetComplianceMode, "h", "", `{"mode":"on-demand"}`)
	call(hh.SetComplianceScanners, "h", "", `{"docker_bench_enabled":true}`)
	o := override("h")
	if o.ComplianceMode == nil || *o.ComplianceMode != "on_demand" || o.DockerBenchEnabled == nil || !*o.DockerBenchEnabled || o.DockerEnabled == nil {
		t.Errorf("override keeps every setting: %+v", o)
	}
	if got := f.pending("h"); got["compliance"] != true || got["docker_bench"] != true || got["docker"] != true {
		t.Errorf("pending after the compliance routes: %v", got)
	}
	if body := call(hh.ToggleIntegration, "locked", "docker", `{"enabled":true}`); !strings.Contains(body, `"blocked_by_policy":true`) || !strings.Contains(body, "allow_docker_socket") {
		t.Errorf("toggle on a locked host: %s", body)
	}
	if got := f.pending("locked"); got["docker"] == true {
		t.Errorf("a toggle must never ask for what policy.yaml forbids: %v", got)
	}
}

func TestIntegrationWritesLandInTheRequestsContext(t *testing.T) {
	d1, d2 := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	res := &hostctx.DBResolver{Default: d1}
	ps := store.NewPoliciesStore(res)
	h := NewPoliciesHandler(ps, policy.NewResolver(ps), store.NewAuditLogsStore(res)).WithPermissions(store.NewPermissionsStore(res))
	f := &policiesFixture{t: t, d: d2, h: h,
		ctx: hostctx.WithDB(context.WithValue(context.WithValue(context.Background(), middleware.UserIDKey, ""), middleware.UserRoleKey, "superadmin"), d2)}
	f.host("h")
	if _, err := d1.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h', 'h', 'linux', '1', NOW(), 'h', 'h')`); err != nil {
		t.Fatal(err)
	}
	p := f.create(`{"name":"Docker","settings":{"version":1,"integrations":{"docker_enabled":true}}}`)
	f.assign(p.ID, "host", "h")
	if got := pendingOf(t, context.Background(), d2, "h"); got["docker"] != true {
		t.Errorf("the request's context: %v", got)
	}
	if got := pendingOf(t, context.Background(), d1, "h"); got != nil {
		t.Errorf("the default context got %v", got)
	}
}

func perHostHandler(f *policiesFixture) *HostsHandler {
	return NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, store.NewPendingConfigStore(f.d), f.d, nil).
		WithPolicies(store.NewPoliciesStore(f.d)).WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
}

func TestConcurrentPerHostTogglesKeepEveryChange(t *testing.T) {
	f := newPoliciesFixture(t)
	hh := perHostHandler(f)
	for i := range 10 {
		id := fmt.Sprint("h", i)
		f.host(id)
		var wg sync.WaitGroup
		wg.Go(func() {
			f.do(hh.ToggleIntegration, http.MethodPost, "/", `{"enabled":true}`, "hostId", id, "integrationName", "docker")
		})
		wg.Go(func() {
			f.do(hh.SetComplianceScanners, http.MethodPost, "/", `{"docker_bench_enabled":true}`, "hostId", id)
		})
		wg.Wait()
		var raw []byte
		if err := f.d.RawQueryRow(f.ctx, `SELECT settings FROM host_policy_overrides WHERE host_id = $1`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		o, err := policy.Parse(raw)
		if err != nil || o.Integrations == nil || o.Integrations.DockerEnabled == nil || !*o.Integrations.DockerEnabled ||
			o.Integrations.DockerBenchEnabled == nil || !*o.Integrations.DockerBenchEnabled {
			t.Fatalf("round %d lost a change: %s", i, raw)
		}
	}
}

func TestEveryWriteThatChangesIntegrationsNeedsManageHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("g", "h2")
	if err := store.NewPermissionsStore(f.d).UpsertRole(f.ctx, &models.RolePermission{ID: "r-pol", Role: "pol_only", CanViewHosts: true, CanManagePolicies: true}); err != nil {
		t.Fatal(err)
	}
	docker := f.create(`{"name":"Docker","settings":{"version":1,"integrations":{"docker_enabled":true}}}`)
	plain := f.create(`{"name":"Plain","settings":{"version":1}}`)
	as := func(fn http.HandlerFunc, body string, params ...string) int {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, "pol_only")
		defer func() { f.ctx = saved }()
		return f.do(fn, http.MethodPost, "/", body, params...).Code
	}
	if code := as(f.h.AddAssignment, `{"target_type":"host","target_id":"h1"}`, "policyId", docker.ID); code != http.StatusForbidden {
		t.Errorf("an assignment that turns Docker on: %d", code)
	}
	if code := as(f.h.AddAssignment, `{"target_type":"host","target_id":"h1"}`, "policyId", plain.ID); code != http.StatusCreated {
		t.Errorf("an assignment that changes no integration: %d", code)
	}
	f.assign(docker.ID, "group", "g")
	if code := as(f.h.Delete, "", "policyId", docker.ID); code != http.StatusForbidden {
		t.Errorf("deleting the policy that gives h2 Docker: %d", code)
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE host_id = 'h1'`); n != 0 {
		t.Errorf("a refused write queued pending config: %d", n)
	}
}

func TestAPolicyYAMLChangeQueuesTheIntegrationsItCallsFor(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h")
	f.exec(`UPDATE hosts SET docker_enabled = true`)
	scans := &fakeScanQueue{f: f}
	flips := NewVulnScanFlips(f.h.resolver)
	flips.SetQueue(scans)
	flips.UseStore(store.NewPoliciesStore(f.d))
	ih := (&InstallHandler{}).WithVulnScanFlips(flips)
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(f.ctx)
	before := []byte(`{"allow_docker_socket": true, "allow_vuln_inventory": false}`)
	after := []byte(`{"allow_docker_socket": false, "allow_vuln_inventory": false}`)
	f.exec(`UPDATE hosts SET agent_permissions = $1`, after)
	ih.permissionsChanged(req, "h", "h", before, after)
	if got := f.pending("h"); got["docker"] != false {
		t.Errorf("a new lock must queue Docker off: %v", got)
	}
	p := f.create(`{"name":"Scan","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	f.assign(p.ID, "host", "h")
	if n := f.count(`SELECT count(*) FROM hosts WHERE vuln_scan_enabled_at IS NOT NULL`); n != 0 {
		t.Fatal("scanning is still forbidden by policy.yaml")
	}
	lifted := []byte(`{"allow_docker_socket": false, "allow_vuln_inventory": true}`)
	f.exec(`UPDATE hosts SET agent_permissions = $1`, lifted)
	ih.permissionsChanged(req, "h", "h", after, lifted)
	if n := f.count(`SELECT count(*) FROM hosts WHERE vuln_scan_enabled_at IS NOT NULL`); n != 1 {
		t.Error("lifting the lock must stamp the host")
	}
	if len(scans.tasks) != 1 || scans.tasks[0].HostIDs[0] != "h" {
		t.Errorf("lifting the lock must start a scan: %+v", scans.tasks)
	}
	ih.permissionsChanged(req, "h", "h", lifted, lifted)
	if len(scans.tasks) != 1 {
		t.Error("an unchanged policy.yaml must do nothing")
	}
}

func TestADefaultPolicyEditAtFiveThousandHosts(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test")
	}
	f := newPoliciesFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
	        SELECT 'h' || i, 'h' || i, 'linux', '1', NOW(), 'h' || i, 'h' || i FROM generate_series(1, 5000) i`)
	start := time.Now()
	rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":{"docker_enabled":true,"vuln_scanning_enabled":true}}}`, "policyId", "policy-default")
	took := time.Since(start)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if n := f.count(`SELECT count(*) FROM host_pending_config WHERE docker_enabled`); n != 5000 {
		t.Errorf("pending rows %d", n)
	}
	t.Logf("default policy edit over 5000 hosts took %s", took)
	if took > 20*time.Second {
		t.Errorf("took %s", took)
	}
}
