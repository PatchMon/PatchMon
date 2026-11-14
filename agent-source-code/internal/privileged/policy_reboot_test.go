package privileged

import (
	"strings"
	"testing"
)

func TestRebootAndHookKeysDefaults(t *testing.T) {
	p, w := ParsePolicy([]byte("mode: full\n"))
	if len(w) != 0 || !p.AllowReboot || !p.AllowPackageCleanup || p.AllowHooks || p.HooksRemoteManaged || p.RebootSet {
		t.Fatalf("a file without the new keys must get their defaults: %+v %v", p, w)
	}
	p, w = ParsePolicy([]byte("allow_reboot: false\nallow_package_cleanup: false\nallow_hooks: true\nhooks_remote_managed: true\n"))
	if len(w) != 0 || p.AllowReboot || !p.RebootSet || p.AllowPackageCleanup || !p.PackageCleanupSet || !p.AllowHooks || !p.HooksRemoteManaged {
		t.Fatalf("explicit keys: %+v %v", p, w)
	}
	if p, _ := ParsePolicy([]byte("allow_reboot: sometimes\n")); p.Mode != ModeReportOnly || !p.Forced {
		t.Fatalf("a non-boolean allow_reboot must force report-only: %+v", p)
	}
	d, w := ParsePolicy(DefaultPolicyYAML(false, false))
	if len(w) != 0 || !d.AllowReboot || !d.RebootSet || !d.AllowPackageCleanup || d.AllowHooks || d.HooksRemoteManaged {
		t.Fatalf("DefaultPolicyYAML must write the new keys with their defaults: %+v %v", d, w)
	}
}

func TestPolicyCheckReboot(t *testing.T) {
	req := &Request{Op: OpSystemReboot, DelaySeconds: 30}
	parse := func(s string) Policy {
		p, _ := ParsePolicy([]byte(s))
		return p
	}
	cases := []struct {
		name    string
		policy  Policy
		allowed bool
		mention string
	}{
		{"missing file", DefaultPolicy(), true, ""},
		{"full", parse("mode: full\n"), true, ""},
		{"full, disallowed", parse("allow_reboot: false\n"), false, "allow_reboot: false"},
		{"security-only without the key", parse("mode: security-only\n"), false, "allow_reboot: true"},
		{"security-only with the key", parse("mode: security-only\nallow_reboot: true\n"), true, ""},
		{"report-only", parse("mode: report-only\nallow_reboot: true\n"), false, "report-only"},
		{"forced report-only", ReportOnlyPolicy(), false, "report-only"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.Check(req)
			if tc.allowed != (err == nil) {
				t.Fatalf("Check = %v, allowed %v", err, tc.allowed)
			}
			if err != nil && !strings.Contains(err.Error(), tc.mention) {
				t.Fatalf("refusal %q does not mention %q", err, tc.mention)
			}
			if got := tc.policy.Effective(true).AllowReboot; got != tc.allowed {
				t.Fatalf("Effective.AllowReboot = %v, want %v", got, tc.allowed)
			}
		})
	}
}

func TestEffectivePermissions(t *testing.T) {
	sec, _ := ParsePolicy([]byte("mode: security-only\nallow_hooks: true\n"))
	e := sec.Effective(false)
	if e.Mode != ModeSecurityOnly || e.AllowReboot || e.AllowPackageCleanup || !e.AllowHooks || e.Privsep {
		t.Fatalf("security-only: %+v", e)
	}
	ro, _ := ParsePolicy([]byte("mode: report-only\nallow_hooks: true\nallow_package_cleanup: true\n"))
	if e := ro.Effective(true); e.AllowHooks || e.AllowPackageCleanup || e.AllowReboot || !e.Privsep {
		t.Fatalf("report-only must allow nothing: %+v", e)
	}
	if e := ReportOnlyPolicy().Effective(false); !e.Forced {
		t.Fatalf("a forced policy must say so: %+v", e)
	}
}

