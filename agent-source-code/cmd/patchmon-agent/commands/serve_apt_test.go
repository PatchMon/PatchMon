package commands

import (
	"slices"
	"strings"
	"testing"

	"patchmon-agent/internal/proxmox"
)

const aptPlanOutput = `NOTE: This is only a simulation!
Reading package lists...
The following packages will be REMOVED:
  libold oldlib
2 upgraded, 1 newly installed, 2 to remove and 0 not upgraded.
Remv oldlib [1.0] [app:amd64 ]
Purg libold:i386 [1.0]
Inst newlib (1.0 local:1 [amd64])
Inst app [1.0] (2.0 local:1 [amd64])
Conf newlib (1.0 local:1 [amd64])
`

func TestAptPlannedRemovals(t *testing.T) {
	if got, want := aptPlannedRemovals(aptPlanOutput), []string{"oldlib", "libold:i386"}; !slices.Equal(got, want) {
		t.Errorf("removals = %q, want %q", got, want)
	}
	if err := checkAptPlan(aptPlanOutput); err != nil {
		t.Errorf("checkAptPlan: %v", err)
	}
	if err := checkAptPlan(strings.Replace(aptPlanOutput, "Purg libold", "Xxxx libold", 1)); err == nil {
		t.Error("a plan that lists fewer removals than apt counts was accepted")
	}
	if err := checkAptPlan(""); err == nil {
		t.Error("an empty plan was accepted")
	}
	if err := checkAptPlan("1 upgraded, 0 newly installed, 0 reinstalled, 1 downgraded, 0 to remove and 3 not upgraded.\n"); err != nil {
		t.Errorf("checkAptPlan: %v", err)
	}
}

func TestProtectedRemovals(t *testing.T) {
	const kernel = "6.14.11-2-pve"
	for name, want := range map[string]bool{
		"proxmox-ve":                                 true,
		"openssh-server:amd64":                       true,
		"pmg-gui":                                    true,
		"ifupdown2":                                  true,
		"ceph-immutable-object-cache":                true,
		"ceph-exporter":                              true,
		"libcephfs-daemon":                           true,
		"ceph-fuse":                                  false,
		"rbd-mirror":                                 true,
		"ceph-osd":                                   true,
		"proxmox-kernel-6.14.11-2-pve-signed":        true,
		"proxmox-kernel-6.14.11-2-pve":               true,
		"pve-kernel-6.14.11-2-pve":                   true,
		"proxmox-kernel-6.14.8-2-pve-signed":         false,
		"proxmox-kernel-6.14.11-2-pve-signed-dbgsym": false,
		"ceph-common":                                false,
		"oldlib":                                     false,
	} {
		if got := len(protectedRemovals([]string{name}, kernel)) == 1; got != want {
			t.Errorf("protected(%s) = %v, want %v", name, got, want)
		}
	}
	if got := protectedRemovals([]string{"proxmox-kernel-6.14.8-2-pve-signed", "oldlib"}, ""); len(got) != 1 {
		t.Errorf("with an unknown running kernel, protected = %q", got)
	}
}

func TestProxmoxEnterpriseRefusal(t *testing.T) {
	refused := "Err:5 https://enterprise.proxmox.com/debian/pve trixie InRelease\n  401  Unauthorized [IP: 1.2.3.4 443]\nE: Failed to fetch https://enterprise.proxmox.com/debian/pve/dists/trixie/InRelease  401  Unauthorized [IP: 1.2.3.4 443]\n"
	if !proxmoxEnterpriseRefusal(refused) {
		t.Error("a refused enterprise repository was not recognised")
	}
	if proxmoxEnterpriseRefusal("E: Failed to fetch https://repo.example/x  401  Unauthorized\nHit:1 https://enterprise.proxmox.com/debian/pve trixie InRelease\n") {
		t.Error("another repository's 401 was blamed on Proxmox")
	}
}

func TestAptUpgradeArgsFull(t *testing.T) {
	if got := aptUpgradeArgs(false, false, true); !slices.Equal(got[len(got)-2:], []string{"dist-upgrade", "-y"}) {
		t.Errorf("args = %q", got)
	}
	if got := aptUpgradeArgs(true, false, true); !slices.Equal(got, []string{"-s", "dist-upgrade"}) {
		t.Errorf("dry run args = %q", got)
	}
	if got := (proxmox.Product{Name: proxmox.VE}).UpgradeMethod(); got != "Full upgrade (dist-upgrade), because this is a Proxmox VE host" {
		t.Errorf("method = %q", got)
	}
}

func TestCheckAptTransaction(t *testing.T) {
	const head = "VERSION 3\nAPT::Architecture=amd64\n\n"
	const upgrade = "app 1 amd64 none < 2 amd64 none /var/cache/apt/archives/app_2_amd64.deb\n"
	for name, c := range map[string]struct {
		input string
		ok    bool
	}{
		"allowed removal":   {head + "oldlib 1 amd64 none > - - none **REMOVE**\n" + upgrade, true},
		"protected removal": {head + upgrade + "qemu-server 9.2.9 amd64 none > - - none **REMOVE**\n", false},
		"protected upgrade": {head + "qemu-server 9.2.8 amd64 none < 9.2.9 amd64 none **CONFIGURE**\n", true},
		"older format":      {"VERSION 2\n\n" + upgrade, false},
		"no input":          {"", false},
	} {
		if err := checkAptTransaction(strings.NewReader(c.input)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}
