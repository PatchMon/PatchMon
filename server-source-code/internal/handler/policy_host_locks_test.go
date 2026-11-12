package handler

import (
	"encoding/json"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestReportedPermissionsLockPolicyIntegrations(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := insertBulkTestHost(t, f.d, "apt")
	if _, err := f.d.Exec(f.ctx, `INSERT INTO host_policy_overrides (host_id, docker_enabled, compliance_mode, vuln_scanning_enabled)
	    VALUES ($1, true, 'scheduled', true)
	    ON CONFLICT (host_id) DO UPDATE SET docker_enabled = true, compliance_mode = 'scheduled', vuln_scanning_enabled = true`, hostID); err != nil {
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
