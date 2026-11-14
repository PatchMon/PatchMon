package policysched_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	cuOct  = "2026-10 Cumulative Update for Windows Server 2022 (KB5129195)"
	cuNov  = "2026-11 Cumulative Update for Windows Server 2022 (KB5131402)"
	guidCU = "22222222-2222-2222-2222-222222222222"
	guidNx = "33333333-3333-3333-3333-333333333333"
	clt    = "Command Line Tools for Xcode 26.6-26.6"
)

// wua stores a pending Windows Update row as the report pipeline does for a WUA scan entry.
func (f *fixture) wua(hostID, title, guid string, revision int, browseOnly bool) {
	f.t.Helper()
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, title)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, is_security_update, wua_guid, wua_revision_number, wua_kb, wua_browse_only)
	        VALUES ($1 || '/' || $2, $1, $2, 'pending', '', true, true, $3, $4, 'KB5129195', $5)`, hostID, title, guid, revision, browseOnly)
}

func (f *fixture) macUpdate(hostID, label, version string) {
	f.t.Helper()
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, label)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, category)
	        VALUES ($1 || '/' || $2, $1, $2, '', $3, true, 'macos-update')`, hostID, label, version)
}

func (f *fixture) runOf(hostID string) string {
	f.t.Helper()
	var id string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM patch_runs WHERE host_id = $1 ORDER BY created_at DESC LIMIT 1`, hostID).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// confirmed records the softwareupdate item a macOS agent posts once InstallHistory.plist shows it installed.
func (f *fixture) confirmed(hostID, label, version string) {
	f.t.Helper()
	if _, err := store.NewPatchRunsStore(f.d).RecordAgentItems(f.ctx, f.runOf(hostID), hostID, false, []store.AgentItemReport{
		{Kind: store.PatchItemKindSoftwareUpdate, ID: label, Title: "Command Line Tools for Xcode 26.6", Version: version, Status: store.PatchItemStatusConfirmed}}); err != nil {
		f.t.Fatal(err)
	}
}

// installed records the item results a Windows agent posts for its run.
func (f *fixture) installed(hostID, guid string, revision int32, status string) {
	f.t.Helper()
	rc := int32(2)
	if _, err := store.NewPatchRunsStore(f.d).RecordAgentItems(f.ctx, f.runOf(hostID), hostID, true, []store.AgentItemReport{
		{Kind: store.PatchItemKindWUA, ID: guid, Revision: &revision, Title: cuOct, KB: "KB5129195", Status: status, ResultCode: &rc}}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) detail(rolloutID, hostID string) string {
	f.t.Helper()
	var d *string
	if err := f.d.RawQueryRow(f.ctx, `SELECT detail FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = $2`, rolloutID, hostID).Scan(&d); err != nil {
		f.t.Fatal(err)
	}
	return deref(d)
}

func TestWindowsRingsInstallOnlyTheUpdateRingOneInstalled(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"w1", "w2", "w3"} {
		f.host(h, "")
		f.os(h, "windows", "Windows", "Server 2022 (21H2)")
	}
	f.wua("w1", cuOct, guidCU, 201, false)
	f.wua("w2", cuOct, guidCU, 201, false)
	f.wua("w2", cuNov, guidNx, 200, false)
	f.wua("w3", cuOct, guidCU, 202, false)
	f.policy("nightly", ringedNightly, "w1", "w2", "w3")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"w1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"w2"},{"type":"host","id":"w3"}]`)
	f.sweep(window, "", "")
	f.installed("w1", guidCU, 201, "installed_pending_reboot")
	f.finishRuns("completed", "w1")
	f.exec(`DELETE FROM host_packages WHERE host_id = 'w1'`)
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	runs := f.take()
	id, _, ring, _ := f.rollout("nightly")
	if ring != 2 || len(runs) != 1 || runs[0].HostID != "w2" || strings.Join(runs[0].Packages, "|") != cuOct {
		t.Fatalf("ring 2 runs %+v", runs)
	}
	if st, _ := f.ringHost(id, "w3"); st != policysched.RingHostSucceeded || !strings.Contains(f.detail(id, "w3"), "nothing verified") {
		t.Errorf("w3 is offered revision 202, ring 1 installed 201: %s %q", st, f.detail(id, "w3"))
	}
	if f.events(id, "versions_held") != 1 || f.events(id, "not_verified") != 1 {
		t.Errorf("held %d, not verified %d (the November CU replaces the October one and was never installed in ring 1)", f.events(id, "versions_held"), f.events(id, "not_verified"))
	}
	f.installed("w2", guidCU, 201, "installed")
	f.finishRuns("completed", "w2")
	f.exec(`DELETE FROM host_packages WHERE host_id = 'w2' AND wua_guid = $1`, guidCU)
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Errorf("after w2 installed the verified update: %s %q", status, reason)
	}
}