func TestValidateSystemReboot(t *testing.T) {
	for _, ok := range []int{0, 5, MaxRebootDelaySeconds} {
		if err := (&Request{Op: OpSystemReboot, DelaySeconds: ok}).Validate(); err != nil {
			t.Errorf("delay %d: %v", ok, err)
		}
	}
	for _, bad := range []*Request{
		{Op: OpSystemReboot, DelaySeconds: -1},
		{Op: OpSystemReboot, DelaySeconds: MaxRebootDelaySeconds + 1},
		{Op: OpSystemReboot, Manager: "apt"},
		{Op: OpPkgRefresh, Manager: "apt", DelaySeconds: 10},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
	if !(&Request{Op: OpSystemReboot}).Mutating() {
		t.Fatal("system.reboot changes the host")
	}
}

func TestEffectiveIntegrationPermissions(t *testing.T) {
	parse := func(s string) Policy {
		p, w := ParsePolicy([]byte(s))
		if len(w) != 0 {
			t.Fatalf("%q: %v", s, w)
		}
		return p
	}
	cases := []struct {
		name                         string
		policy                       Policy
		compliance, docker, vulnScan bool
	}{
		{"missing file", DefaultPolicy(), true, false, true},
		{"full defaults", parse("mode: full\n"), true, false, true},
		{"full, docker allowed", parse("mode: full\nallow_docker_socket: true\n"), true, true, true},
		{"full, all refused", parse("mode: full\nallow_compliance: false\nallow_docker_socket: false\nallow_vuln_inventory: false\n"), false, false, false},
		{"security-only without the keys", parse("mode: security-only\n"), false, false, false},
		{"security-only with the keys", parse("mode: security-only\nallow_compliance: true\nallow_docker_socket: true\nallow_vuln_inventory: true\n"), true, true, true},
		{"security-only, keys false", parse("mode: security-only\nallow_compliance: false\nallow_docker_socket: false\nallow_vuln_inventory: false\n"), false, false, false},
		{"report-only with the keys", parse("mode: report-only\nallow_compliance: true\nallow_docker_socket: true\nallow_vuln_inventory: true\n"), false, false, true},
		{"report-only without the keys", parse("mode: report-only\n"), false, false, false},
		{"forced report-only", ReportOnlyPolicy(), false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := tc.policy.Effective(true)
			if e.AllowCompliance != tc.compliance || e.AllowDockerSocket != tc.docker || e.AllowVulnInventory != tc.vulnScan {
				t.Fatalf("compliance/docker/vuln = %v/%v/%v, want %v/%v/%v",
					e.AllowCompliance, e.AllowDockerSocket, e.AllowVulnInventory, tc.compliance, tc.docker, tc.vulnScan)
			}
			if got := tc.policy.Check(&Request{Op: OpComplianceInstall}) == nil; got != e.AllowCompliance {
				t.Fatalf("AllowCompliance %v disagrees with Check %v", e.AllowCompliance, got)
			}
			if got := tc.policy.CheckVulnInventory() == nil; got != e.AllowVulnInventory {
				t.Fatalf("AllowVulnInventory %v disagrees with CheckVulnInventory %v", e.AllowVulnInventory, got)
			}
		})
	}
}

func TestEffectiveIntegrationPermissionsWithoutHelper(t *testing.T) {
	p, _ := ParsePolicy([]byte("mode: security-only\nallow_compliance: false\nallow_docker_socket: false\nallow_vuln_inventory: false\n"))
	if e := p.Effective(false); e.AllowCompliance || e.AllowVulnInventory || !e.AllowDockerSocket {
		t.Fatalf("without the helper a refusing policy.yaml refuses compliance and vuln, and the Docker key does not apply: %+v", e)
	}
	if e := DefaultPolicy().Effective(false); !e.AllowCompliance || !e.AllowDockerSocket {
		t.Fatalf("with no policy.yaml an agent without the helper keeps compliance and Docker: %+v", e)
	}
}
