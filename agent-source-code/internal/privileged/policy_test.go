package privileged

import (
	"strings"
	"testing"
)

func TestParsePolicy(t *testing.T) {
	p, w := ParsePolicy([]byte("mode: security-only\nrun_as_root: false\nallow_remediation: false\nfuture_key: 1\n"))
	if p.Mode != ModeSecurityOnly || p.AllowRemediation || !p.AllowCompliance || !p.AllowDockerSocket {
		t.Fatalf("policy %+v", p)
	}
	if len(w) != 1 || !strings.Contains(w[0], "future_key") {
		t.Fatalf("warnings %v", w)
	}
	for _, bad := range []string{"mode: yolo\n", "mode: [full]\n", "run_as_root: yes please\n", "allow_compliance: 1\n", "{{{"} {
		if p, _ := ParsePolicy([]byte(bad)); p.Mode != ModeReportOnly {
			t.Errorf("%q gave %+v, want report-only", bad, p)
		}
	}
	if p, w := ParsePolicy(DefaultPolicyYAML(true)); !p.RunAsRoot || p.Mode != ModeFull || len(w) != 0 {
		t.Fatalf("default yaml: %+v %v", p, w)
	}
}

func TestLoadPolicyMissingFileIsDefault(t *testing.T) {
	p, w := LoadPolicy(t.TempDir() + "/policy.yaml")
	if p != DefaultPolicy() || len(w) != 0 {
		t.Fatalf("%+v %v", p, w)
	}
}

func TestPolicyCheck(t *testing.T) {
	full, secOnly, report := DefaultPolicy(), DefaultPolicy(), DefaultPolicy()
	secOnly.Mode = ModeSecurityOnly
	report.Mode = ModeReportOnly
	noRemediation := DefaultPolicy()
	noRemediation.AllowRemediation = false
	noCompliance := DefaultPolicy()
	noCompliance.AllowCompliance = false
	noDocker := DefaultPolicy()
	noDocker.AllowDockerSocket = false

	cases := []struct {
		p       Policy
		req     Request
		allowed bool
	}{
		{full, Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll}, true},
		{report, Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll}, false},
		{report, Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, DryRun: true}, true},
		{report, Request{Op: OpPkgRefresh, Manager: "apt"}, false},
		{report, Request{Op: OpAgentUpdate}, true},
		{secOnly, Request{Op: OpPkgPatch, Manager: "dnf", Kind: KindAll}, true},
		{secOnly, Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll}, false},
		{secOnly, Request{Op: OpPkgPatch, Manager: "apk", Kind: KindAll, DryRun: true}, true},
		{noRemediation, Request{Op: OpOscapScan}, true},
		{noRemediation, Request{Op: OpOscapScan, Remediate: true}, false},
		{noCompliance, Request{Op: OpOscapScan}, false},
		{noCompliance, Request{Op: OpComplianceInstall, Scanner: ScannerOpenSCAP}, false},
		{noCompliance, Request{Op: OpDockerBench}, false},
		{noCompliance, Request{Op: OpSSGUpdate}, false},
		{noDocker, Request{Op: OpDockerGrant}, false},
		{full, Request{Op: OpDockerGrant}, true},
	}
	for _, c := range cases {
		err := c.p.Check(&c.req)
		if (err == nil) != c.allowed {
			t.Errorf("mode %s %+v: err=%v, want allowed=%v", c.p.Mode, c.req, err, c.allowed)
		}
	}
}
