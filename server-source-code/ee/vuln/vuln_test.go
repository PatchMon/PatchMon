package vuln

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

func TestDpkgCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"3.0.13-0ubuntu3.4", "3.0.13-0ubuntu3.16", -1},
		{"1:2.0", "3.0", 1},
		{"1.0~rc1", "1.0", -1},
		{"2.8.4ubuntu0.1", "2.8.4", 1},
		{"6.8.0-142.142", "6.8.0-142.142", 0},
		{"1.2.10", "1.2.9", 1},
		{"4.0.1really4.0.1-0ubuntu0.24.04.9", "4.0.1really4.0.1-0ubuntu0.24.04.10", -1},
	}
	for _, c := range cases {
		if got := dpkgCompare(c.a, c.b); got != c.want {
			t.Errorf("dpkgCompare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestRpmCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0-1.el9", "1.0-2.el9", -1},
		{"1:1.0-1", "2.0-1", 1},
		{"5.14.0-427.13.1.el9_4", "5.14.0-427.el9", 1},
		{"1.0~beta-1", "1.0-1", -1},
		{"2.0a-1", "2.0-1", 1},
	}
	for _, c := range cases {
		if got := rpmCompare(c.a, c.b); got != c.want {
			t.Errorf("rpmCompare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestParsePURL(t *testing.T) {
	n, v := parsePURL("pkg:golang/golang.org/x/text@v0.3.7")
	if n != "golang.org/x/text" || v != "v0.3.7" {
		t.Fatalf("golang purl: %q %q", n, v)
	}
	n, v = parsePURL("pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?arch=arm64&distro=noble")
	if n != "libssl3t64" || v != "3.0.13-0ubuntu3.4" {
		t.Fatalf("deb purl: %q %q", n, v)
	}
}

func testInventory() *Inventory {
	last := time.Now().Add(-200 * 24 * time.Hour).UTC().Format(time.RFC3339)
	return &Inventory{
		Schema: 1,
		OS:     OSInfo{ID: "ubuntu", VersionID: "24.04", Codename: "noble", Family: "debian"},
		Kernel: Kernel{Running: "6.8.0-100-generic", Installed: []string{"6.8.0-100-generic", "6.8.0-142-generic"}, RebootRequired: true},
		Packages: []Package{
			{Name: "openssh-server", Version: "1:9.6p1-3ubuntu13.5", Source: "openssh", PURL: "pkg:deb/ubuntu/openssh-server@1:9.6p1-3ubuntu13.5?distro=noble"},
			{Name: "libssl3t64", Version: "3.0.13-0ubuntu3.4", Source: "openssl", PURL: "pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?distro=noble"},
			{Name: "linux-image-6.8.0-100-generic", Version: "6.8.0-100.100", Source: "linux-signed", PURL: "pkg:deb/ubuntu/linux-image-6.8.0-100-generic@6.8.0-100.100"},
			{Name: "linux-image-6.8.0-142-generic", Version: "6.8.0-142.142", Source: "linux-signed", PURL: "pkg:deb/ubuntu/linux-image-6.8.0-142-generic@6.8.0-142.142"},
			{Name: "linux-headers-6.8.0-100-generic", Version: "6.8.0-100.100", Source: "linux", PURL: "pkg:deb/ubuntu/linux-headers-6.8.0-100-generic@6.8.0-100.100"},
			{Name: "nginx", Version: "1.24.0-2ubuntu7", Source: "nginx", PURL: "pkg:deb/ubuntu/nginx@1.24.0-2ubuntu7"},
			{Name: "linux-libc-dev", Version: "6.8.0-100.100", Source: "linux", PURL: "pkg:deb/ubuntu/linux-libc-dev@6.8.0-100.100"},
		},
		PendingFixCVEs: []PendingFix{{Package: "libssl3t64", CandidateVersion: "3.0.13-0ubuntu3.16", CVEs: []string{"CVE-2026-0002"}}},
		Unmanaged:      []Unmanaged{{Path: "/usr/local/bin/demo", PID: 42, Process: "demo", Kind: "go", PURLs: []string{"pkg:golang/golang.org/x/text@v0.3.7"}}},
		Listening: []Listener{
			{Proto: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd", Package: "openssh-server", Public: true},
			{Proto: "tcp", Address: "0.0.0.0", Port: 8088, Process: "demo", PID: 42, Public: true},
			{Proto: "tcp", Address: "127.0.0.1", Port: 5432, Process: "postgres", Package: "postgresql-16", Public: false},
		},
		Firewall: Firewall{Backend: "none", DefaultInbound: "unknown"},
		Users: []User{
			{Name: "root", UID: 0, Shell: "/bin/bash", Password: "locked", Sudo: true},
			{Name: "toor", UID: 0, Shell: "/bin/bash", Password: "set"},
			{Name: "emptypw", UID: 1001, Shell: "/bin/bash", Password: "empty"},
			{Name: "ops", UID: 1002, Shell: "/bin/bash", Password: "set", Sudo: true},
			{Name: "old", UID: 1003, Shell: "/bin/bash", Password: "set", LastLogin: &last},
			{Name: "daemon", UID: 1, Shell: "/usr/sbin/nologin", Password: "empty"},
		},
		Websites: []Website{{Server: "nginx", ServerVersion: "1.24.0", ServerNames: []string{"example.test"}, TLS: &TLSInfo{CertPath: "/etc/ssl/x.crt", NotAfter: time.Now().Add(5 * 24 * time.Hour).UTC().Format(time.RFC3339)}}},
	}
}

func TestPlanItems(t *testing.T) {
	items := planItems(testInventory())
	roles := map[string]itemRole{}
	for _, it := range items {
		roles[it.pkg] = it.role
	}
	if roles["linux-image-6.8.0-100-generic"] != roleKernelRunning || roles["linux-image-6.8.0-142-generic"] != roleKernelNewest {
		t.Fatalf("kernel roles: %+v", roles)
	}
	for _, n := range []string{"linux-headers-6.8.0-100-generic", "linux-libc-dev"} {
		if _, ok := roles[n]; ok {
			t.Fatalf("%s must not be matched", n)
		}
	}
	if roles["golang.org/x/text"] != roleUnmanaged {
		t.Fatal("unmanaged go module missing")
	}
	for _, it := range items {
		if it.kind == "cpe" {
			t.Fatalf("packaged nginx must not be matched by CPE: %+v", it)
		}
		if it.pkg == "openssh-server" && !it.exposed {
			t.Fatal("sshd listens publicly with no firewall, so openssh-server is exposed")
		}
		if it.pkg == "golang.org/x/text" && !it.exposed {
			t.Fatal("demo listens publicly by pid, so its modules are exposed")
		}
	}
}

func TestClassify(t *testing.T) {
	inv := testInventory()
	items := planItems(inv)
	hits := map[string][]cachedHit{
		"pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?distro=noble": {
			{ID: "CVE-2026-1", Fixed: []string{"3.0.13-0ubuntu3.16"}},
			{ID: "CVE-2026-3", Fixed: []string{"3.0.13-0ubuntu3.99"}},
			{ID: "CVE-2026-4"},
		},
		"pkg:deb/ubuntu/linux-image-6.8.0-100-generic@6.8.0-100.100": {{ID: "CVE-2026-10", Fixed: []string{"6.8.0-120.120"}}, {ID: "CVE-2026-11"}},
		"pkg:deb/ubuntu/linux-image-6.8.0-142-generic@6.8.0-142.142": {{ID: "CVE-2026-11"}},
		"pkg:golang/golang.org/x/text@v0.3.7":                        {{ID: "CVE-2022-32149", Fixed: []string{"0.3.8"}}},
	}
	rows := classify(items, hits, "6.8.0-142.142")
	got := map[string]string{}
	for _, r := range rows {
		got[r.CVE] = r.Status
	}
	want := map[string]string{
		"CVE-2026-1":     statusFixable,
		"CVE-2026-0002":  statusFixable,
		"CVE-2026-3":     statusNoFix,
		"CVE-2026-4":     statusUnconfirmed,
		"CVE-2026-10":    statusRebootRequired,
		"CVE-2026-11":    statusUnconfirmed,
		"CVE-2022-32149": statusFixable,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: got %q want %q", k, got[k], v)
		}
	}
}

func TestKernelCandidateFromMeta(t *testing.T) {
	inv := testInventory()
	inv.Kernel = Kernel{Running: "6.8.0-100-generic", Installed: []string{"6.8.0-100-generic"}}
	inv.PendingFixCVEs = append(inv.PendingFixCVEs, PendingFix{Package: "linux-image-virtual", CandidateVersion: "6.8.0.149.149"})
	items := planItems(inv)
	hits := map[string][]cachedHit{"pkg:deb/ubuntu/linux-image-6.8.0-100-generic@6.8.0-100.100": {{ID: "CVE-2026-20", Fixed: []string{"6.8.0-149.149"}}}}
	for _, r := range classify(items, hits, "") {
		if r.CVE == "CVE-2026-20" {
			if r.Status != statusFixable || r.Candidate != "6.8.0-149.149" {
				t.Fatalf("kernel fix through the meta package: %+v", r)
			}
			return
		}
	}
	t.Fatal("kernel CVE missing")
}

func TestFindings(t *testing.T) {
	inv := testInventory()
	fs := buildFindings(inv, nil, time.Now())
	refs := map[string]string{}
	for _, f := range fs {
		refs[f.Kind+":"+f.Ref] = f.Severity
	}
	want := map[string]string{
		"firewall:inactive":             "high",
		"user:toor:uid0":                "critical",
		"user:emptypw:empty_password":   "critical",
		"user:ops:unused_admin":         "medium",
		"user:old:stale":                "low",
		"port:tcp/8088":                 "medium",
		"website:/etc/ssl/x.crt":        "high",
		"unmanaged:/usr/local/bin/demo": "low",
		"kernel:reboot":                 "medium",
	}
	for k, v := range want {
		if refs[k] != v {
			t.Errorf("%s: got %q want %q (all: %v)", k, refs[k], v, refs)
		}
	}
	if _, ok := refs["user:daemon:empty_password"]; ok {
		t.Error("nologin accounts with no password are not a finding")
	}
	if _, ok := refs["port:tcp/22"]; ok {
		t.Error("ssh on 22 from a package is not a port finding")
	}
}

func TestReachableWithFirewall(t *testing.T) {
	fw := Firewall{Backend: "ufw", Active: true, DefaultInbound: "deny", Rules: []FirewallRule{{Port: "22", Action: "allow"}}}
	if !reachable(fw, Listener{Port: 22, Public: true}) {
		t.Error("22 is allowed")
	}
	if reachable(fw, Listener{Port: 8088, Public: true}) {
		t.Error("8088 is blocked by default deny")
	}
	if reachable(Firewall{}, Listener{Port: 8088, Public: false}) {
		t.Error("loopback is never reachable")
	}
}

func TestHostRisk(t *testing.T) {
	rows := []vulnRow{{CVE: "A", Exposed: true}, {CVE: "B"}}
	info := map[string]cveInfo{"A": {Severity: "critical", KEV: true, EPSS: 0.9}, "B": {Severity: "low"}}
	r := hostRisk(rows, info, true)
	if r <= 50 || r > 100 {
		t.Fatalf("risk %v out of expected range", r)
	}
	if hostRisk(nil, nil, false) != 0 {
		t.Fatal("no CVEs is zero risk")
	}
	if fleetRisk([]float64{100, 0}) != 80 {
		t.Fatalf("fleet risk %v", fleetRisk([]float64{100, 0}))
	}
}

func TestSourceVersionPURL(t *testing.T) {
	inv := testInventory()
	inv.Packages = []Package{{Name: "telnet", Version: "0.17+2.5-3ubuntu4.2", Source: "inetutils", SourceVersion: "2:2.5-3ubuntu4.2", PURL: "pkg:deb/ubuntu/telnet@0.17%2B2.5-3ubuntu4.2?arch=arm64&distro=noble"}}
	items := planItems(inv)
	if len(items) == 0 || items[0].key != "pkg:deb/ubuntu/telnet@2:2.5-3ubuntu4.2?arch=arm64&distro=noble" || items[0].installed != "2:2.5-3ubuntu4.2" {
		t.Fatalf("got %+v", items)
	}
}

func TestActionNewCVEsAreDistinct(t *testing.T) {
	cand := "1.1"
	rows := []db.ListAllHostVulnerabilitiesRow{
		{HostID: "h", Hostname: "h", CveID: "CVE-1", PackageName: "a", SourcePackage: "a", Source: "package", Status: statusFixable, Severity: "high", CandidateVersion: &cand},
		{HostID: "h", Hostname: "h", CveID: "CVE-1", PackageName: "b", SourcePackage: "b", Source: "package", Status: statusFixable, Severity: "high", CandidateVersion: &cand},
		{HostID: "h", Hostname: "h", CveID: "CVE-2", PackageName: "b", SourcePackage: "b", Source: "package", Status: statusFixable, Severity: "high", CandidateVersion: &cand},
	}
	sum, newSum := 0, 0
	for _, a := range buildActions(rows, nil, nil) {
		sum += a.Impact.CVEs
		newSum += a.Impact.NewCVEs
	}
	if sum != 3 || newSum != 2 {
		t.Fatalf("impact sum %d, new sum %d", sum, newSum)
	}
}

func TestOpenEndedAndKernelChangelog(t *testing.T) {
	inv := testInventory()
	inv.Kernel = Kernel{Running: "6.8.0-100-generic", Installed: []string{"6.8.0-100-generic"}}
	inv.PendingFixCVEs = []PendingFix{
		{Package: "libssl3t64", CandidateVersion: "3.0.13-0ubuntu3.16", CVEs: []string{"CVE-2026-31"}},
		{Package: "linux-libc-dev", CandidateVersion: "6.8.0-149.149", CVEs: []string{"CVE-2026-41", "CVE-2026-42"}},
		{Package: "linux-image-virtual", CandidateVersion: "6.8.0-149.149"},
	}
	items := planItems(inv)
	hits := map[string][]cachedHit{
		"pkg:deb/ubuntu/libssl3t64@3.0.13-0ubuntu3.4?distro=noble":   {{ID: "CVE-2026-31", Range: "*"}, {ID: "CVE-2026-32", Range: "*"}},
		"pkg:deb/ubuntu/linux-image-6.8.0-100-generic@6.8.0-100.100": {{ID: "CVE-2026-41", Range: "*"}, {ID: "CVE-2026-43", Range: "*"}},
	}
	got := map[string]vulnRow{}
	for _, r := range classify(items, hits, "") {
		got[r.CVE] = r
	}
	want := map[string]string{"CVE-2026-31": statusFixable, "CVE-2026-32": statusUnconfirmed, "CVE-2026-41": statusFixable, "CVE-2026-42": statusFixable, "CVE-2026-43": statusUnconfirmed}
	for id, st := range want {
		if got[id].Status != st {
			t.Errorf("%s: got %q want %q", id, got[id].Status, st)
		}
	}
	if got["CVE-2026-42"].Source != "kernel" || got["CVE-2026-42"].Candidate != "6.8.0-149.149" {
		t.Errorf("kernel changelog CVE: %+v", got["CVE-2026-42"])
	}
	if r := hostRisk([]vulnRow{{CVE: "X", Status: statusUnconfirmed}}, map[string]cveInfo{"X": {Severity: "critical"}}, true); r != 0 {
		t.Errorf("unconfirmed rows must not add risk, got %v", r)
	}
}

func TestSemverCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v1.2.3-rc1", "v1.2.3", -1},
		{"1.25.6", "1.25.13", -1},
		{"v29.1.5+incompatible", "29.2.0", -1},
		{"go1.26.10", "1.26.10", 0},
		{"1.0.0-alpha.2", "1.0.0-alpha.10", -1},
	}
	for _, c := range cases {
		if got := semverCompare(c.a, c.b); got != c.want {
			t.Errorf("semverCompare(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestInventoryValidate(t *testing.T) {
	if err := testInventory().validate(); err != nil {
		t.Fatalf("valid inventory refused: %v", err)
	}
	bad := testInventory()
	bad.PendingFixCVEs[0].CVEs = []string{"<svg onload=alert(1)>"}
	if bad.validate() == nil {
		t.Error("malformed CVE id accepted")
	}
	long := testInventory()
	long.OS.ID = strings.Repeat("<", 4096)
	if long.validate() == nil {
		t.Error("oversized field accepted")
	}
	many := testInventory()
	ids := make([]string, maxCVEsPerUpdate+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("CVE-2026-%05d", i)
	}
	many.PendingFixCVEs[0].CVEs = ids
	if many.validate() == nil {
		t.Error("too many CVEs for one update accepted")
	}
}
