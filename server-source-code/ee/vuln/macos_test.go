package vuln

import (
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
)

const (
	macCPE     = "cpe:2.3:o:apple:macos:26.6.2:*:*:*:*:*:*:*"
	chromeCPE  = "cpe:2.3:a:google:chrome:131.0.6778.86:*:*:*:*:*:*:*"
	opensslCPE = "cpe:2.3:a:openssl:openssl:3.4.0:*:*:*:*:*:*:*"
	curlCPE    = "cpe:2.3:a:haxx:curl:8.11.0:*:*:*:*:*:*:*"
)

func macInventory() *Inventory {
	return &Inventory{
		Schema: 1,
		OS:     OSInfo{ID: "macos", VersionID: "26.6.2", Family: "darwin"},
		Packages: []Package{
			{Name: "macOS", Version: "26.6.2", Source: "apple", CPE: macCPE},
			{Name: "Google Chrome", Version: "131.0.6778.86", Source: "com.google.Chrome", CPE: chromeCPE},
			{Name: "Slack", Version: "4.53.287", Source: "com.tinyspeck.slackmacgap"},
			{Name: "openssl@3", Version: "3.4.0", Source: "homebrew", CPE: opensslCPE},
			{Name: "curl", Version: "8.11.0", Source: "homebrew", CPE: curlCPE},
		},
		PendingFixCVEs: []PendingFix{{Package: "openssl@3", CandidateVersion: "3.4.1", CVEs: []string{}, Source: "homebrew"}},
		Listening:      []Listener{{Proto: "tcp", Address: "0.0.0.0", Port: 9222, Process: "Google Chrome", PID: 5, Package: "Google Chrome", Public: true}},
	}
}

func TestPlanItemsMacOS(t *testing.T) {
	items := planItems(macInventory())
	got := map[string]plannedItem{}
	for _, it := range items {
		got[it.key] = it
	}
	if len(items) != 4 {
		t.Fatalf("planned %d items: %+v", len(items), items)
	}
	chrome := got[chromeCPE]
	if chrome.kind != "cpe" || chrome.role != roleApplication || !chrome.macOS || !chrome.exposed || chrome.pkg != "Google Chrome" {
		t.Fatalf("chrome %+v", chrome)
	}
	ssl := got[opensslCPE]
	if ssl.role != rolePackage || ssl.candidate != "3.4.1" || ssl.sourcePkg != "openssl@3" {
		t.Fatalf("openssl %+v", ssl)
	}
	if got[macCPE].role != roleApplication {
		t.Fatalf("macOS %+v", got[macCPE])
	}
}

func TestClassifyMacOS(t *testing.T) {
	hits := map[string][]cachedHit{
		chromeCPE: {
			{ID: "CVE-2026-1", Fixed: []string{"132.0.6834.83"}, Range: "<132.0.6834.83"},
			{ID: "CVE-2026-2", Fixed: []string{"132.0.6834.83"}, Range: "<132.0.6834.83", NotMacOS: true},
			{ID: "CVE-2009-3", Range: "*"},
		},
		opensslCPE: {{ID: "CVE-2026-4", Fixed: []string{"3.4.1"}, Range: "<3.4.1"}},
		curlCPE:    {{ID: "CVE-2026-5", Fixed: []string{"8.12.0"}, Range: "<8.12.0"}, {ID: "CVE-2026-6", Range: "=8.11.0"}, {ID: "CVE-2026-9", Range: "*"}},
		macCPE:     {{ID: "CVE-2026-7", Fixed: []string{"26.7"}, Range: ">=26.0, <26.7"}},
	}
	rows := classify(planItems(macInventory()), hits, "", nil)
	status := map[string]vulnRow{}
	for _, r := range rows {
		status[r.CVE] = r
	}
	want := map[string]string{"CVE-2026-1": statusFixable, "CVE-2026-4": statusFixable, "CVE-2026-5": statusNoFix, "CVE-2026-6": statusNoFix, "CVE-2026-7": statusFixable, "CVE-2026-9": statusNoFix}
	if len(status) != len(want) {
		t.Fatalf("rows %+v", rows)
	}
	for id, s := range want {
		if status[id].Status != s {
			t.Errorf("%s: status %s want %s", id, status[id].Status, s)
		}
	}
	if status["CVE-2026-1"].Source != "application" || !status["CVE-2026-1"].Exposed || status["CVE-2026-4"].Source != "package" {
		t.Fatalf("sources %+v", status)
	}
}

func TestLinuxCPEHitsAreNotMacFiltered(t *testing.T) {
	inv := testInventory()
	inv.Websites = []Website{{Server: "apache", ServerVersion: "2.4.58"}}
	key := "cpe:2.3:a:apache:http_server:2.4.58:*:*:*:*:*:*:*"
	rows := classify(planItems(inv), map[string][]cachedHit{key: {{ID: "CVE-2026-8", Range: "*", NotMacOS: true}}}, "", nil)
	found := false
	for _, r := range rows {
		found = found || r.CVE == "CVE-2026-8"
	}
	if !found {
		t.Fatal("a Linux website hit was dropped by the macOS filter")
	}
}

