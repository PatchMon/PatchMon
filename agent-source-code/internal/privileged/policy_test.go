package privileged

import (
	"strings"
	"testing"
)

func TestParsePolicy(t *testing.T) {
	p, w := ParsePolicy([]byte("mode: security-only\nrun_as_root: false\nallow_remediation: false\nfuture_key: 1\n"))
	if p.Mode != ModeSecurityOnly || p.AllowRemediation || !p.RemediationSet || !p.AllowCompliance || p.AllowDockerSocket {
		t.Fatalf("policy %+v", p)
	}
	if len(w) != 1 || !strings.Contains(w[0], "future_key") {
		t.Fatalf("warnings %v", w)
	}
	for _, bad := range []string{"mode: yolo\n", "mode: [full]\n", "run_as_root: yes please\n", "allow_compliance: 1\n", "{{{"} {
		if p, _ := ParsePolicy([]byte(bad)); p.Mode != ModeReportOnly || !p.Forced || p.RunAsRoot {
			t.Errorf("%q gave %+v, want report-only", bad, p)
		}
	}
	if p, w := ParsePolicy(DefaultPolicyYAML(true, false)); !p.RunAsRoot || p.Mode != ModeFull || p.AllowDockerSocket || p.Forced || len(w) != 0 {
		t.Fatalf("default yaml: %+v %v", p, w)
	}
}

func TestLoadPolicyMissingFileIsDefault(t *testing.T) {
	p, w := LoadPolicy(t.TempDir() + "/policy.yaml")
	if p != DefaultPolicy() || len(w) != 0 {
		t.Fatalf("%+v %v", p, w)
	}
}

func TestPolicyCheckOpByMode(t *testing.T) {
	full := DefaultPolicy()
	report, _ := ParsePolicy([]byte("mode: report-only\n"))
	secBare, _ := ParsePolicy([]byte("mode: security-only\n"))
	secExplicit, _ := ParsePolicy([]byte("mode: security-only\nallow_compliance: true\nallow_remediation: true\nallow_docker_socket: true\n"))
	fullDocker, _ := ParsePolicy([]byte("allow_docker_socket: true\n"))
	noRemediation, _ := ParsePolicy([]byte("allow_remediation: false\n"))
	noCompliance, _ := ParsePolicy([]byte("allow_compliance: false\n"))

	reqs := map[string]Request{
		"version":      {Op: OpVersion},
		"machine_id":   {Op: OpMachineID},
		"restart":      {Op: OpAgentRestart},
		"update":       {Op: OpAgentUpdate, Signature: "x"},
		"refresh":      {Op: OpPkgRefresh, Manager: "apt"},
		"dry_apt":      {Op: OpPkgPatch, Manager: "apt", Kind: KindAll, DryRun: true},
		"patch_apt":    {Op: OpPkgPatch, Manager: "apt", Kind: KindAll},
		"patch_dnf":    {Op: OpPkgPatch, Manager: "dnf", Kind: KindAll},
		"install":      {Op: OpComplianceInstall, Scanner: ScannerOpenSCAP},
		"scan":         {Op: OpOscapScan},
		"remediate":    {Op: OpOscapScan, Remediate: true},
		"ssg":          {Op: OpSSGUpdate},
		"remote_fetch": {Op: OpOscapScan, FetchRemote: true},
		"bench":        {Op: OpDockerBench},
		"docker_grant": {Op: OpDockerGrant},
	}
	allowed := map[string]map[string]bool{
		"full":         {"version": true, "machine_id": true, "restart": true, "update": true, "refresh": true, "dry_apt": true, "patch_apt": true, "patch_dnf": true, "install": true, "scan": true, "remediate": true, "ssg": true, "bench": true},
		"full+docker":  {"docker_grant": true},
		"report":       {"version": true, "machine_id": true, "restart": true, "update": true, "dry_apt": true, "scan": true},
		"sec_bare":     {"version": true, "machine_id": true, "restart": true, "update": true, "refresh": true, "dry_apt": true, "patch_dnf": true, "scan": true},
		"sec_explicit": {"version": true, "machine_id": true, "restart": true, "update": true, "refresh": true, "dry_apt": true, "patch_dnf": true, "install": true, "scan": true, "remediate": true, "ssg": true, "bench": true, "docker_grant": true},
		"no_remed":     {"version": true, "machine_id": true, "restart": true, "update": true, "refresh": true, "dry_apt": true, "patch_apt": true, "patch_dnf": true, "install": true, "scan": true, "ssg": true, "bench": true},
		"no_comp":      {"version": true, "machine_id": true, "restart": true, "update": true, "refresh": true, "dry_apt": true, "patch_apt": true, "patch_dnf": true},
	}
	policies := map[string]Policy{"full": full, "full+docker": fullDocker, "report": report, "sec_bare": secBare, "sec_explicit": secExplicit, "no_remed": noRemediation, "no_comp": noCompliance}
	for pname, p := range policies {
		want := allowed[pname]
		if pname == "full+docker" {
			want = map[string]bool{}
			for k, v := range allowed["full"] {
				want[k] = v
			}
			want["docker_grant"] = true
		}
		for rname, req := range reqs {
			err := p.Check(&req)
			if (err == nil) != want[rname] {
				t.Errorf("%s / %s: err=%v, want allowed=%v", pname, rname, err, want[rname])
			}
		}
	}
}

