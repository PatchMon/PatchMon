package privileged

import (
	"errors"
	"strings"
	"testing"
)

func TestReadRequestRejectsHostilePackageNames(t *testing.T) {
	for _, name := range []string{
		"-oDpkg::Pre-Invoke::=sh",
		"--allow-unauthenticated",
		"../../tmp/evil.deb",
		"/tmp/evil.rpm",
		"foo;reboot",
		"foo bar",
		"foo\nbar",
		"$(id)",
		"pkg=1.0",
		"openssl-",
		"evil.deb",
		"Evil.RPM",
		"x.apk",
		"",
		strings.Repeat("a", maxNameLen+1),
	} {
		req := &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"ok", name}}
		if err := req.Validate(); !errors.Is(err, ErrBadRequest) {
			t.Errorf("package %q accepted: %v", name, err)
		}
	}
	ok := &Request{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{"libssl3", "g++", "python3.11", "linux-image-6.8.0-45-generic"}}
	if !ValidPackageName("dnf", "kernel-") {
		t.Error("a trailing hyphen is only special to apt")
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid names refused: %v", err)
	}
}

func TestValidateRejectsFieldsTheOpDoesNotTake(t *testing.T) {
	cases := []*Request{
		{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, Packages: []string{"x"}},
		{Op: OpPkgPatch, Manager: "apt", Kind: KindAll, Signature: "x"},
		{Op: OpOscapScan, Profile: "_hidden"},
		{Op: OpOscapScan, Rule: ".rule"},
		{Op: OpPkgPatch, Manager: "pkg", Kind: KindAll},
		{Op: OpPkgPatch, Manager: "apt", Kind: "everything"},
		{Op: OpPkgRefresh, Manager: "pacman"},
		{Op: OpAgentRestart, Manager: "apt"},
		{Op: OpAgentUpdate},
		{Op: OpAgentUpdate, Signature: strings.Repeat("A", 5000)},
		{Op: OpMachineID, Manager: "apt"},
		{Op: OpComplianceInstall, Scanner: "nmap"},
		{Op: OpOscapScan, Profile: "--results=/etc/shadow"},
		{Op: OpOscapScan, Rule: "x y"},
		{Op: OpSSGUpdate, File: "../ssg-ubuntu2404-ds.xml", Version: "0.1.75"},
		{Op: OpSSGUpdate, File: "ssg-ubuntu2404-ds.xml", Version: "0.1.75\n"},
		{Op: OpDockerBench, Packages: []string{"x"}},
		{Op: "shell.exec"},
	}
	for _, r := range cases {
		if err := r.Validate(); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%+v accepted: %v", r, err)
		}
	}
}

func TestReadRequestFraming(t *testing.T) {
	good := `{"op":"pkg.patch","manager":"dnf","kind":"named","packages":["bash"],"dry_run":true}` + "\n"
	req, err := ReadRequest(strings.NewReader(good))
	if err != nil || req.Manager != "dnf" || !req.DryRun || len(req.Packages) != 1 {
		t.Fatalf("req=%+v err=%v", req, err)
	}
	for name, in := range map[string]string{
		"no newline":    `{"op":"helper.version"}`,
		"unknown field": `{"op":"helper.version","argv":["sh"]}` + "\n",
		"trailing data": `{"op":"helper.version"} {"op":"agent.restart"}` + "\n",
		"not json":      "helper.version\n",
		"too large":     `{"op":"pkg.patch","manager":"apt","kind":"named","packages":["` + strings.Repeat("a", MaxRequestBytes) + `"]}` + "\n",
	} {
		if _, err := ReadRequest(strings.NewReader(in)); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestMutating(t *testing.T) {
	if (&Request{Op: OpPkgPatch, DryRun: true}).Mutating() {
		t.Error("dry run reported as mutating")
	}
	if !(&Request{Op: OpPkgPatch}).Mutating() || (&Request{Op: OpVersion}).Mutating() || (&Request{Op: OpMachineID}).Mutating() {
		t.Error("wrong mutating classification")
	}
	if (&Request{Op: OpOscapScan}).Mutating() || !(&Request{Op: OpOscapScan, Remediate: true}).Mutating() {
		t.Error("scan without remediation must be read-only, with remediation mutating")
	}
}

func TestValidPackageNameAptMultiarch(t *testing.T) {
	for _, ok := range []string{"libssl3:i386", "libc6:amd64", "libfoo:hurd-i386"} {
		if !ValidPackageName("apt", ok) {
			t.Errorf("apt rejected %q", ok)
		}
		if err := (&Request{Op: OpPkgPatch, Manager: "apt", Kind: KindNamed, Packages: []string{ok}}).Validate(); err != nil {
			t.Errorf("apt request with %q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"libssl3:", ":i386", "a:b:c", "libssl3:I386", "libssl3:i386-", "libssl3:-i386", "openssl-:i386", "evil.deb:i386", "-oFoo:i386", "../x:i386", strings.Repeat("a", maxNameLen) + ":i386"} {
		if ValidPackageName("apt", bad) {
			t.Errorf("apt accepted %q", bad)
		}
	}
	for _, m := range []string{"dnf", "yum", "pacman", "apk", "zypper"} {
		if ValidPackageName(m, "glibc:i686") {
			t.Errorf("%s accepted an arch qualifier", m)
		}
	}
}