func TestNotMacOS(t *testing.T) {
	cases := []struct {
		name string
		hit  matchHit
		want bool
	}{
		{"any target", matchHit{Criteria: []string{"cpe:2.3:a:zoom:workplace:*:*:*:*:*:*:*:*"}}, false},
		{"macos target", matchHit{Criteria: []string{"cpe:2.3:a:zoom:workplace:*:*:*:*:*:macos:*:*"}}, false},
		{"windows and android only", matchHit{Criteria: []string{"cpe:2.3:a:zoom:workplace:*:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:*:*:*:*:*:android:*:*"}}, true},
		{"runs on windows", matchHit{Criteria: []string{"cpe:2.3:a:google:chrome:*:*:*:*:*:*:*:*"}, RequiresOS: true, Platforms: []string{"cpe:2.3:o:microsoft:windows:-:*:*:*:*:*:*:*"}}, true},
		{"runs on macos", matchHit{Criteria: []string{"cpe:2.3:a:google:chrome:*:*:*:*:*:*:*:*"}, RequiresOS: true, Platforms: []string{"cpe:2.3:o:microsoft:windows:-:*:*:*:*:*:*:*", "cpe:2.3:o:apple:macos:-:*:*:*:*:*:*:*"}}, false},
		{"hardware platform", matchHit{RequiresOS: true, Platforms: []string{"cpe:2.3:h:apple:macbook_pro:-:*:*:*:*:*:*:*"}}, false},
		{"no criteria", matchHit{}, false},
		{"non-OS target", matchHit{Criteria: []string{"cpe:2.3:a:nodejs:undici:*:*:*:*:*:node.js:*:*"}}, false},
		{"criteria list at the cap", matchHit{Criteria: []string{"cpe:2.3:a:zoom:workplace:1:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:2:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:3:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:4:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:5:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:6:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:7:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:8:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:9:*:*:*:*:windows:*:*", "cpe:2.3:a:zoom:workplace:10:*:*:*:*:windows:*:*"}}, false},
		{"platform list at the cap", matchHit{RequiresOS: true, Platforms: []string{"cpe:2.3:o:microsoft:windows_10:-", "cpe:2.3:o:microsoft:windows_11:-", "cpe:2.3:o:microsoft:windows_7:-", "cpe:2.3:o:microsoft:windows_8:-", "cpe:2.3:o:microsoft:windows_8.1:-", "cpe:2.3:o:microsoft:windows_server_2016:-", "cpe:2.3:o:microsoft:windows_server_2019:-", "cpe:2.3:o:microsoft:windows_server_2022:-", "cpe:2.3:o:microsoft:windows_server_2025:-", "cpe:2.3:o:microsoft:windows_xp:-"}}, false},
	}
	for _, c := range cases {
		if got := notMacOS(c.hit); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestApplicationAction(t *testing.T) {
	fixed := "132.0.6834.83"
	rows := []db.ListAllHostVulnerabilitiesRow{
		{HostID: "h", Hostname: "mac", CveID: "CVE-2026-1", PackageName: "Google Chrome", SourcePackage: "Google Chrome", Source: "application", Status: statusFixable, Severity: "high", FixedVersion: &fixed},
	}
	acts := buildActions(rows, nil, nil)
	if len(acts) != 1 || acts[0].Kind != "update_application" || acts[0].CanPatch || acts[0].Title != "Update Google Chrome to "+fixed+" on 1 host" {
		t.Fatalf("actions %+v", acts)
	}
}

func TestUnsupportedOS(t *testing.T) {
	for os, want := range map[string]bool{"macOS": false, "Ubuntu": false, "Windows Server 2022": true, "FreeBSD": true} {
		if unsupportedOS(os) != want {
			t.Errorf("%s: got %v", os, !want)
		}
	}
}

func TestAgentSkipReason(t *testing.T) {
	cases := []struct {
		name string
		info agentregistry.ConnectionInfo
		want string
	}{
		{"capable", agentregistry.ConnectionInfo{Connected: true, Scope: "ctx", Capabilities: []string{AgentCapability}}, ""},
		{"no capabilities announced", agentregistry.ConnectionInfo{Connected: true, Scope: "ctx"}, "agent_update_required"},
		{"other capabilities only", agentregistry.ConnectionInfo{Connected: true, Scope: "ctx", Capabilities: []string{"something-else"}}, "agent_update_required"},
		{"other context", agentregistry.ConnectionInfo{Connected: true, Scope: "other", Capabilities: []string{AgentCapability}}, "offline"},
		{"disconnected", agentregistry.ConnectionInfo{Scope: "ctx", Capabilities: []string{AgentCapability}}, "offline"},
	}
	for _, c := range cases {
		if got := agentSkipReason(c.info, "ctx"); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
