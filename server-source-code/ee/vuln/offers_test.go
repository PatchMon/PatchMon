package vuln

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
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
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1", ""}}, false, "", statusFixable, "7.76.1-44.el9_9.1"},
		{"rpm, older than the fix", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNoFix},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1", ""}}, false, "", statusNotOffered, "7.76.1-44.el9_9.1"},
		{"rpm, epoch decides", []Package{rocky("openssl", "1:3.2.2-6.el9")}, vulnRow{Package: "openssl", Fixed: "1:3.5.10-1.el9_9", Status: statusNoFix},
			report{"openssl": {"1:3.2.2-6.el9", "1:3.5.9-1.el9_9", ""}}, false, "", statusNotOffered, "1:3.5.9-1.el9_9"},
		{"rpm, no update", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNoFix},
			report{"curl": {"7.76.1-40.el9", "", ""}}, false, "", statusNotOffered, ""},
		{"rpm, fix of another module stream", []Package{rocky("nodejs", "1:18.20.2-1.module+el9.4.0+1")}, vulnRow{Package: "nodejs", Fixed: "1:20.19.0-1.module+el9.5.0+2", Status: statusNoFix},
			report{"nodejs": {"1:18.20.2-1.module+el9.4.0+1", "1:18.20.8-1.module+el9.5.0+1", ""}}, false, "", statusNotOffered, "1:18.20.8-1.module+el9.5.0+1"},
		{"nobody has a fix", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Status: statusUnconfirmed},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1", ""}}, false, "", statusUnconfirmed, "7.76.1-44.el9_9.1"},
		{"patched", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-40.el9_8.7", Candidate: "7.76.1-44.el9_9.1", Status: statusFixable},
			report{"curl": {"7.76.1-44.el9_9.1", "", ""}}, true, "", gone, ""},
		{"inventory is newer than the report", []Package{rocky("curl", "7.76.1-44.el9_9.1")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-50.el9", Status: statusNotOffered},
			report{"curl": {"7.76.1-40.el9", "7.76.1-44.el9_9.1", ""}}, false, "", statusNotOffered, ""},
		{"update withdrawn", []Package{rocky("curl", "7.76.1-40.el9")}, vulnRow{Package: "curl", Fixed: "0:7.76.1-44.el9_9.1", Candidate: "7.76.1-44.el9_9.1", Status: statusFixable},
			report{"curl": {"7.76.1-40.el9", "", ""}}, true, "", statusNotOffered, ""},
		{"rpm kernel, offered", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusNoFix},
			report{"kernel-core": {"5.14.0-687.el9", "5.14.0-741.37.1.el9_9", ""}}, false, "", statusFixable, "5.14.0-741.37.1.el9_9"},
		{"rpm kernel, installed", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusFixable},
			report{"kernel-core": {"5.14.0-741.37.1.el9_9", "", ""}}, true, "5.14.0-687.el9.x86_64", statusRebootRequired, ""},
		{"rpm kernel, rebooted", []Package{rocky("kernel-core", "5.14.0-687.el9")}, vulnRow{Package: "kernel-core", Source: "kernel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusRebootRequired},
			report{"kernel-core": {"5.14.0-741.37.1.el9_9", "", ""}}, true, "5.14.0-741.37.1.el9_9.x86_64", gone, ""},
		{"old kernel-devel beside the new one", []Package{rocky("kernel-devel", "5.14.0-687.el9"), rocky("kernel-devel", "5.14.0-741.37.1.el9_9")},
			vulnRow{Package: "kernel-devel", Fixed: "0:5.14.0-741.37.1.el9_9", Status: statusNotOffered}, report{"kernel-devel": {"5.14.0-741.37.1.el9_9", "", ""}}, false, "", gone, ""},
		{"Ubuntu kernel through its meta package", []Package{deb("linux-image-6.8.0-100-generic", "6.8.0-100.100", "linux-signed", "6.8.0-100.100")},
			vulnRow{Package: "linux-image-6.8.0-100-generic", Source: "kernel", Fixed: "6.8.0-149.149", Status: statusNoFix},
			report{"linux-image-generic": {"6.8.0.100.100", "6.8.0.149.149", ""}}, false, "6.8.0-100-generic", statusFixable, "6.8.0-149.149"},
		{"deb rebuild", []Package{deb("libfoo1", "1.2-3+b1", "foo", "1.2-3")}, vulnRow{Package: "libfoo1", Fixed: "1.2-4", Status: statusNoFix},
			report{"libfoo1": {"1.2-3+b1", "1.2-4+b2", ""}}, false, "", statusFixable, "1.2-4+b2"},
		{"deb with versions of its own", []Package{deb("dmsetup", "2:1.02.185-2", "lvm2", "2.03.16-2")}, vulnRow{Package: "dmsetup", Fixed: "2.03.16-3", Status: statusNoFix},
			report{"dmsetup": {"2:1.02.185-2", "2:1.02.185-3", ""}}, false, "", statusUnknown, "2:1.02.185-3"},
		{"deb beside a package with the source's version", []Package{deb("dmsetup", "2:1.02.185-2", "lvm2", "2.03.16-2"), deb("lvm2", "2.03.16-2", "lvm2", "2.03.16-2")},
			vulnRow{Package: "dmsetup", Fixed: "2.03.16-3", Status: statusNoFix},
			report{"dmsetup": {"2:1.02.185-2", "2:1.02.185-3", ""}, "lvm2": {"2.03.16-2", "2.03.16-3", ""}}, false, "", statusFixable, "2:1.02.185-3"},
		{"deb, held", []Package{{Name: "curl", Version: "7.81.0-1", PURL: "pkg:deb/ubuntu/curl@7.81.0-1", Held: true}}, vulnRow{Package: "curl", Fixed: "7.81.0-2", Candidate: "7.81.0-2", Status: statusFixable},
			report{"curl": {"7.81.0-1", "", ""}}, true, "", statusNotOffered, ""},
		{"apk", []Package{{Name: "busybox", Version: "1.36.1-r2", PURL: "pkg:apk/alpine/busybox@1.36.1-r2"}}, vulnRow{Package: "busybox", Fixed: "1.36.1_p1-r0", Status: statusNoFix},
			report{"busybox": {"1.36.1-r2", "1.36.1-r20", ""}}, false, "", statusNotOffered, "1.36.1-r20"},
		{"pacman", []Package{{Name: "curl", Version: "8.9.0-1", PURL: "pkg:alpm/arch/curl@8.9.0-1"}}, vulnRow{Package: "curl", Fixed: "8.9.1-1", Status: statusNoFix},
			report{"curl": {"8.9.0-1", "8.10.0-1", ""}}, false, "", statusFixable, "8.10.0-1"},
		{"zypper", []Package{{Name: "curl", Version: "8.6.0-150600.2.1", PURL: "pkg:rpm/opensuse/curl@8.6.0-150600.2.1"}}, vulnRow{Package: "curl", Fixed: "0:8.6.0-150600.4.3.1", Status: statusNoFix},
			report{"curl": {"8.6.0-150600.2.1", "8.6.0-150600.4.21.1", ""}}, false, "", statusFixable, "8.6.0-150600.4.21.1"},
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
				c.row.Installed, c.row.SourcePkg = c.packages[0].Version, c.packages[0].Source
			}
			inv := &Inventory{Packages: c.packages, Kernel: Kernel{Running: "5.14.0-687.el9.x86_64"}}
			if strings.HasSuffix(c.running, "-generic") {
				inv.Kernel.Running = c.running
			}
			if c.running == "" {
				c.running = inv.Kernel.Running
			}
			got := newOffers(inv, &packageReport{newer: c.newer, running: c.running, packages: c.report}, priorKernel{}).restate([]vulnRow{c.row})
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
		{"an older agent", agent, "bb", "go", "2.2.1", sourceAgentUpdate, "", ""},
		{"an agent without a version", agent, "bb", "go", "", "unmanaged", unknownAgentTitle(agent), "medium"},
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