func TestRemoteSCAPFetchNeedsPolicy(t *testing.T) {
	req := &Request{Op: OpOscapScan, FetchRemote: true}
	if err := DefaultPolicy().Check(req); err == nil {
		t.Fatal("remote fetch allowed by default")
	}
	p, _ := ParsePolicy([]byte("allow_remote_scap_fetch: true\n"))
	if err := p.Check(req); err != nil {
		t.Fatal(err)
	}
}

func TestRevocationURLIsOffByDefault(t *testing.T) {
	if DefaultPolicy().RevocationURL != "" {
		t.Fatal("revocation_url has a default")
	}
	if p, _ := ParsePolicy(DefaultPolicyYAML(false, false)); p.RevocationURL != "" {
		t.Fatalf("default policy file sets revocation_url %q", p.RevocationURL)
	}
	p, w := ParsePolicy([]byte("revocation_url: https://keys.example.test/pro.bundle\n"))
	if p.RevocationURL != "https://keys.example.test/pro.bundle" || len(w) != 0 || p.Forced {
		t.Fatalf("%+v %v", p, w)
	}
	for _, bad := range []string{"http://keys.example.test/b", "https://user:pw@keys.example.test/b", "file:///etc/passwd", "https://", "[1]"} {
		p, w := ParsePolicy([]byte("revocation_url: " + bad + "\n"))
		if p.RevocationURL != "" || len(w) != 1 || p.Forced {
			t.Errorf("%q: %+v %v", bad, p, w)
		}
	}
	report, _ := ParsePolicy([]byte("mode: report-only\n"))
	if err := report.Check(&Request{Op: OpTrustUpdate, KeyBundle: "x"}); err != nil {
		t.Fatalf("trust.update refused in report-only: %v", err)
	}
}

func TestParsePolicyMacOSMasDropRoot(t *testing.T) {
	if p, _ := ParsePolicy([]byte("mode: full\n")); p.MacOSMasDropRoot {
		t.Error("macos_mas_drop_root must default to false")
	}
	if p, w := ParsePolicy([]byte("macos_mas_drop_root: true\n")); !p.MacOSMasDropRoot || len(w) != 0 {
		t.Errorf("got %+v %v", p, w)
	}
	if p, _ := ParsePolicy([]byte("macos_mas_drop_root: \"yes\"\n")); p.MacOSMasDropRoot || p.Mode != ModeReportOnly {
		t.Errorf("a non-boolean must be refused: %+v", p)
	}
}

func TestParsePolicyMacOSAppStoreInstall(t *testing.T) {
	cases := []struct {
		yaml              string
		install, dropRoot bool
	}{
		{"mode: full\n", false, false},
		{"macos_appstore_install: true\n", true, false},
		{"macos_mas_drop_root: true\nmacos_appstore_install: true\n", true, true},
		{"macos_mas_drop_root: true\nmacos_appstore_install: false\n", false, true},
	}
	for _, c := range cases {
		p, w := ParsePolicy([]byte(c.yaml))
		if p.MacOSAppStoreInstall != c.install || p.MacOSMasDropRoot != c.dropRoot || len(w) != 0 {
			t.Errorf("%q: got %+v warnings %v", c.yaml, p, w)
		}
	}
	if p, _ := ParsePolicy([]byte("macos_mas_drop_root: true\nmacos_appstore_install: 1\n")); p.MacOSAppStoreInstall || p.Mode != ModeReportOnly {
		t.Errorf("a non-boolean must be refused: %+v", p)
	}
}

func TestDefaultMacPolicyYAML(t *testing.T) {
	got, w := ParsePolicy(DefaultMacPolicyYAML())
	want := DefaultPolicy()
	want.MacOSMasDropRoot, want.MacOSAppStoreInstall = true, true
	want.FromFile = true
	if got != want || len(w) != 0 {
		t.Fatalf("got %+v warnings %v, want %+v", got, w, want)
	}
	if d := DefaultPolicy(); d.MacOSMasDropRoot || d.MacOSAppStoreInstall {
		t.Fatalf("a missing policy.yaml must keep both off: %+v", d)
	}
}