func TestAWindowsRingHostThatDidNotInstallTheUpdateFails(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"w1", "w2"} {
		f.host(h, "")
		f.os(h, "windows", "Windows", "Server 2022 (21H2)")
		f.wua(h, cuOct, guidCU, 201, false)
	}
	f.policy("nightly", ringedNightly, "w1", "w2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"w1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"w2"}]`)
	f.sweep(window, "", "")
	f.installed("w1", guidCU, 201, "installed")
	f.finishRuns("completed", "w1")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	f.installed("w2", guidCU, 201, "failed")
	f.finishRuns("completed", "w2")
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutHalted || !strings.Contains(reason, "was not reported installed") {
		t.Errorf("%s %q", status, reason)
	}
}

func TestMacOSRingsInstallTheConfirmedLabelAndVersion(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"m1", "m2", "m3"} {
		f.host(h, "")
		f.os(h, "macos", "macOS", "15.5")
	}
	f.macUpdate("m1", clt, "26.6")
	f.macUpdate("m2", clt, "26.6")
	f.macUpdate("m3", clt, "26.7")
	f.policy("nightly", ringedNightly, "m1", "m2", "m3")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"m2"},{"type":"host","id":"m3"}]`)
	f.sweep(window, "", "")
	f.confirmed("m1", clt, "26.6")
	f.confirmed("m1", "Safari27.0TahoeAuto-27.0", "27.0")
	f.finishRuns("completed", "m1")
	f.exec(`UPDATE patch_runs SET shell_output = $2 WHERE host_id = $1`, "m1", "PATCHMON: confirmed Gatekeeper Compatibility Data 9.9\n")
	f.exec(`DELETE FROM host_packages WHERE host_id = 'm1'`)
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	runs := f.take()
	id, _, _, _ := f.rollout("nightly")
	if len(runs) != 1 || runs[0].HostID != "m2" || strings.Join(runs[0].Packages, "|") != clt {
		t.Fatalf("ring 2 runs %+v", runs)
	}
	if f.events(id, "versions_held") != 1 {
		t.Error("m3 is offered 26.7, ring 1 confirmed 26.6")
	}
	if n := f.count(`SELECT count(*) FROM rollouts WHERE id = $1 AND package_set::TEXT LIKE '%Safari%'`, id); n != 0 {
		t.Error("a confirmed item ring 1 did not plan must not be verified")
	}
	f.confirmed("m2", clt, "26.6")
	f.finishRuns("completed", "m2")
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Fatalf("m2 confirmed the verified label and version: %s %q", status, reason)
	}
}

func TestAMacOSRingHostThatDidNotConfirmTheUpdateFails(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"m1", "m2"} {
		f.host(h, "")
		f.os(h, "macos", "macOS", "15.5")
		f.macUpdate(h, clt, "26.6")
	}
	f.policy("nightly", ringedNightly, "m1", "m2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"m2"}]`)
	f.sweep(window, "", "")
	f.confirmed("m1", clt, "26.6")
	f.finishRuns("completed", "m1")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	f.finishRuns("completed", "m2")
	f.exec(`UPDATE patch_runs SET shell_output = $2 WHERE host_id = $1`, "m2", "PATCHMON: confirmed "+clt+" 26.6\n")
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutHalted || !strings.Contains(reason, "not confirmed in the install history") {
		t.Fatalf("a confirmation line in the output alone must not count: %s %q", status, reason)
	}
}

func TestAnOlderMacOSAgentInALaterRingLeavesSystemUpdatesUnverified(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"m1", "m2"} {
		f.host(h, "")
		f.os(h, "macos", "macOS", "15.5")
		f.macUpdate(h, clt, "26.6")
	}
	f.policy("nightly", ringedNightly, "m1", "m2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"m2"}]`)
	sweep := func(at time.Time) {
		t.Helper()
		deps := f.deps(at)
		deps.HostCapability = func(apiID, _, capability string) bool {
			return apiID != "m2" || capability != policysched.CapabilityMacOSConfirmedUpdates
		}
		if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
			t.Fatal(err)
		}
	}
	sweep(window)
	f.confirmed("m1", clt, "26.6")
	f.finishRuns("completed", "m1")
	sweep(window.Add(time.Minute))
	f.take()
	sweep(nextDay)
	id, status, _, _ := f.rollout("nightly")
	if runs := f.take(); len(runs) != 0 {
		t.Fatalf("an agent that cannot confirm must not be planned: %+v", runs)
	}
	if st, _ := f.ringHost(id, "m2"); st != policysched.RingHostSucceeded || f.events(id, "not_verified") != 1 || status != policysched.RolloutCompleted {
		t.Errorf("m2 %s, rollout %s, not_verified %d", st, status, f.events(id, "not_verified"))
	}
}