// The packages are from Ubuntu 24.04, Debian 12 and Rocky 9.
func TestACVEOnlyDisappearsWhenItsFixIsInstalled(t *testing.T) {
	type version struct{ own, source string }
	cases := []struct {
		name, source string
		installed    version
		between      version
		fixed        version
		later        version
		proof        bool
	}{
		{"libldb2", "samba", version{"2:2.8.0+samba4.19.5+dfsg-4ubuntu9", "2:4.19.5+dfsg-4ubuntu9"}, version{"2:2.8.0+samba4.19.5+dfsg-4ubuntu9.1", "2:4.19.5+dfsg-4ubuntu9.1"},
			version{"2:2.8.0+samba4.19.5+dfsg-4ubuntu9.2", "2:4.19.5+dfsg-4ubuntu9.2"}, version{"2:2.8.0+samba4.19.5+dfsg-4ubuntu9.12", "2:4.19.5+dfsg-4ubuntu9.12"}, true},
		{"telnet", "inetutils", version{"0.17+2.5-3ubuntu4", "2:2.5-3ubuntu4"}, version{"0.17+2.5-3ubuntu4.1", "2:2.5-3ubuntu4.1"}, version{"0.17+2.5-3ubuntu4.2", "2:2.5-3ubuntu4.2"},
			version{"0.17+2.5-4", "2:2.5-4"}, true},
		{"bsdutils", "util-linux", version{"1:2.39.3-9ubuntu6", "2.39.3-9ubuntu6"}, version{"1:2.39.3-9ubuntu6.1", "2.39.3-9ubuntu6.1"}, version{"1:2.39.3-9ubuntu6.2", "2.39.3-9ubuntu6.2"},
			version{"1:2.39.3-9ubuntu6.7", "2.39.3-9ubuntu6.7"}, true},
		{"libcap2", "libcap2", version{"1:2.66-4+b1", "1:2.66-4"}, version{"1:2.66-4+b2", "1:2.66-4"}, version{"1:2.66-4+deb12u3+b1", "1:2.66-4+deb12u3"}, version{"1:2.66-5", "1:2.66-5"}, true},
		{"dmsetup", "lvm2", version{"2:1.02.185-3ubuntu3", "2.03.16-3ubuntu3"}, version{"2:1.02.185-3ubuntu3.1", "2.03.16-3ubuntu3.1"}, version{"2:1.02.185-3ubuntu3.2", "2.03.16-3ubuntu3.2"},
			version{"2:1.02.196-1", "2.03.22-1"}, false},
		{"gcc", "gcc-defaults", version{"4:13.2.0-7ubuntu1", "1.214ubuntu1"}, version{"4:13.2.0-7ubuntu2", "1.214ubuntu2"}, version{"4:13.2.0-7ubuntu3", "1.214ubuntu3"}, version{"4:14.1.0-1", "1.220"}, false},
		{"openssl", "openssl", version{"3.0.13-0ubuntu3", "3.0.13-0ubuntu3"}, version{"3.0.13-0ubuntu3.1", "3.0.13-0ubuntu3.1"}, version{"3.0.13-0ubuntu3.2", "3.0.13-0ubuntu3.2"}, version{"3.0.14-1", "3.0.14-1"}, true},
		{"perl-Errno", "perl", version{"1.30-480.el9", ""}, version{"1.30-480.el9_1", ""}, version{"1.30-481.el9", ""}, version{"1.30-483.el9", ""}, true},
		{"perl-libs", "perl", version{"4:5.32.1-480.el9", ""}, version{"4:5.32.1-480.el9_1", ""}, version{"4:5.32.1-481.el9", ""}, version{"4:5.32.1-483.el9", ""}, true},
	}
	for _, c := range cases {
		fixedIn, purl := c.fixed.source, "pkg:deb/ubuntu/"
		if c.fixed.source == "" {
			fixedIn, purl = c.fixed.own, "pkg:rpm/rocky/"
		}
		// A package beside it that has the version of the source, and is updated first.
		beside := c.source + "-tools"
		inv := func(pending PendingFix) *Inventory {
			pkgs := []Package{{Name: c.name, Version: c.installed.own, Source: c.source, SourceVersion: c.installed.source, PURL: purl + c.name + "@" + c.installed.own}}
			if c.installed.source != "" {
				pkgs = append(pkgs, Package{Name: beside, Version: c.installed.source, Source: c.source, SourceVersion: c.installed.source, PURL: purl + beside + "@" + c.installed.source})
			}
			return &Inventory{Packages: pkgs, PendingFixCVEs: []PendingFix{pending}}
		}
		for _, named := range []bool{false, true} {
			pending := PendingFix{Package: c.name, CandidateVersion: c.fixed.own}
			hit := cachedHit{ID: "CVE-2026-1", Fixed: []string{fixedIn}}
			if named {
				pending.CVEs, hit.Fixed = []string{"CVE-2026-1"}, nil
			}
			i := inv(pending)
			items := planItems(i)
			rows := classify(items, map[string][]cachedHit{items[0].key: {hit}}, "", nil)
			if len(rows) == 0 || rows[0].Package != c.name {
				t.Fatalf("%s: rows %+v", c.name, rows)
			}
			for what, state := range map[string]struct {
				installed version
				fixed     bool
			}{"unchanged": {c.installed, false}, "partly updated": {c.between, false}, "fixed": {c.fixed, true}, "newer": {c.later, true}} {
				for _, legacy := range []bool{false, true} {
					row := rows[0]
					row.offered = ""
					if legacy {
						row.Candidate, row.Status = c.fixed.own, statusFixable
						if named {
							row.Fixed = c.fixed.own
						}
					}
					report := &packageReport{newer: true, packages: map[string]reportedPackage{c.name: {current: state.installed.own}, beside: {current: c.later.source}}}
					left := newOffers(i, report, priorKernel{}).restate([]vulnRow{row})
					gone := len(left) == 0
					if gone && !state.fixed {
						t.Errorf("%s, %s (named %v, legacy %v): the CVE is gone at %s, fixed in %s", c.name, what, named, legacy, state.installed.own, c.fixed.own)
					}
					if !gone && state.fixed && (c.proof || named) {
						t.Errorf("%s, %s (named %v, legacy %v): the CVE stays: %+v", c.name, what, named, legacy, left[0])
					}
					if !gone && state.fixed && left[0].Status != statusUnknown {
						t.Errorf("%s, %s: an update that proves nothing is %s", c.name, what, left[0].Status)
					}
				}
			}
		}
	}
}

