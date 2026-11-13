package privileged

import (
	"strings"
	"testing"
)

func TestCheckCleanupPerMode(t *testing.T) {
	cases := []struct {
		name string
		p    Policy
		want string
	}{
		{"full default", Policy{Mode: ModeFull, AllowPackageCleanup: true}, ""},
		{"full refused", Policy{Mode: ModeFull, AllowPackageCleanup: false, PackageCleanupSet: true}, "allow_package_cleanup: false"},
		{"security-only without the key", Policy{Mode: ModeSecurityOnly, AllowPackageCleanup: true}, "needs allow_package_cleanup: true written"},
		{"security-only with the key", Policy{Mode: ModeSecurityOnly, AllowPackageCleanup: true, PackageCleanupSet: true}, ""},
		{"report-only", Policy{Mode: ModeReportOnly, AllowPackageCleanup: true, PackageCleanupSet: true}, "report-only"},
	}
	for _, c := range cases {
		err := c.p.CheckCleanup()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
		if got := c.p.Effective(true).AllowPackageCleanup; got != (c.want == "") {
			t.Errorf("%s: reported allow_package_cleanup %v", c.name, got)
		}
	}
}

func TestRunOptionFieldsOnlyForPkgPatch(t *testing.T) {
	ok := Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, Autoremove: true, Purge: true, CleanCache: true, AptLockWaitSeconds: 600}
	if err := ok.Validate(); err != nil {
		t.Errorf("pkg.patch with run options: %v", err)
	}
	if !ok.WantsCleanup() {
		t.Error("WantsCleanup")
	}
	ok.DropCleanup()
	if ok.WantsCleanup() || ok.AptLockWaitSeconds != 600 {
		t.Errorf("DropCleanup: %+v", ok)
	}
	for _, bad := range []Request{
		{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, AptLockWaitSeconds: MaxAptLockWaitSeconds + 1},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, AptLockWaitSeconds: -1},
		{Op: OpPkgRefresh, Manager: "apt", Autoremove: true},
		{Op: OpSystemReboot, CleanCache: true},
		{Op: OpVersion, AptLockWaitSeconds: 10},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestPurgeNeedsAllowPackagePurgeWritten(t *testing.T) {
	if p := DefaultPolicy(); p.AllowPackagePurge || p.CheckPurge() == nil || p.Effective(true).AllowPackagePurge {
		t.Errorf("default policy must not allow purge: %+v", p)
	}
	if !strings.Contains(string(DefaultPolicyYAML(false, false)), "allow_package_purge: false\n") {
		t.Error("DefaultPolicyYAML must write allow_package_purge: false")
	}
	for _, c := range []struct {
		yaml string
		ok   bool
	}{
		{"mode: full\n", false},
		{"mode: full\nallow_package_purge: true\n", true},
		{"mode: full\nallow_package_purge: true\nallow_package_cleanup: false\n", false},
		{"mode: security-only\nallow_package_purge: true\n", false},
		{"mode: security-only\nallow_package_cleanup: true\nallow_package_purge: true\n", true},
		{"mode: report-only\nallow_package_cleanup: true\nallow_package_purge: true\n", false},
	} {
		p, w := ParsePolicy([]byte(c.yaml))
		if len(w) != 0 {
			t.Errorf("%q: warnings %v", c.yaml, w)
		}
		if got := p.CheckPurge() == nil; got != c.ok || p.Effective(true).AllowPackagePurge != c.ok {
			t.Errorf("%q: purge allowed %v, want %v", c.yaml, got, c.ok)
		}
	}
	req := &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, Autoremove: true, Purge: true}
	if c, p := CleanupVerdict(DefaultPolicy(), req, false); c != "" || p == "" {
		t.Errorf("no policy.yaml: cleanup %q purge %q", c, p)
	}
	opted, _ := ParsePolicy([]byte("allow_package_purge: true\n"))
	if c, p := CleanupVerdict(opted, req, true); c != "" || p != "" {
		t.Errorf("opted in: %q %q", c, p)
	}
}

func TestPinnedVersionsOnlyForNamedPackagesOnPinningManagers(t *testing.T) {
	for _, ok := range []Request{
		{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "3.0.13-0ubuntu3.4"}},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "1:2.3-4-5"}},
		{Op: OpPkgPatch, Manager: "dnf", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "1:3.0.7-27.el9"}},
	} {
		if err := ok.Validate(); err != nil {
			t.Errorf("pinned %s %v: %v", ok.Manager, ok.Versions, err)
		}
	}
	for _, bad := range []Request{
		{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, Versions: map[string]string{"openssl": "1"}},
		{Op: OpPkgPatch, Manager: "zypper", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "1"}},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"curl": "1"}},
		{Op: OpPkgPatch, Manager: "dnf", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "1;rm -rf"}},
		{Op: OpPkgPatch, Manager: "dnf", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "3.0.13"}},
		{Op: OpPkgPatch, Manager: "dnf", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "3.0-13-1"}},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "-o"}},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"openssl"}, Versions: map[string]string{"openssl": "a1"}},
		{Op: OpPkgRefresh, Manager: "apt", Versions: map[string]string{"openssl": "1"}},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
