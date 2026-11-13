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