func TestAnUpdateThatAptKeepsBackStaysOffered(t *testing.T) {
	inv := &Inventory{Packages: []Package{{Name: "apt", Version: "2.4.11", PURL: "pkg:deb/ubuntu/apt@2.4.11"}}, PendingFixCVEs: []PendingFix{{Package: "apt", CandidateVersion: "2.4.15"}}}
	row := vulnRow{Package: "apt", Source: "package", Installed: "2.4.11", Fixed: "2.4.12", Status: statusNotOffered}
	for _, newer := range []bool{false, true} {
		got := newOffers(inv, &packageReport{newer: newer, packages: map[string]reportedPackage{"apt": {current: "2.4.11"}}}, priorKernel{}).restate([]vulnRow{row})
		if len(got) != 1 || got[0].Status != statusFixable || got[0].Candidate != "2.4.15" {
			t.Errorf("newer %v: %+v", newer, got)
		}
	}
}

func TestAManagerOnAMacOffersAnApplication(t *testing.T) {
	report := &packageReport{packages: map[string]reportedPackage{
		"google-chrome": {"131.0", "132.0.6834.83,abc", "cask"}, "firefox": {"130.0", "131.0", "formula"}, "Xcode": {"16.0", "16.2", "app-store"},
		"macOS Tahoe 26.7-25H1": {"26.6", "26.7", "macos-update"}, "slack (cask)": {"4.1", "4.2", "cask"}, "zoom": {"6.0", "latest", "cask"}}}
	for app, c := range map[string]struct{ fixed, status string }{
		"Google Chrome": {"132.0.6834.83", statusFixable}, "Firefox": {"131.0", statusNotOffered}, "Xcode": {"16.1", statusFixable}, "macOS": {"26.7", statusFixable},
		"Slack": {"4.3", statusNotOffered}, "Zoom": {"6.1", statusNotOffered},
	} {
		got := newOffers(&Inventory{}, report, priorKernel{}).restate([]vulnRow{{Package: app, Source: "application", Fixed: c.fixed, Status: statusFixable}})
		if len(got) != 1 || got[0].Status != c.status {
			t.Errorf("%s: %+v, want %s", app, got, c.status)
		}
		if canPatch(got[0].Source, got[0].Status) {
			t.Errorf("%s cannot be patched from PatchMon", app)
		}
	}
}

