package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestProxmoxDebianRelease(t *testing.T) {
	for _, c := range []struct {
		osType, version string
		want            int
		ok              bool
	}{
		{"Proxmox VE", "9.3.1", 13, true},
		{"Proxmox VE", "7.4-17", 11, true},
		{"Proxmox Backup Server", "4.2.9", 13, true},
		{"Proxmox Mail Gateway", "8.2.9", 12, true},
		{"Proxmox VE", "Unknown", 0, false},
		{"Debian GNU/Linux", "13 (trixie)", 0, false},
	} {
		if got, ok := ProxmoxDebianRelease(c.osType, c.version); got != c.want || ok != c.ok {
			t.Errorf("ProxmoxDebianRelease(%q, %q) = %d, %v; want %d, %v", c.osType, c.version, got, ok, c.want, c.ok)
		}
	}
}

func TestPackagesRemoved(t *testing.T) {
	for _, c := range []struct {
		name, output string
		want         []string
	}{
		{"agent line", "$ apt-get update -qq\n[patchmon] Packages to be removed: oldlib, libold:i386\n$ apt-get dist-upgrade -y\n", []string{"oldlib", "libold:i386"}},
		{"older agent's dry run", "Remv oldlib [1.0] [app:amd64 ]\nPurg libold [1.0]\nInst app [1] (2 local [all])\n", []string{"oldlib", "libold"}},
		{"older agent's real run", "The following packages will be REMOVED:\n  libold* oldlib\n  third\nThe following NEW packages will be installed:\n  newlib\n", []string{"libold", "oldlib", "third"}},
		{"named once", "[patchmon] Packages to be removed: oldlib\nThe following packages will be REMOVED:\n  oldlib\n", []string{"oldlib"}},
		{"clean-up that failed", "[patchmon] Clean-up plans to remove: oldlib\n$ apt-get autoremove -y\nThe following packages will be REMOVED:\n  oldlib\n", nil},
		{"clean-up that worked", "[patchmon] Clean-up plans to remove: oldlib\n$ apt-get autoremove -y\nThe following packages will be REMOVED:\n  oldlib\n[patchmon] Packages to be removed: oldlib\n", []string{"oldlib"}},
		{"nothing removed", "The following packages have been kept back:\n  app\nInst app [1] (2 local [all])\n", nil},
		{"not a package name", "[patchmon] Packages to be removed: <b>x</b>, ok\n", []string{"ok"}},
	} {
		if got, cut := PackagesRemoved(c.output); cut || !slices.Equal(got, c.want) {
			t.Errorf("%s: PackagesRemoved = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPackagesRemovedIsBounded(t *testing.T) {
	var b strings.Builder
	for i := range maxRemovedPackages + 100 {
		fmt.Fprintf(&b, "Remv lib%d [1.0]\n", i)
	}
	if got, cut := PackagesRemoved(b.String()); len(got) != maxRemovedPackages || !cut {
		t.Errorf("%d names, cut %v", len(got), cut)
	}
	if got, cut := PackagesRemoved(aptRemovalsMarker + strings.Repeat("a, ", maxRemovalsExamined+1)); len(got) != 1 || !cut {
		t.Errorf("repeated name: %d names, cut %v", len(got), cut)
	}
}

func BenchmarkPackagesRemovedHostile(b *testing.B) {
	out := aptRemovalsMarker + strings.Repeat("!, ", 5<<20/3)
	for b.Loop() {
		PackagesRemoved(out)
	}
}
