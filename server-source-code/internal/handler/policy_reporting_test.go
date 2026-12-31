package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *policiesFixture) hostDown(hostID string) (override, column string) {
	f.t.Helper()
	if err := f.d.RawQueryRow(f.ctx, `SELECT COALESCE((SELECT settings::text FROM host_policy_overrides WHERE host_id = h.id), 'none'), COALESCE(host_down_alerts_enabled::text, 'null')
		FROM hosts h WHERE id = $1`, hostID).Scan(&override, &column); err != nil {
		f.t.Fatal(err)
	}
	return override, column
}

func TestTheHostDownRouteWritesTheOverrideAndTheOldColumn(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h2', '{"version":1,"reboot":{"wait_minutes":7},"reporting":{"host_down_threshold_seconds":90}}')`)
	hh := &HostsHandler{hosts: store.NewHostsStore(f.d), policies: store.NewPoliciesStore(f.d), policyGuard: NewPolicyGuard(store.NewPermissionsStore(f.d)), audit: store.NewAuditLogsStore(f.d)}
	patch := func(id, body string, want int, says string) {
		t.Helper()
		rec := f.do(hh.UpdateHostDownAlerts, http.MethodPatch, "/", body, "hostId", id)
		if rec.Code != want || !strings.Contains(rec.Body.String(), says) {
			t.Fatalf("%s %s: %d %s", id, body, rec.Code, rec.Body.String())
		}
	}
	check := func(id, override, column string) {
		t.Helper()
		o, c := f.hostDown(id)
		if o != override || c != column {
			t.Errorf("%s: override %s, column %s", id, o, c)
		}
	}
	patch("h1", `{"host_down_alerts_enabled":false}`, 200, "alerts disabled successfully")
	check("h1", `{"version": 1, "reporting": {"host_down_alerts": false}}`, "false")
	patch("h1", `{"host_down_alerts_enabled":true}`, 200, "alerts enabled successfully")
	check("h1", `{"version": 1, "reporting": {"host_down_alerts": true}}`, "true")
	patch("h1", `{"host_down_alerts_enabled":null}`, 200, "alerts inherit from global settings successfully")
	check("h1", "none", "null")
	patch("h2", `{"host_down_alerts_enabled":false}`, 200, `"hostDownAlertsEnabled":false`)
	check("h2", `{"reboot": {"wait_minutes": 7}, "version": 1, "reporting": {"host_down_alerts": false, "host_down_threshold_seconds": 90}}`, "false")
	patch("h2", `{"host_down_alerts_enabled":null}`, 200, "inherit")
	check("h2", `{"reboot": {"wait_minutes": 7}, "version": 1, "reporting": {"host_down_threshold_seconds": 90}}`, "null")
	audited := func(event, before, after string) int {
		return f.count(`SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb ->> 'host_id' = 'h1'
			AND details::jsonb -> 'settings_before' = $2::text::jsonb AND details::jsonb -> 'settings_after' = $3::text::jsonb`, event, before, after)
	}
	off, on := `{"version": 1, "reporting": {"host_down_alerts": false}}`, `{"version": 1, "reporting": {"host_down_alerts": true}}`
	if a, b, c := audited(auditEventHostOverrideSet, `{}`, off), audited(auditEventHostOverrideSet, off, on), audited(auditEventHostOverrideCleared, on, `{}`); a != 1 || b != 1 || c != 1 {
		t.Errorf("audit rows: off %d, on %d, cleared %d", a, b, c)
	}
	f.exec(`DELETE FROM audit_logs`)
	patch("gone", `{"host_down_alerts_enabled":true}`, 404, "Host not found")

	put := func(body string) {
		t.Helper()
		if rec := f.do(f.h.PutOverride, http.MethodPut, "/", body, "hostId", "h1"); rec.Code != 200 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	put(`{"settings":{"version":1,"reporting":{"host_down_alerts":false}}}`)
	check("h1", `{"version": 1, "reporting": {"host_down_alerts": false}}`, "false")
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'host_policy_override_set' AND strpos(details, 'host_down_alerts') > 0`); n != 1 {
		t.Errorf("%d audit rows hold the change", n)
	}
	rec := f.do(f.h.Overrides, http.MethodGet, "/", "")
	if !strings.Contains(rec.Body.String(), `"sections":["reporting"]`) {
		t.Errorf("the list of overrides does not name the section: %s", rec.Body.String())
	}
	put(`{"settings":{"version":1,"reboot":{"wait_minutes":1}}}`)
	check("h1", `{"reboot": {"wait_minutes": 1}, "version": 1}`, "null")
	put(`{"settings":{"version":1,"reporting":{"host_down_alerts":true}}}`)
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", "hostId", "h1"); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	check("h1", "none", "null")
}

func TestHostDownSettingsNeedManageHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	quiet := f.create(`{"name":"Quiet","settings":{"version":1,"reporting":{"host_down_alerts":false}}}`)
	plain := f.create(`{"name":"Plain","settings":{"version":1}}`)
	if rec := f.assign(quiet.ID, "host", "h2"); rec.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`INSERT INTO role_permissions (id, role, can_manage_policies, can_manage_patching, can_view_hosts, can_manage_hosts, updated_at) VALUES ('r', 'policies-only', true, true, true, false, NOW())`)
	f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, "policies-only")
	refused := func(what string, code int, body string) {
		t.Helper()
		var b struct{ Code string }
		_ = json.Unmarshal([]byte(body), &b)
		if code != http.StatusForbidden || b.Code != "reporting_permission_required" {
			t.Errorf("%s: %d %s", what, code, body)
		}
	}
	rec := f.do(f.h.Create, http.MethodPost, "/", `{"name":"x","settings":{"version":1,"reporting":{"host_down_alerts":false}}}`)
	refused("create", rec.Code, rec.Body.String())
	rec = f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"reporting":{"host_down_threshold_seconds":9}}}`, "hostId", "h1")
	refused("override", rec.Code, rec.Body.String())
	rec = f.assign(quiet.ID, "host", "h1")
	refused("assign", rec.Code, rec.Body.String())
	rec = f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", quiet.ID)
	refused("delete the policy", rec.Code, rec.Body.String())
	if rec = f.assign(plain.ID, "host", "h1"); rec.Code != http.StatusCreated {
		t.Errorf("a policy without the section: %d %s", rec.Code, rec.Body.String())
	}
	if rec = f.do(f.h.Update, http.MethodPut, "/", `{"name":"Renamed","settings":{"version":1,"reporting":{"host_down_alerts":false}}}`, "policyId", quiet.ID); rec.Code != http.StatusOK {
		t.Errorf("renaming the policy: %d %s", rec.Code, rec.Body.String())
	}
}