func TestAlpmCompareIsVercmp(t *testing.T) {
	raw, err := os.ReadFile("testdata/vercmp.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(raw)) {
		f := strings.Fields(line)
		want, err := strconv.Atoi(f[2])
		if err != nil {
			t.Fatal(err)
		}
		if got := compareVersions("alpm", f[0], f[1]); got != want {
			t.Errorf("%s against %s: %d, vercmp says %d", f[0], f[1], got, want)
		}
		n++
	}
	if n != 576 {
		t.Errorf("%d pairs", n)
	}
}

func TestFixStateOfEveryStatus(t *testing.T) {
	for status, want := range map[string]string{statusFixable: FixAvailable, statusRebootRequired: FixRestartRequired, statusNotOffered: FixNotInRepositories,
		statusNoFix: FixNone, statusUnknown: FixUnknown, statusUnconfirmed: FixUnknown, "": FixUnknown} {
		if got := FixState(status); got != want {
			t.Errorf("%s: %s, want %s", status, got, want)
		}
	}
}

func TestKernelUpdatesThatAptKeepsBackStayOffered(t *testing.T) {
	cases := map[string]struct {
		running, image, installed, source string
		meta, metaInstalled, metaOffered  string
		fixed, candidate                  string
	}{
		"Ubuntu":      {"6.8.0-31-virtual", "linux-image-6.8.0-31-virtual", "6.8.0-31.31", "6.8.0-31.31", "linux-image-virtual", "6.8.0-31.31", "6.8.0-163.163", "6.8.0-100.100", "6.8.0-163.163"},
		"older meta":  {"5.15.0-25-generic", "linux-image-5.15.0-25-generic", "5.15.0-25.25", "5.15.0-25.25", "linux-image-generic", "5.15.0.25.27", "5.15.0.119.119", "5.15.0-100.110", "5.15.0-119.119"},
		"Debian":      {"6.1.0-18-amd64", "linux-image-6.1.0-18-amd64", "6.1.76-1", "6.1.76+1", "linux-image-amd64", "6.1.76-1", "6.1.140-1", "6.1.140+1", "6.1.140-1"},
		"Debian, own": {"6.1.0-18-amd64", "linux-image-6.1.0-18-amd64", "6.1.76-1", "6.1.76+1", "linux-image-amd64", "6.1.76-1", "6.1.140-1", "6.1.140-1", "6.1.140-1"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			key := "pkg:deb/x/" + c.image + "@" + c.installed
			inv := &Inventory{Kernel: Kernel{Running: c.running, Installed: []string{c.running}},
				Packages: []Package{{Name: c.image, Version: c.installed, Source: "linux-signed", SourceVersion: c.source, PURL: key},
					{Name: c.meta, Version: c.metaInstalled, Source: "linux-meta", SourceVersion: c.metaInstalled, PURL: "pkg:deb/x/" + c.meta + "@" + c.metaInstalled}},
				PendingFixCVEs: []PendingFix{{Package: c.meta, CandidateVersion: c.metaOffered}}}
			scan := func() vulnRow {
				rows := classify(planItems(inv), map[string][]cachedHit{key: {{ID: "CVE-2026-1", Fixed: []string{c.fixed}}}}, "", nil)
				if len(rows) != 1 {
					t.Fatalf("rows %+v", rows)
				}
				return rows[0]
			}
			report := func(newer bool, running string, packages map[string]reportedPackage) []vulnRow {
				return newOffers(inv, &packageReport{newer: newer, running: running, packages: packages}, priorKernel{}).restate([]vulnRow{scan()})
			}
			unchanged := map[string]reportedPackage{c.image: {current: c.installed}, c.meta: {current: c.metaInstalled}}
			for _, newer := range []bool{false, true} {
				if got := report(newer, c.running, unchanged); len(got) != 1 || got[0].Status != statusFixable || got[0].Candidate != c.candidate {
					t.Errorf("newer %v: %+v", newer, got)
				}
			}
			newRelease := series(c.running) + ".999-9" + releaseKind.FindString(c.running)
			newImage := "linux-image-" + newRelease
			updated := map[string]reportedPackage{c.image: {current: c.installed}, newImage: {current: c.candidate}, c.meta: {current: c.metaOffered}}
			if got := report(true, c.running, updated); len(got) != 1 || got[0].Status != statusRebootRequired {
				t.Errorf("installed: %+v", got)
			}
			if got := report(true, newRelease, updated); len(got) != 0 {
				t.Errorf("restarted: %+v", got)
			}
			inv.Packages[1].Held = true
			if got := scan(); got.Status != statusNotOffered || got.Candidate != "" {
				t.Errorf("held, after a scan: %+v", got)
			}
			for _, newer := range []bool{false, true} {
				if got := report(newer, c.running, unchanged); len(got) != 1 || got[0].Status != statusNotOffered {
					t.Errorf("held, newer %v: %+v", newer, got)
				}
			}
		})
	}
}

