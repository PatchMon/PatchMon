package vuln

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestateFollowsThePackageReport(t *testing.T) {
	rocky := func(name, version string) Package {
		return Package{Name: name, Version: version, PURL: "pkg:rpm/rocky/" + name + "@" + version}
	}
	deb := func(name, version, source, sourceVersion string) Package {
		return Package{Name: name, Version: version, Source: source, SourceVersion: sourceVersion, PURL: "pkg:deb/debian/" + name + "@" + version}
	}
	type report = map[string]reportedPackage
	const gone = "gone"
	cases := []struct {
		name      string
		packages  []Package
		row       vulnRow
		report    report
		newer     bool
		running   string
		status    string
		candidate string
	}{
		{"rpm, offered", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-40.el9_8.7", Status: statusNoFix},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1"}}, false, "", statusFixable, "7.76.1-44.el9_9.1"},
		{"rpm, older than the fix", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNoFix},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1"}}, false, "", statusNotOffered, "7.76.1-44.el9_9.1"},
		{"rpm, epoch decides", []Package{rocky("openssl", "1:3.2.2-6.el9")}, vulnRow{Package: "openssl", Fixed: "1:3.5.10-1.el9_9", Status: statusNoFix},
			report{"openssl": {"1:3.2.2-6.el9", "1:3.5.9-1.el9_9"}}, false, "", statusNotOffered, "1:3.5.9-1.el9_9"},
		{"rpm, no update", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNoFix},
			report{"curl": {"7.76.1-40.el9", ""}}, false, "", statusNotOffered, ""},
		{"rpm, fix of another module stream", []Package{rocky("nodejs", "1:18.20.2-1.module+el9.4.0+1")}, vulnRow{Package: "nodejs", Fixed: "1:20.19.0-1.module+el9.5.0+2", Status: statusNoFix},
			report{"nodejs": {"1:18.20.2-1.module+el9.4.0+1", "1:18.20.8-1.module+el9.5.0+1"}}, false, "", statusNotOffered, "1:18.20.8-1.module+el9.5.0+1"},
		{"nobody has a fix", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Status: statusUnconfirmed},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1"}}, false, "", statusUnconfirmed, "7.76.1-44.el9_9.1"},
		{"patched", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-40.el9_8.7", Candidate: "7.76.1-44.el9_9.1", Status: statusFixable},
			report{"curl": {"7.76.1-44.el9_9.1", ""}}, true, "", gone, ""},
		{"inventory is newer than the report", []Package{rocky("curl", "7.76.1-44.el9_9.1")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNotOffered},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1"}}, false, "", statusNotOffered, ""},
		{"update withdrawn", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-44.el9_9.1", Candidate: "7.76.1-44.el9_9.1", Status: statusFixable},
			report{"curl": {"7.76.1-40.el9", ""}}, true, "", statusNotOffered, ""},
		{"rpm kernel, offered", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusNoFix},
			report{"kernel-core": {"5.14.0-687.el9", "5.14.0-741.37.1.el9_9"}}, false, "", statusFixable, "5.14.0-741.37.1.el9_9"},
		{"rpm kernel, installed", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusFixable},
			report{"kernel-core": {"5.14.0-741.37.1.el9_9", ""}}, true, "5.14.0-687.el9.x86_64", statusRebootRequired, ""},
		{"rpm kernel, rebooted", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusRebootRequired},
			report{"kernel-core": {"5.14.0-741.37.1.el9_9", ""}}, true, "5.14.0-741.37.1.el9_9.x86_64", gone, ""},
		{"old kernel-devel beside the new one", []Package{rocky("kernel-devel", "5.14.0-687.el9"), rocky("kernel-devel", "5.14.0-741.37.1.el9_9")},
			vulnRow{Package: "kernel-devel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusNotOffered}, report{"kernel-devel": {"5.14.0-741.37.1.el9_9", ""}}, false, "", gone, ""},
		{"Ubuntu kernel through its meta package", []Package{deb("linux-image-5.14.0-687.el9", "6.8.0-100.100", "linux-signed", "6.8.0-100.100")},
			vulnRow{Package: "linux-image-5.14.0-687.el9", Source: "kernel", Fixed: "6.8.0-149.149", Status: statusNoFix},
			report{"linux-image-generic": {"6.8.0.100.100", "6.8.0.149.149"}}, false, "", statusFixable, "6.8.0-149.149"},
		{"deb rebuild", []Package{deb("libfoo1", "1.2-3+b1", "foo", "1.2-3")}, vulnRow{Package: "libfoo1", Fixed: "1.2-4", Status: statusNoFix},
			report{"libfoo1": {"1.2-3+b1", "1.2-4+b2"}}, false, "", statusFixable, "1.2-4+b2"},
		{"deb with versions of its own", []Package{deb("dmsetup", "2:1.02.185-2", "lvm2", "2.03.16-2")}, vulnRow{Package: "dmsetup", Fixed: "2.03.16-3", Status: statusNoFix},
			report{"dmsetup": {"2:1.02.185-2", "2:1.02.185-3"}}, false, "", statusUnknown, "2:1.02.185-3"},
		{"deb beside a package with the source's version", []Package{deb("dmsetup", "2:1.02.185-2", "lvm2", "2.03.16-2"), deb("lvm2", "2.03.16-2", "lvm2", "2.03.16-2")},
			vulnRow{Package: "dmsetup", Fixed: "2.03.16-3", Status: statusNoFix},
			report{"dmsetup": {"2:1.02.185-2", "2:1.02.185-3"}, "lvm2": {"2.03.16-2", "2.03.16-3"}}, false, "", statusFixable, "2:1.02.185-3"},
		{"apk", []Package{{Name: "busybox", Version: "1.36.1-r2", PURL: "pkg:apk/alpine/busybox@1.36.1-r2"}}, vulnRow{Package: "busybox", Fixed: "1.36.1_p1-r0", Status: statusNoFix},
			report{"busybox": {"1.36.1-r2", "1.36.1-r20"}}, false, "", statusNotOffered, "1.36.1-r20"},
		{"pacman", []Package{{Name: "curl", Version: "8.9.0-1", PURL: "pkg:alpm/arch/curl@8.9.0-1"}}, vulnRow{Package: "curl", Fixed: "8.9.1-1", Status: statusNoFix},
			report{"curl": {"8.9.0-1", "8.10.0-1"}}, false, "", statusFixable, "8.10.0-1"},
		{"zypper", []Package{{Name: "curl", Version: "8.6.0-150600.2.1", PURL: "pkg:rpm/opensuse/curl@8.6.0-150600.2.1"}}, vulnRow{Package: "curl", Fixed: "0:8.6.0-150600.4.3.1", Status: statusNoFix},
			report{"curl": {"8.6.0-150600.2.1", "8.6.0-150600.4.21.1"}}, false, "", statusFixable, "8.6.0-150600.4.21.1"},
		{"no report and no inventory of updates", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-44.el9", Status: statusNoFix}, nil, false, "", statusUnknown, ""},
		{"no report, offered in the inventory", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-44.el9", Candidate: "7.76.1-44.el9", Status: statusNotOffered}, nil, false, "", statusFixable, "7.76.1-44.el9"},
		{"kernel, no report", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.el9", Status: statusNoFix}, nil, false, "", statusUnknown, ""},
		{"a component of a program", nil, vulnRow{Package: "stdlib", Source: "unmanaged", SourcePkg: "/opt/app", Fixed: "1.25.1", Status: statusFixable}, nil, false, "", statusNotOffered, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.row.Source == "" {
				c.row.Source = "package"
			}
			if c.row.Installed == "" && len(c.packages) > 0 {
				c.row.Installed = c.packages[0].Version
			}
			inv := &Inventory{Packages: c.packages, Kernel: Kernel{Running: "5.14.0-687.el9.x86_64"}}
			if c.running == "" {
				c.running = inv.Kernel.Running
			}
			got := newOffers(inv, &packageReport{newer: c.newer, running: c.running, packages: c.report}).restate([]vulnRow{c.row})
			if len(got) == 0 {
				if c.status != gone {
					t.Fatalf("the CVE is gone, want %s", c.status)
				}
				return
			}
			if got[0].Status != c.status || got[0].Candidate != c.candidate {
				t.Errorf("%s with candidate %q, want %s with %q", got[0].Status, got[0].Candidate, c.status, c.candidate)
			}
		})
	}
}

func TestOurOwnAgentIsKnownByItsHash(t *testing.T) {
	builds := agentBuilds{versions: map[string]string{"aa": "2.2.2"}, newest: "2.2.2"}
	const agent = "/usr/local/bin/patchmon-agent"
	cases := []struct {
		name, path, hash, kind, reported string
		source, title, severity          string
	}{
		{"this server's build", agent, "AA", "go", "2.2.2", sourceAgent, "", ""},
		{"this server's build elsewhere", "/opt/agent", "aa", "go", "2.2.2", sourceAgent, "", ""},
		{"an older agent", agent, "bb", "go", "2.2.1", sourceAgentUpdate, unknownAgentTitle(agent), "low"},
		{"another program in its place", agent, "bb", "go", "2.2.2", "unmanaged", unknownAgentTitle(agent), "medium"},
		{"no hash", agent, "", "go", "2.2.2", "unmanaged", unknownAgentTitle(agent), "medium"},
		{"only the name", "/tmp/patchmon-agent", "bb", "go", "2.2.1", "unmanaged", unmanagedTitle("/tmp/patchmon-agent"), "medium"},
		{"in a container", agent, "bb", "container", "2.2.1", "unmanaged", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inv := &Inventory{AgentVersion: c.reported, Unmanaged: []Unmanaged{{Path: c.path, SHA256: c.hash, Kind: c.kind}}}
			rows := []vulnRow{{CVE: "CVE-1", Package: "stdlib", SourcePkg: c.path, Source: "unmanaged", Status: statusNotOffered}}
			builds.mark(inv, rows)
			if rows[0].Source != c.source {
				t.Errorf("source %s, want %s", rows[0].Source, c.source)
			}
			title, severity := "", ""
			for _, f := range builds.review(inv, buildFindings(inv, rows, time.Now())) {
				if f.Kind == "unmanaged" {
					title, severity = f.Title, f.Severity
				}
			}
			if title != c.title || severity != c.severity {
				t.Errorf("finding %q (%s), want %q (%s)", title, severity, c.title, c.severity)
			}
		})
	}
}

func TestAgentBuildsAreTheOnesThisServerOffers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_BINARIES_DIR", dir)
	knownBuilds.Lock()
	saved := knownBuilds.agentBuilds
	knownBuilds.agentBuilds = agentBuilds{}
	knownBuilds.Unlock()
	t.Cleanup(func() {
		knownBuilds.Lock()
		defer knownBuilds.Unlock()
		knownBuilds.agentBuilds = saved
	})
	if err := os.WriteFile(filepath.Join(dir, "patchmon-agent-linux-amd64"), []byte("agent"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := readAgentBuilds(t.Context())
	const sum = "d4f0bc5a29de06b510f9aa428f1eedba926012b591fef7a518e776a7c9bd1824"
	if !b.known(Unmanaged{SHA256: sum}) || b.known(Unmanaged{SHA256: "00"}) || b.known(Unmanaged{}) {
		t.Errorf("builds %v", b.versions)
	}
}