func TestHostsCarryThePolicyThreshold(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '{"reporting":{"host_down_threshold_seconds":90}}')`)
	h := (&DashboardHandler{dashboard: store.NewDashboardStore(f.d)}).WithPolicies(f.d)
	res, err := h.dashboard.GetHostsWithCounts(f.ctx, store.HostsListParams{})
	if err != nil {
		t.Fatal(err)
	}
	h.annotateHostDown(f.ctx, res.Items...)
	got, err := json.Marshal([]any{len(res.Items), thresholdOf(res.Items, "h1"), thresholdOf(res.Items, "h2")})
	if err != nil || string(got) != "[2,90,null]" {
		t.Errorf("%s, %v", got, err)
	}
}

func thresholdOf(items []map[string]interface{}, id string) any {
	for _, m := range items {
		if m["id"] == id {
			return m["host_down_threshold_seconds"]
		}
	}
	return "missing"
}

func TestAnOldDefaultNeverBecomesAnOverride(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.exec(`UPDATE hosts SET host_down_alerts_enabled = true`)
	hh := &HostsHandler{hosts: store.NewHostsStore(f.d), policies: store.NewPoliciesStore(f.d), policyGuard: NewPolicyGuard(store.NewPermissionsStore(f.d))}
	has := func(what, want string) {
		t.Helper()
		if got, _ := f.hostDown("h1"); got != want {
			t.Errorf("%s: %s", what, got)
		}
	}
	patch := func(body string) {
		t.Helper()
		if rec := f.do(hh.UpdateHostDownAlerts, http.MethodPatch, "/", body, "hostId", "h1"); rec.Code != 200 {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"reboot":{"wait_minutes":1}}}`, "hostId", "h1"); rec.Code != 200 {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	has("saving another section", `{"reboot": {"wait_minutes": 1}, "version": 1}`)
	f.exec(`UPDATE hosts SET host_down_alerts_enabled = true`)
	patch(`{"host_down_alerts_enabled":null}`)
	has("the old route with null", `{"reboot": {"wait_minutes": 1}, "version": 1}`)
	f.exec(`UPDATE hosts SET host_down_alerts_enabled = true`)
	patch(`{"host_down_alerts_enabled":true}`)
	has("an explicit On", `{"reboot": {"wait_minutes": 1}, "version": 1, "reporting": {"host_down_alerts": true}}`)
}