func TestMajorMacOSUpgradesStayOutOfRingsUnlessAllowed(t *testing.T) {
	for _, allow := range []bool{false, true} {
		f := newFixture(t)
		f.host("m1", "")
		f.os("m1", "macos", "macOS", "15.5")
		f.macUpdate("m1", "macOS Tahoe 26.0-25A354", "26.0")
		f.macUpdate("m1", clt, "26.6")
		settings := ringedNightly
		if allow {
			settings = `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","allow_major_os_upgrade":true}}`
		}
		f.policy("nightly", settings, "m1")
		f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
		f.sweep(window, "", "")
		runs := f.take()
		id, _, _, _ := f.rollout("nightly")
		switch {
		case len(runs) != 1:
			t.Fatalf("allow %v: runs %+v", allow, runs)
		case !allow && (strings.Join(runs[0].Packages, "|") != clt || f.events(id, "major_upgrade_excluded") != 1):
			t.Errorf("by default ring 1 leaves out the major upgrade: %+v", runs[0].Packages)
		case allow && len(runs[0].Packages) != 0:
			t.Errorf("allowed, ring 1 patches everything: %+v", runs[0].Packages)
		}
	}
}

func TestUpdatesWithoutAnIdentityOrBrowseOnlyStayUnverifiable(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"w1", "w2"} {
		f.host(h, "")
		f.os(h, "windows", "Windows", "Server 2022 (21H2)")
	}
	f.wua("w2", "Optional driver update", "44444444-4444-4444-4444-444444444444", 200, true)
	f.wua("w2", "Fallback-listed update", "55555555-5555-5555-5555-555555555555", 0, false)
	f.policy("nightly", ringedNightly, "w1", "w2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"w1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"w2"}]`)
	f.sweep(window, "", "")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	id, _, _, _ := f.rollout("nightly")
	if st, _ := f.ringHost(id, "w2"); st != policysched.RingHostSkipped || f.events(id, "host_unverifiable") != 1 {
		t.Errorf("w2: %s %q", st, f.detail(id, "w2"))
	}
}

func TestALaterRingMajorUpgradeIsRecordedOnce(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"m1", "m2"} {
		f.host(h, "")
		f.os(h, "macos", "macOS", "15.5")
	}
	f.macUpdate("m2", "macOS Tahoe 26.0-25A354", "26.0")
	f.policy("nightly", ringedNightly, "m1", "m2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"m2"}]`)
	f.sweep(window, "", "")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	id, _, _, _ := f.rollout("nightly")
	if f.events(id, "major_upgrade_excluded") != 1 || f.events(id, "versions_held") != 0 {
		t.Errorf("major_upgrade_excluded %d, versions_held %d", f.events(id, "major_upgrade_excluded"), f.events(id, "versions_held"))
	}
}

func TestAnOfflineMacInALaterRingWaitsInsteadOfLosingItsUpdates(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"m1", "m2"} {
		f.host(h, "")
		f.os(h, "macos", "macOS", "15.5")
		f.macUpdate(h, clt, "26.6")
	}
	f.policy("nightly", ringedNightly, "m1", "m2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"m1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"m2"}]`)
	online := map[string]bool{"m1": true}
	sweep := func(at time.Time) {
		t.Helper()
		deps := f.deps(at)
		deps.HostOnline = func(apiID, _ string) bool { return online[apiID] }
		if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
			t.Fatal(err)
		}
	}
	sweep(window)
	f.confirmed("m1", clt, "26.6")
	f.finishRuns("completed", "m1")
	sweep(window.Add(time.Minute))
	f.take()
	sweep(nextDay)
	id, _, _, _ := f.rollout("nightly")
	if st, _ := f.ringHost(id, "m2"); st != policysched.RingHostPending || f.events(id, "not_verified") != 0 {
		t.Fatalf("an asleep Mac waits: %s, not_verified %d", st, f.events(id, "not_verified"))
	}
	online["m2"] = true
	sweep(nextDay.Add(time.Minute))
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "m2" || strings.Join(runs[0].Packages, "|") != clt {
		t.Errorf("once it is back: %+v", runs)
	}
}

func (f *fixture) winget(hostID, name, wingetID, current, available string) {
	f.t.Helper()
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, name)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, winget_id)
	        VALUES ($1 || '/' || $2, $1, $2, $3, NULLIF($4, ''), $4 <> '' AND $3 <> $4, NULLIF($5, ''))`, hostID, name, current, available, wingetID)
}

