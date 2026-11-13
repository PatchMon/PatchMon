package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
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
		WithPolicies(store.NewPoliciesStore(f.d))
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
	call(hh.ToggleIntegration, "locked", "docker", `{"enabled":true}`)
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
