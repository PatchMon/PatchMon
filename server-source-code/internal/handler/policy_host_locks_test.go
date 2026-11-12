package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestReportedPermissionsLockPolicyIntegrations(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := insertBulkTestHost(t, f.d, "apt")
	if _, err := f.d.Exec(f.ctx, `INSERT INTO host_policy_overrides (host_id, settings)
	    VALUES ($1, '{"version":1,"integrations":{"docker_enabled":true,"compliance_mode":"scheduled","vuln_scanning_enabled":true}}')
	    ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings`, hostID); err != nil {
		t.Fatal(err)
	}
	r := policy.NewResolver(store.NewPoliciesStore(f.d))

	before, err := r.ForHost(f.ctx, hostID)
	if err != nil {
		t.Fatal(err)
	}
	if d := before.Integrations.DockerEnabled; d == nil || !*d || before.Sources["integrations.docker_enabled"].Kind != policy.SourceHost {
		t.Fatalf("before the report docker should come from the override: %+v", before.Sources["integrations.docker_enabled"])
	}

	f.reportWith(hostID, false, 0, `,"host_permissions":{"mode":"full","privsep":true,"allow_reboot":true,"allow_package_cleanup":true,`+
		`"allow_compliance":true,"allow_docker_socket":false,"allow_vuln_inventory":false}`)

	after, err := r.ForHost(f.ctx, hostID)
	if err != nil {
		t.Fatal(err)
	}
	if d := after.Integrations.DockerEnabled; d == nil || *d || after.Sources["integrations.docker_enabled"].Kind != policy.SourceHostLock {
		t.Errorf("docker after allow_docker_socket: false = %v from %+v", d, after.Sources["integrations.docker_enabled"])
	}
	if v := after.Integrations.VulnScanningEnabled; v == nil || *v || after.Sources["integrations.vuln_scanning_enabled"].Kind != policy.SourceHostLock {
		t.Errorf("vuln after allow_vuln_inventory: false = %v from %+v", v, after.Sources["integrations.vuln_scanning_enabled"])
	}
	if m := after.Integrations.ComplianceMode; m == nil || *m != "scheduled" || after.Sources["integrations.compliance_mode"].Kind != policy.SourceHost {
		t.Errorf("allow_compliance: true must leave the override alone: %v from %+v", m, after.Sources["integrations.compliance_mode"])
	}
	if on, err := r.VulnScanningEnabled(f.ctx, hostID); err != nil || on {
		t.Errorf("gate = %v, %v; want false", on, err)
	}
}

func TestPingStoresTheIntegrationPermissions(t *testing.T) {
	var req models.PingRequest
	if err := json.Unmarshal([]byte(`{"host_permissions":{"mode":"security-only","allow_compliance":false,"allow_docker_socket":true,"allow_vuln_inventory":false}}`), &req); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(buildMetricsParams(&req).AgentPermissions, &got); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]bool{"allow_compliance": false, "allow_docker_socket": true, "allow_vuln_inventory": false} {
		if v, ok := got[k]; !ok || v != want {
			t.Errorf("%s = %v (present %v), want %v", k, v, ok, want)
		}
	}
}

func TestWithdrawnPermissions(t *testing.T) {
	cases := []struct {
		before, after string
		want          string
	}{
		{`{"allow_vuln_inventory":true,"allow_reboot":true}`, `{"allow_vuln_inventory":false,"allow_reboot":true}`, "allow_vuln_inventory"},
		{`{"allow_docker_socket":true,"allow_compliance":true}`, `{"allow_docker_socket":false,"allow_compliance":false}`, "allow_compliance,allow_docker_socket"},
		{``, `{"allow_vuln_inventory":false}`, ""},
		{`{"allow_vuln_inventory":false}`, `{"allow_vuln_inventory":false}`, ""},
		{`{"allow_vuln_inventory":true}`, `{"mode":"full"}`, ""},
		{`{"allow_reboot":false}`, `{"allow_reboot":true}`, ""},
		{`{"mode":true}`, `{"mode":false}`, ""},
	}
	for _, tc := range cases {
		got := strings.Join(withdrawnPermissions([]byte(tc.before), []byte(tc.after)), ",")
		if got != tc.want {
			t.Errorf("%s -> %s = %q, want %q", tc.before, tc.after, got, tc.want)
		}
	}
}

func TestReportWithdrawingAPermissionIsAudited(t *testing.T) {
	f := newPostPatchFixture(t)
	f.install.WithAudit(store.NewAuditLogsStore(f.d))
	hostID := insertBulkTestHost(t, f.d, "apt")
	count := func() int {
		var n int
		if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = 'host_permission_withdrawn' AND details LIKE '%' || $1 || '%'`, hostID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	f.reportWith(hostID, false, 0, `,"host_permissions":{"mode":"full","allow_vuln_inventory":true}`)
	f.reportWith(hostID, false, 0, `,"host_permissions":{"mode":"full","allow_vuln_inventory":true}`)
	if n := count(); n != 0 {
		t.Fatalf("audited %d times with nothing withdrawn", n)
	}
	f.reportWith(hostID, false, 0, `,"host_permissions":{"mode":"full","allow_vuln_inventory":false}`)
	if n := count(); n != 1 {
		t.Fatalf("withdrawing allow_vuln_inventory audited %d times, want 1", n)
	}
	f.reportWith(hostID, false, 0, `,"host_permissions":{"mode":"full","allow_vuln_inventory":false}`)
	if n := count(); n != 1 {
		t.Fatalf("an unchanged refusal was audited again: %d", n)
	}
}