func TestWingetAppsAreVerifiedByTheirIDAndPendingWindowsUpdatesStayOut(t *testing.T) {
	const (
		vcID   = "Microsoft.VCRedist.2015+.x64"
		oldVC  = "Microsoft Visual C++ 2015-2022 Redistributable (x64) - 14.44.35211"
		newVC  = "Microsoft Visual C++ v14 Redistributable (x64) - 14.52.37029"
		newVer = "14.52.37029.0"
		pendKB = "2026-11 Cumulative Update for Microsoft server operating system version 21H2 for x64-based Systems (KB5131090)"
	)
	f := newFixture(t)
	for _, h := range []string{"w1", "w2"} {
		f.host(h, "")
		f.os(h, "windows", "Windows", "Server 2022 (21H2)")
		f.winget(h, oldVC, vcID, "14.44.35211.0", newVer)
	}
	f.policy("nightly", ringedNightly, "w1", "w2")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"w1"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"w2"}]`)
	f.sweep(window, "", "")
	f.take()
	f.finishRuns("completed", "w1")
	f.exec(`DELETE FROM host_packages WHERE host_id = 'w1'`)
	f.winget("w1", newVC, vcID, newVer, "")
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, pendKB)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, wua_guid, wua_revision_number, wua_kb)
	        VALUES ('w1/kb', 'w1', $1, 'pending', '', true, '44444444-4444-4444-4444-444444444444', 200, 'KB5131090')`, pendKB)
	f.pkg("w1", "Half-installed app", "pending", "")
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ('KB5122881', 'KB5122881', NOW()) ON CONFLICT DO NOTHING`)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, wua_kb) VALUES ('w1/hotfix', 'w1', 'KB5122881', 'installed', false, 'KB5122881')`)
	f.sweep(window.Add(time.Minute), "", "")
	id, _, ring, reason := f.rollout("nightly")
	if ring != 2 {
		t.Fatalf("ring 1 passes: ring %d %q", ring, reason)
	}
	var raw []byte
	if err := f.d.RawQueryRow(f.ctx, `SELECT package_set FROM rollouts WHERE id = $1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var set map[string]map[string]string
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatalf("package set %s: %v", raw, err)
	}
	if len(set) == 0 {
		t.Fatalf("ring 1 recorded no package set: %s", raw)
	}
	for platform, pkgs := range set {
		if pkgs["winget:"+vcID] != newVer {
			t.Errorf("%s: the winget app is recorded by its id: %v", platform, pkgs)
		}
		for name, v := range pkgs {
			if v == "pending" || v == "installed" || strings.Contains(name, "KB5131090") || name == "KB5122881" || name == "Half-installed app" {
				t.Errorf("%s: Windows Update inventory row %q = %q in the verified set", platform, name, v)
			}
		}
	}
	f.sweep(nextDay, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "w2" || strings.Join(runs[0].Packages, "|") != oldVC || runs[0].PackageVersions[oldVC] != newVer {
		t.Fatalf("ring 2 installs the app ring 1 verified under its offered name: %+v", runs)
	}
	f.finishRuns("completed", "w2")
	f.exec(`DELETE FROM host_packages WHERE host_id = 'w2'`)
	f.winget("w2", newVC, vcID, newVer, "")
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Errorf("w2 installed the verified version under its new name: %s %q", status, reason)
	}
}

func TestWingetAppsMatchByNameWhenOnlyOneSideHasAnID(t *testing.T) {
	for name, ids := range map[string][2]string{
		"ring 1 has no winget id": {"", "Git.Git"},
		"ring 2 has no winget id": {"Git.Git", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			for i, h := range []string{"w1", "w2"} {
				f.host(h, "")
				f.os(h, "windows", "Windows", "Server 2022 (21H2)")
				f.winget(h, "Git", ids[i], "2.46.0", "2.47.0")
			}
			f.policy("nightly", ringedNightly, "w1", "w2")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"w1"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"w2"}]`)
			f.sweep(window, "", "")
			f.take()
			f.finishRuns("completed", "w1")
			f.exec(`DELETE FROM host_packages WHERE host_id = 'w1'`)
			f.winget("w1", "Git", ids[0], "2.47.0", "")
			f.sweep(window.Add(time.Minute), "", "")
			f.sweep(nextDay, "", "")
			runs := f.take()
			if len(runs) != 1 || runs[0].HostID != "w2" || runs[0].PackageVersions["Git"] != "2.47.0" {
				t.Fatalf("ring 2 installs the version ring 1 verified: %+v", runs)
			}
			f.finishRuns("completed", "w2")
			f.exec(`DELETE FROM host_packages WHERE host_id = 'w2'`)
			f.winget("w2", "Git", ids[1], "2.47.0", "")
			f.sweep(nextDay.Add(time.Minute), "", "")
			if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutCompleted {
				t.Errorf("w2 installed the verified version: %s %q", status, reason)
			}
		})
	}
}