func TestAProxmoxKernelThatAptKeepsBackStaysOffered(t *testing.T) {
	inv := &Inventory{Packages: []Package{{Name: "proxmox-kernel-6.8", Version: "6.8.4-2", Source: "proxmox-kernel-6.8", SourceVersion: "6.8.4-2", PURL: "pkg:deb/debian/proxmox-kernel-6.8@6.8.4-2"}},
		PendingFixCVEs: []PendingFix{{Package: "proxmox-kernel-6.8", CandidateVersion: "6.8.12-15"}}}
	row := vulnRow{Package: "proxmox-kernel-6.8", Source: "package", Installed: "6.8.4-2", Fixed: "6.8.12-1", Candidate: "6.8.12-15", Status: statusFixable}
	got := newOffers(inv, &packageReport{newer: true, packages: map[string]reportedPackage{"proxmox-kernel-6.8": {current: "6.8.4-2"}}}, priorKernel{}).restate([]vulnRow{row})
	if len(got) != 1 || got[0].Status != statusFixable {
		t.Errorf("%+v", got)
	}
}

func TestAFixThatOnlyAChangelogNamesStaysKnown(t *testing.T) {
	inv := &Inventory{Packages: []Package{{Name: "dmsetup", Version: "2:1.02.185-2", Source: "lvm2", SourceVersion: "2.03.16-2", PURL: "pkg:deb/debian/lvm2@2.03.16-2"}}}
	rows := []vulnRow{{Package: "dmsetup", Source: "package", Installed: "2.03.16-2", Candidate: "2:1.02.185-3", Status: statusFixable}}
	report := &packageReport{newer: true, packages: map[string]reportedPackage{"dmsetup": {current: "2:1.02.185-2"}}}
	for range 3 {
		if rows = newOffers(inv, report, priorKernel{}).restate(rows); len(rows) != 1 || rows[0].Status != statusUnknown {
			t.Fatalf("%+v", rows)
		}
	}
}
