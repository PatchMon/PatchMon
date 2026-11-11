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
