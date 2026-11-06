package commands

import (
	"reflect"
	"testing"

	"patchmon-agent/internal/privileged"
)

func TestDNFUpgradeArgs(t *testing.T) {
	cases := []struct {
		dryRun, security bool
		names            []string
		want             []string
	}{
		{false, false, nil, []string{"upgrade", "-y"}},
		{true, false, nil, []string{"upgrade", "--assumeno"}},
		{false, true, []string{"bash"}, []string{"upgrade", "-y", "--security", "bash"}},
		{true, true, []string{"bash", "openssl"}, []string{"upgrade", "--assumeno", "--security", "bash", "openssl"}},
	}
	for _, c := range cases {
		if got := dnfUpgradeArgs(c.dryRun, c.security, c.names); !reflect.DeepEqual(got, c.want) {
			t.Errorf("dnfUpgradeArgs(%v,%v,%v) = %v", c.dryRun, c.security, c.names, got)
		}
	}
}

func TestNewPatchRequestForHelperDropsNamesOnPatchAll(t *testing.T) {
	prev := useHelper
	t.Cleanup(func() { useHelper = prev })

	useHelper = func() bool { return true }
	req := newPatchRequest("apt", "patch_all", []string{"ignored"}, false, true)
	if req.Kind != privileged.KindAll || req.Packages != nil || !req.AptDisableRetries {
		t.Fatalf("%+v", req)
	}
	if err := req.Validate(); err != nil {
		t.Fatal(err)
	}

	useHelper = func() bool { return false }
	req = newPatchRequest("pkg", "patch_all", []string{"freebsd-base"}, false, false)
	if !reflect.DeepEqual(req.Packages, []string{"freebsd-base"}) {
		t.Fatal("in-process request must keep package names exactly as before")
	}
	if patchTypeOf(newPatchRequest("apt", "patch_package", []string{"x"}, false, false)) != "patch_package" {
		t.Fatal("patch type lost")
	}
}
