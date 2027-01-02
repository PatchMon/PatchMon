package policysched_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const ringedNightly = `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`

func (f *fixture) group(id string, hosts ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, id)
	for _, h := range hosts {
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1 || '-' || $2, $1, $2)`, h, id)
	}
}

func (f *fixture) ring(policyID string, ordinal, soak int, targets string) {
	f.t.Helper()
	f.exec(`INSERT INTO rollout_rings (id, policy_id, ordinal, soak_minutes, targets) VALUES ($1 || '-' || $5, $1, $2, $3, $4::jsonb)`, policyID, ordinal, soak, targets, fmt.Sprint(ordinal))
}

func (f *fixture) pkg(hostID, name, current, available string) {
	f.t.Helper()
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, name)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update) VALUES ($1 || '/' || $2, $1, $2, $3, $4, $3 <> $4)
	        ON CONFLICT (id) DO UPDATE SET current_version = EXCLUDED.current_version, available_version = EXCLUDED.available_version, needs_update = EXCLUDED.needs_update`,
		hostID, name, current, available)
}

func (f *fixture) finishRuns(status string, hosts ...string) {
	f.t.Helper()
	for _, h := range hosts {
		f.exec(`UPDATE patch_runs SET status = $2, started_at = LOCALTIMESTAMP - INTERVAL '2 seconds', completed_at = LOCALTIMESTAMP - INTERVAL '1 second'
		        WHERE host_id = $1 AND status IN ('queued', 'scheduled', 'running')`, h, status)
		if status == "completed" {
			f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = $1`, h)
		}
	}
}

func (f *fixture) os(hostID, pm, osType, osVersion string) {
	f.t.Helper()
	f.exec(`UPDATE hosts SET package_manager = $2, os_type = $3, os_version = $4 WHERE id = $1`, hostID, pm, osType, osVersion)
}

func (f *fixture) events(rolloutID, event string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = $2`, rolloutID, event)
}

var nextDay = window.Add(24 * time.Hour)

func (f *fixture) rollout(policyID string) (string, string, int, string) {
	f.t.Helper()
	var id, status string
	var ring int
	var reason *string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id, status, current_ring, halted_reason FROM rollouts WHERE policy_id = $1 ORDER BY created_at DESC LIMIT 1`, policyID).
		Scan(&id, &status, &ring, &reason); err != nil {
		f.t.Fatal(err)
	}
	return id, status, ring, deref(reason)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (f *fixture) ringHost(rolloutID, hostID string) (string, int) {
	f.t.Helper()
	var status string
	var ring int
	if err := f.d.RawQueryRow(f.ctx, `SELECT status, ring_ordinal FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = $2`, rolloutID, hostID).Scan(&status, &ring); err != nil {
		f.t.Fatalf("ring host %s: %v", hostID, err)
	}
	return status, ring
}

func TestATwoRingRolloutInstallsOnlyTheVersionsRingOneInstalled(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "web1", "web2"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.group("web", "web1", "web2")
	f.policy("nightly", ringedNightly, "canary")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('nightly', 'group', 'web')`)
	f.ring("nightly", 1, 30, `[{"type":"host","id":"canary"}]`)
	f.ring("nightly", 2, 0, `[{"type":"group","id":"web"}]`)

	f.sweep(window, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "canary" || runs[0].RolloutID == "" || runs[0].Ring != 1 || len(runs[0].Packages) != 0 {
		t.Fatalf("ring 1 runs %+v", runs)
	}
	id, status, ring, _ := f.rollout("nightly")
	if status != policysched.RolloutRunning || ring != 1 {
		t.Fatalf("rollout %s %d", status, ring)
	}
	if st, _ := f.ringHost(id, "web1"); st != policysched.RingHostPending {
		t.Errorf("ring 2 host before ring 1 passed: %s", st)
	}
	f.finishRuns("completed", "canary")
	f.pkg("canary", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutSoaking {
		t.Fatalf("after ring 1 passed: %s", status)
	}
	f.pkg("web2", "openssl", "1", "3")
	f.sweep(window.Add(20*time.Minute), "", "")
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutSoaking {
		t.Fatalf("the soak must hold for 30 minutes: %s", status)
	}
	f.sweep(window.Add(32*time.Minute), "", "")
	f.sweep(window.Add(33*time.Minute), "", "")
	if runs = f.take(); len(runs) != 0 {
		t.Fatalf("ring 2 must wait for a window that opens after it became current: %+v", runs)
	}
	f.sweep(nextDay, "", "")
	runs = f.take()
	end := time.Date(2026, 6, 2, 3, 0, 0, 0, time.UTC)
	if len(runs) != 1 || runs[0].HostID != "web1" || strings.Join(runs[0].Packages, ",") != "openssl" || runs[0].PackageVersions["openssl"] != "2" || runs[0].Ring != 2 ||
		runs[0].Deadline == nil || !runs[0].Deadline.Equal(end) {
		t.Fatalf("ring 2 runs %+v", runs)
	}
	var detail string
	if err := f.d.RawQueryRow(f.ctx, `SELECT detail FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = 'web2'`, id).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.ringHost(id, "web2"); st != policysched.RingHostSucceeded || !strings.Contains(detail, "nothing verified") {
		t.Errorf("web2 is offered 3, which ring 1 never installed, so it gets nothing: %s %q", st, detail)
	}
	if n := f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = 'versions_held' AND host_id = 'web2'`, id); n != 1 {
		t.Errorf("versions_held events for web2: %d", n)
	}
	var set map[string]map[string]string
	var raw []byte
	if err := f.d.RawQueryRow(f.ctx, `SELECT package_set FROM rollouts WHERE id = $1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(raw, &set)
	if set["|linux|1"]["openssl"] != "2" {
		t.Errorf("package set %s", raw)
	}
	f.finishRuns("completed", "web1")
	f.pkg("web1", "openssl", "2", "2")
	f.sweep(nextDay.Add(time.Minute), "", "")
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Errorf("after ring 2: %s", status)
	}
}

func TestAFailedHostHaltsAndAnAdminCanResumeSkipOrOverride(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "a", "b", "c")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"c"}]`)
	var halted []string
	sweep := func(at time.Time) {
		t.Helper()
		deps := f.deps(at)
		deps.RolloutHalted = func(_ context.Context, id, _, reason string) { halted = append(halted, reason) }
		if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
			t.Fatal(err)
		}
	}
	sweep(window)
	f.finishRuns("failed", "a")
	f.finishRuns("completed", "b")
	f.pkg("b", "openssl", "2", "2")
	sweep(window.Add(time.Minute))
	id, status, _, reason := f.rollout("nightly")
	if status != policysched.RolloutHalted || !strings.Contains(reason, "a: patch run failed") || len(halted) != 1 {
		t.Fatalf("rollout %s %q, notified %v", status, reason, halted)
	}
	ps := store.NewPoliciesStore(f.d)
	if err := ps.ResumeRollout(f.ctx, id, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.take()
	sweep(window.Add(2 * time.Minute))
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "a" {
		t.Fatalf("resume must retry the failed host: %+v", runs)
	}
	f.finishRuns("failed", "a")
	sweep(window.Add(3 * time.Minute))
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutHalted {
		t.Fatalf("second failure: %s", status)
	}
	if err := ps.SkipRolloutHost(f.ctx, id, "a", 2, nil, nil); !errors.Is(err, store.ErrRolloutRingMoved) {
		t.Fatalf("skip for the wrong ring: %v", err)
	}
	if err := ps.SkipRolloutHost(f.ctx, id, "a", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutRunning || reason != "" {
		t.Fatalf("skipping the only failed host lifts the halt: %s %q", status, reason)
	}
	if n := f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = 'host_skipped' AND (detail::jsonb ->> 'halt_cleared')::boolean`, id); n != 1 {
		t.Errorf("the skip records that it lifted the halt: %d", n)
	}
	sweep(window.Add(4 * time.Minute))
	if _, status, ring, _ := f.rollout("nightly"); status != policysched.RolloutRunning || ring != 2 {
		t.Fatalf("after skipping a: %s ring %d", status, ring)
	}
	sweep(nextDay)
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "c" || runs[0].PackageVersions["openssl"] != "2" {
		t.Fatalf("ring 2 run for c: %+v", runs)
	}
	f.finishRuns("failed", "c")
	sweep(nextDay.Add(time.Minute))
	if err := ps.OverrideRollout(f.ctx, id, 2, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Errorf("override on the last ring completes the rollout: %s", status)
	}
	for _, ev := range []string{"halted", "resumed", "host_skipped", "override", "completed", "ring_passed", "ring_started"} {
		if n := f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = $2`, id, ev); n == 0 {
			t.Errorf("no %s event", ev)
		}
	}
}

func TestTheRingGateWaitsForOnlineReportedAndRebootedHosts(t *testing.T) {
	cases := map[string]func(f *fixture){
		"offline": func(*fixture) {},
		"no report": func(f *fixture) {
			f.exec(`UPDATE hosts h SET awaiting_post_patch_report_run_id = r.id FROM patch_runs r WHERE r.host_id = h.id`)
		},
		"no report since the run": func(f *fixture) { f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP - INTERVAL '1 hour'`) },
		"reboot":                  func(f *fixture) { f.exec(`UPDATE hosts SET patch_reboot_pending_boot_time = NOW()`) },
		"rebooting": func(f *fixture) {
			f.exec(`UPDATE hosts SET patch_reboot_pending_boot_time = NOW()`)
			f.exec(`INSERT INTO host_reboots (id, host_id, status, source, created_at) VALUES ('rb2', 'a', 'rebooting', 'manual', LOCALTIMESTAMP)`)
		},
		"failed reboot": func(f *fixture) {
			f.exec(`INSERT INTO host_reboots (id, host_id, status, source, created_at) VALUES ('rb1', 'a', 'failed', 'policy', LOCALTIMESTAMP)`)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.host("a", "")
			f.host("b", "")
			f.pkg("a", "openssl", "1", "2")
			f.policy("nightly", ringedNightly, "a", "b")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
			sweep := func(at time.Time) {
				deps := f.deps(at)
				deps.HostOnline = func(string, string) bool { return name != "offline" }
				if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
					t.Fatal(err)
				}
			}
			sweep(window)
			f.finishRuns("completed", "a")
			setup(f)
			sweep(window.Add(time.Minute))
			id, status, ring, _ := f.rollout("nightly")
			if status != policysched.RolloutRunning || ring != 1 {
				t.Fatalf("the gate let ring 2 start: %s ring %d", status, ring)
			}
			waitingWant := map[string]string{"offline": "offline", "no report": "no inventory report", "no report since the run": "no inventory report",
				"reboot": "waiting for a reboot", "failed reboot": "a reboot failed", "rebooting": "a reboot is pending"}[name]
			var waiting *string
			if err := f.d.RawQueryRow(f.ctx, `SELECT waiting_reason FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = 'a'`, id).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(deref(waiting), waitingWant) {
				t.Errorf("the ring host records why it waits: %q, want %q", deref(waiting), waitingWant)
			}
			sweep(window.Add(policysched.DefaultRingWait + time.Minute))
			_, status, _, reason := f.rollout("nightly")
			want := map[string]string{"offline": "offline", "no report": "no inventory report", "no report since the run": "no inventory report",
				"reboot": "1 host is waiting for a reboot (reboot it, or skip it or override the ring); a: waiting for a reboot", "failed reboot": "reboot failed",
				"rebooting": "a: a reboot is pending"}[name]
			if status != policysched.RolloutHalted || !strings.Contains(reason, want) {
				t.Errorf("after the ring's wait: %s %q, want %q", status, reason, want)
			}
			if name == "rebooting" && strings.Contains(reason, "waiting for a reboot") {
				t.Errorf("a host already rebooting is not counted as waiting for a reboot: %q", reason)
			}
		})
	}
}

func TestOneRolloutPerPolicyAndFirstRingWins(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.host("loose", "")
	for _, h := range []string{"a", "b", "loose"} {
		f.pkg(h, "openssl", "1", "2")
	}
	f.group("all", "a", "b")
	f.policy("nightly", ringedNightly, "a", "b", "loose")
	f.ring("nightly", 1, 0, `[{"type":"group","id":"all"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	id, _, _, _ := f.rollout("nightly")
	if _, ring := f.ringHost(id, "b"); ring != 1 {
		t.Errorf("b is in ring 1 through the group and in ring 2 by name; ring 1 wins, got %d", ring)
	}
	if n := f.count(`SELECT count(*) FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = 'loose'`, id); n != 0 {
		t.Error("a host in no ring must not be patched")
	}
	if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = 'loose'`); n != 0 {
		t.Error("the host in no ring got a run")
	}
	f.sweep(window.Add(24*time.Hour), "", "")
	if n := f.count(`SELECT count(*) FROM rollouts WHERE policy_id = 'nightly'`); n != 1 {
		t.Errorf("rollouts %d: a fire during an active rollout must not start another", n)
	}
	if n := f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = 'trigger_skipped'`, id); n != 1 {
		t.Errorf("trigger_skipped events %d", n)
	}
}

func TestConcurrentSweepsStartOneRolloutWithOneRunPerHost(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for _, h := range []string{"h1", "h2", "h3", "h4"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
		ids = append(ids, h)
	}
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":10}}`, ids...)
	f.ring("nightly", 1, 0, `[{"type":"host","id":"h1"},{"type":"host","id":"h2"},{"type":"host","id":"h3"},{"type":"host","id":"h4"}]`)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			_, _ = f.d.Exec(context.Background(), `DELETE FROM policy_scheduler_leases`)
			_, _ = policysched.Sweep(context.Background(), f.d, "", "", f.deps(window))
		})
	}
	wg.Wait()
	if n := f.count(`SELECT count(*) FROM rollouts`); n != 1 {
		t.Errorf("rollouts %d", n)
	}
	if n := f.count(`SELECT count(*) FROM (SELECT host_id FROM patch_runs GROUP BY host_id HAVING count(*) > 1) x`); n != 0 {
		t.Errorf("%d hosts got two runs", n)
	}
	if n := f.count(`SELECT count(DISTINCT host_id) FROM patch_runs`); n != 4 {
		t.Errorf("hosts with a run %d", n)
	}
}

func TestOnAvailableStartsARolloutWhenARingHostHasNewUpdates(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.policy("avail", `{"version":1,"schedule":{"trigger":"on_available"}}`, "a", "b")
	f.ring("avail", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("avail", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	if n := f.count(`SELECT count(*) FROM rollouts`); n != 0 {
		t.Fatalf("no updates, no rollout: %d", n)
	}
	f.pkg("b", "openssl", "1", "2")
	f.sweep(window.Add(time.Minute), "", "")
	id, _, _, _ := f.rollout("avail")
	if st, _ := f.ringHost(id, "a"); st != policysched.RingHostSucceeded {
		t.Errorf("a has nothing pending, so ring 1 has nothing to install there: %s", st)
	}
	f.sweep(window.Add(2*time.Minute), "", "")
	if st, _ := f.ringHost(id, "b"); st != policysched.RingHostSucceeded {
		t.Errorf("a has no openssl, so ring 1 verified none for b: %s", st)
	}
	if n := f.events(id, "not_verified"); n != 1 {
		t.Errorf("not_verified events %d", n)
	}
	if n := f.count(`SELECT count(*) FROM patch_runs`); n != 0 {
		t.Errorf("runs %d", n)
	}
	if n := f.count(`SELECT count(*) FROM rollouts`); n != 1 {
		t.Errorf("rollouts %d", n)
	}
}

func TestMajorReleaseIgnoresWhatPatchingChanges(t *testing.T) {
	for _, c := range []struct{ osType, version, want string }{
		{"Rocky Linux", "9.3 (Blue Onyx)", "9"},
		{"Rocky Linux", "9.8 (Blue Onyx)", "9"},
		{"AlmaLinux", "9.4 (Seafoam Ocelot)", "9"},
		{"Red Hat Enterprise Linux", "9.4 (Plow)", "9"},
		{"Red Hat Enterprise Linux", "10.0 (Coughlan)", "10"},
		{"Fedora Linux", "40 (Server Edition)", "40"},
		{"Debian GNU/Linux", "12 (bookworm)", "12"},
		{"Ubuntu", "22.04.4 LTS (Jammy Jellyfish)", "22.04"},
		{"Ubuntu", "22.04.5 LTS (Jammy Jellyfish)", "22.04"},
		{"Ubuntu", "24.04.1 LTS (Noble Numbat)", "24.04"},
		{"Ubuntu", "24.04.3 LTS (Noble Numbat)", "24.04"},
		{"Pop!_OS", "22.04 LTS", "22.04"},
		{"SLES", "15-SP5", "15-sp5"},
		{"SLES", "15-SP6", "15-sp6"},
		{"openSUSE Leap", "15.6", "15.6"},
		{"openSUSE Tumbleweed", "20241010", "rolling"},
		{"Arch Linux", "rolling", "rolling"},
		{"Alpine Linux", "3.20.3", "3.20"},
		{"Alpine Linux", "3.20.6", "3.20"},
		{"Alpine Linux", "3.21.0", "3.21"},
		{"FreeBSD", "14.1-RELEASE-p5", "14"},
		{"FreeBSD", "14.2-RELEASE", "14"},
		{"macOS", "14.5", "14"},
		{"Windows", "Server 2022 (21H2)", "2022"},
		{"Windows", "10.0.19045.4529 Build 19045.4529", "10.0.19045"},
		{"linux", "Unknown", ""},
	} {
		if got := policysched.MajorRelease(c.osType, c.version); got != c.want {
			t.Errorf("MajorRelease(%q, %q) = %q, want %q", c.osType, c.version, got, c.want)
		}
	}
	dnf := "dnf"
	apt := "apt"
	debian := policysched.Platform(&apt, "Debian GNU/Linux", "13 (trixie)")
	for osType, version := range map[string]string{"Proxmox VE": "9.3.1", "Proxmox Backup Server": "4.2.9", "Proxmox Mail Gateway": "9.1.9"} {
		if got := policysched.Platform(&apt, osType, version); got != debian {
			t.Errorf("Platform(%s %s) = %q, want %q as for the Debian release it is built on", osType, version, got, debian)
		}
	}
	if a, b := policysched.Platform(&dnf, "Rocky Linux", "9.3 (Blue Onyx)"), policysched.Platform(&dnf, "Rocky Linux", "9.8 (Blue Onyx)"); a != b || a != "dnf|rocky linux|9" {
		t.Errorf("platform changed with a point release: %q %q", a, b)
	}
}

func TestAPointReleaseInRingOneStillVerifiesRingTwo(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "web"} {
		f.host(h, "")
		f.os(h, "dnf", "Rocky Linux", "9.3 (Blue Onyx)")
		f.pkg(h, "openssl", "1:3.0.7-24.el9", "1:3.0.7-27.el9")
	}
	f.policy("nightly", ringedNightly, "canary", "web")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"canary"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"web"}]`)
	f.sweep(window, "", "")
	id, _, _, _ := f.rollout("nightly")
	var platform string
	if err := f.d.RawQueryRow(f.ctx, `SELECT platform FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = 'canary'`, id).Scan(&platform); err != nil || platform != "dnf|rocky linux|9" {
		t.Fatalf("platform recorded before the run: %q %v", platform, err)
	}
	f.finishRuns("completed", "canary")
	f.os("canary", "dnf", "Rocky Linux", "9.8 (Blue Onyx)")
	f.pkg("canary", "openssl", "1:3.0.7-27.el9", "1:3.0.7-27.el9")
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "web" || runs[0].PackageVersions["openssl"] != "1:3.0.7-27.el9" {
		t.Fatalf("ring 2 after ring 1 moved to 9.8: %+v", runs)
	}
}

func TestAnUpToDateRingOneHostVerifiesWhatItHasInstalled(t *testing.T) {
	f := newFixture(t)
	f.host("canary", "")
	f.host("web", "")
	f.pkg("canary", "openssl", "2", "2")
	f.pkg("canary", "curl", "8", "8")
	f.pkg("web", "openssl", "1", "2")
	f.pkg("web", "zlib", "1", "2")
	f.policy("nightly", ringedNightly, "canary", "web")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"canary"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"web"}]`)
	f.sweep(window, "", "")
	id, _, _, _ := f.rollout("nightly")
	if st, _ := f.ringHost(id, "canary"); st != policysched.RingHostSucceeded {
		t.Fatalf("canary has nothing to install: %s", st)
	}
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "web" || strings.Join(runs[0].Packages, ",") != "openssl" || runs[0].PackageVersions["openssl"] != "2" {
		t.Fatalf("web installs only the openssl canary runs: %+v", runs)
	}
	if n := f.events(id, "not_verified"); n != 1 {
		t.Errorf("zlib was never verified, one not_verified event: %d", n)
	}
	f.sweep(nextDay.Add(time.Minute), "", "")
	if n := f.events(id, "not_verified"); n != 1 {
		t.Errorf("not_verified must be recorded once per host per ring: %d", n)
	}
}

func TestApproveFirstRingsFollowTheApprovedRun(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","approval":"approve_first"}}`, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	runs := f.take()
	if len(runs) != 1 || !runs[0].PendingApproval {
		t.Fatalf("ring 1 run %+v", runs)
	}
	val := runs[0].RunID
	f.exec(`UPDATE patch_runs SET status = 'approved' WHERE id = $1`, val)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, validation_run_id, policy_snapshot, started_at, updated_at)
	        VALUES ('approved-run', 'a', 'j', 'patch_all', 'running', $1, (SELECT policy_snapshot FROM patch_runs WHERE id = $1), LOCALTIMESTAMP, NOW())`, val)
	f.sweep(window.Add(time.Minute), "", "")
	id, status, ring, _ := f.rollout("nightly")
	var tracked string
	if err := f.d.RawQueryRow(f.ctx, `SELECT patch_run_id FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = 'a'`, id).Scan(&tracked); err != nil || tracked != "approved-run" {
		t.Fatalf("the ring host must follow the approved run: %q %v", tracked, err)
	}
	if status != policysched.RolloutRunning || ring != 1 {
		t.Fatalf("still running: %s %d", status, ring)
	}
	f.exec(`UPDATE patch_runs SET status = 'completed', completed_at = LOCALTIMESTAMP - INTERVAL '1 second' WHERE id = 'approved-run'`)
	f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP, awaiting_post_patch_report_run_id = 'approved-run' WHERE id = 'a'`)
	f.sweep(window.Add(2*time.Minute), "", "")
	if _, _, ring, _ := f.rollout("nightly"); ring != 1 {
		t.Fatal("the awaiting marker of the approved run must hold the ring")
	}
	f.exec(`UPDATE hosts SET awaiting_post_patch_report_run_id = NULL WHERE id = 'a'`)
	f.sweep(window.Add(3*time.Minute), "", "")
	if _, _, ring, _ := f.rollout("nightly"); ring != 2 {
		t.Errorf("after the approved run finished and reported: ring %d", ring)
	}
}

func TestAFailedStartIsTriedAgainInTheSameWindow(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.exec(`CREATE FUNCTION fail_ring_host() RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'injected'; END $$ LANGUAGE plpgsql`)
	f.exec(`CREATE TRIGGER fail_ring_host BEFORE INSERT ON rollout_ring_hosts FOR EACH ROW EXECUTE FUNCTION fail_ring_host()`)
	if res := f.sweep(window, "", ""); res.Failures == 0 {
		t.Fatal("the injected failure was not hit")
	}
	if n := f.count(`SELECT count(*) FROM rollouts`) + f.count(`SELECT count(*) FROM policy_fires`); n != 0 {
		t.Fatalf("a failed start left %d rows", n)
	}
	f.exec(`DROP TRIGGER fail_ring_host ON rollout_ring_hosts`)
	f.sweep(window.Add(time.Minute), "", "")
	if n := f.count(`SELECT count(*) FROM rollouts`); n != 1 {
		t.Fatalf("the next sweep must start the rollout: %d", n)
	}
	if runs := f.take(); len(runs) != 1 {
		t.Errorf("runs %+v", runs)
	}
}

func TestLaterRingsSkipHostsThatCannotTakeSelectedPackages(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "arch", "tw", "odd"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.os("arch", "pacman", "Arch Linux", "rolling")
	f.os("tw", "zypper", "openSUSE Tumbleweed", "20241010")
	f.policy("nightly", ringedNightly, "a", "arch", "tw", "odd")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"arch"},{"type":"host","id":"tw"},{"type":"host","id":"odd"}]`)
	f.fail = func(r policysched.Run) error {
		if r.HostID == "odd" {
			return &policysched.RefusedError{Reason: "cannot take selected packages", Structural: true}
		}
		return nil
	}
	f.sweep(window, "", "")
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	f.sweep(nextDay.Add(time.Minute), "", "")
	id, status, _, reason := f.rollout("nightly")
	if status != policysched.RolloutCompleted {
		t.Fatalf("structural refusals in ring 2 must skip, not halt: %s %q", status, reason)
	}
	for _, h := range []string{"arch", "tw", "odd"} {
		if st, _ := f.ringHost(id, h); st != policysched.RingHostSkipped {
			t.Errorf("%s: %s", h, st)
		}
	}
	if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id IN ('arch', 'tw')`); n != 0 {
		t.Errorf("runs for hosts that cannot take them: %d", n)
	}
}

func TestOnAvailableRingsUseTheDelayAndDispatchWait(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.pkg("a", "openssl", "1", "2")
	f.pkg("b", "openssl", "1", "2")
	f.policy("avail", `{"version":1,"schedule":{"trigger":"on_available_delay","delay_minutes":30}}`, "a", "b")
	f.ring("avail", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("avail", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'policy_fired' AND details::jsonb ->> 'trigger' = 'on_available_delay'`); n != 1 {
		t.Errorf("the rollout's policy_fired names the delayed trigger: %d", n)
	}
	runs := f.take()
	if len(runs) != 1 || runs[0].Delay != 30*time.Minute || runs[0].Deadline != nil || runs[0].DispatchWait != policysched.DefaultDispatchWait {
		t.Fatalf("ring 1 %+v", runs)
	}
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(window.Add(2*time.Minute), "", "")
	runs = f.take()
	if len(runs) != 1 || runs[0].HostID != "b" || runs[0].Delay != 30*time.Minute || runs[0].Deadline != nil {
		t.Fatalf("ring 2 starts once ring 1 passed, with the same delay: %+v", runs)
	}
}

func TestResumeAfterATimeoutRetriesRunsThatEndedBadly(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.pkg("a", "openssl", "1", "2")
	f.pkg("b", "openssl", "1", "2")
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":5}}`, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.take()
	f.finishRuns("completed", "a")
	f.sweep(window.Add(policysched.DefaultRingWait+time.Minute), "", "")
	id, status, _, reason := f.rollout("nightly")
	if status != policysched.RolloutHalted || !strings.Contains(reason, "did not pass") {
		t.Fatalf("timeout halt: %s %q", status, reason)
	}
	f.exec(`UPDATE patch_runs SET status = 'timed_out', completed_at = LOCALTIMESTAMP WHERE host_id = 'b'`)
	if err := store.NewPoliciesStore(f.d).ResumeRollout(f.ctx, id, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.ringHost(id, "b"); st != policysched.RingHostPending {
		t.Fatalf("b's run timed out while the rollout was halted; resume must retry it: %s", st)
	}
	f.sweep(window.Add(3*time.Hour), "", "")
	if runs := f.take(); len(runs) != 0 {
		t.Fatalf("no window is open: %+v", runs)
	}
	f.sweep(nextDay, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "b" || runs[0].Deadline == nil || !runs[0].Deadline.Equal(time.Date(2026, 6, 2, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("b in the next window with its deadline: %+v", runs)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Errorf("the wait restarts in the new window: %s", status)
	}
}

func TestALaterRingHostThatInstalledOtherVersionsFails(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.pkg("a", "openssl", "1", "2")
	f.pkg("b", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.sweep(nextDay, "", "")
	f.finishRuns("completed", "b")
	f.pkg("b", "openssl", "3", "3")
	f.sweep(nextDay.Add(time.Minute), "", "")
	_, status, _, reason := f.rollout("nightly")
	if status != policysched.RolloutHalted || !strings.Contains(reason, "openssl 3 installed instead of the verified 2") {
		t.Errorf("a mismatched install must fail the host: %s %q", status, reason)
	}
}

func TestRingSoakAndWaitAreFixedWhenTheRolloutStarts(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a", "b")
	f.ring("nightly", 1, 30, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.exec(`UPDATE rollout_rings SET soak_minutes = 0, wait_minutes = 1 WHERE policy_id = 'nightly'`)
	f.sweep(window.Add(5*time.Minute), "", "")
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Fatalf("a ring edit must not shorten the running ring's wait: %s", status)
	}
	f.finishRuns("completed", "a")
	f.sweep(window.Add(6*time.Minute), "", "")
	if _, status, ring, _ := f.rollout("nightly"); status != policysched.RolloutSoaking || ring != 1 {
		t.Errorf("the soak of 30 minutes still applies: %s %d", status, ring)
	}
}

func TestOnlyTheLatestRebootSinceTheRunCounts(t *testing.T) {
	for name, c := range map[string]struct {
		settings, setup string
		passes          bool
	}{
		"failed then rebooted": {ringedNightly, `INSERT INTO host_reboots (id, host_id, status, source, created_at) VALUES
			('r1', 'a', 'failed', 'policy', LOCALTIMESTAMP - INTERVAL '1 second'), ('r2', 'a', 'completed', 'manual', LOCALTIMESTAMP)`, true},
		"needs a reboot, never reboots": {`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"},"reboot":{"reboot_policy":"never"}}`,
			`UPDATE hosts SET needs_reboot = true`, true},
		"needs a reboot, reboots if required": {`{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"},"reboot":{"reboot_policy":"if_required"}}`,
			`UPDATE hosts SET needs_reboot = true`, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.host("a", "")
			f.host("b", "")
			f.pkg("a", "openssl", "1", "2")
			f.policy("nightly", c.settings, "a", "b")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
			f.sweep(window, "", "")
			f.finishRuns("completed", "a")
			f.exec(c.setup)
			f.sweep(window.Add(time.Minute), "", "")
			if _, _, ring, _ := f.rollout("nightly"); (ring == 2) != c.passes {
				t.Errorf("ring %d, want passed %v", ring, c.passes)
			}
		})
	}
}

func (f *fixture) secPkg(hostID, name, current, available string) {
	f.t.Helper()
	f.pkg(hostID, name, current, available)
	f.exec(`UPDATE host_packages SET is_security_update = true WHERE id = $1 || '/' || $2`, hostID, name)
}

func TestLaterRingsOfASecurityPolicyInstallOnlySecurityUpdates(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.host("b", "")
	f.secPkg("a", "openssl", "1", "2")
	f.pkg("a", "vim", "9.1", "9.1")
	f.secPkg("b", "openssl", "1", "2")
	f.pkg("b", "vim", "9.0", "9.1")
	f.policy("sec", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","scope":"security"}}`, "a", "b")
	f.ring("sec", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("sec", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.secPkg("a", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	runs := f.take()
	if len(runs) != 1 || strings.Join(runs[0].Packages, ",") != "openssl" || !runs[0].Security {
		t.Fatalf("ring 2 of a security policy: %+v", runs)
	}
	if _, ok := runs[0].PackageVersions["vim"]; ok {
		t.Error("vim is not a security update")
	}
}

func TestAWindowCloseSendsRingHostsToTheNextWindow(t *testing.T) {
	f := newFixture(t)
	hosts := []string{"h1", "h2", "h3"}
	for _, h := range hosts {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":30,"timezone":"UTC","max_concurrent":1}}`, hosts...)
	f.ring("nightly", 1, 0, `[{"type":"host","id":"h1"},{"type":"host","id":"h2"},{"type":"host","id":"h3"}]`)
	f.sweep(window, "", "")
	if runs := f.take(); len(runs) != 2 {
		t.Fatalf("the batch takes two runs: %+v", runs)
	}
	f.exec(`UPDATE patch_runs SET status = 'timed_out', error_message = $1, completed_at = LOCALTIMESTAMP`, store.WindowClosedMessage)
	f.sweep(window.Add(3*time.Hour), "", "")
	id, status, _, reason := f.rollout("nightly")
	if status != policysched.RolloutRunning {
		t.Fatalf("a closed window must not halt the ring: %s %q", status, reason)
	}
	for _, h := range hosts {
		if st, _ := f.ringHost(id, h); st != policysched.RingHostPending {
			t.Errorf("%s: %s", h, st)
		}
	}
	f.sweep(nextDay, "", "")
	if runs := f.take(); len(runs) != 2 {
		t.Errorf("the next window takes the next two: %+v", runs)
	}
}

func TestNothingIsClaimedForACancelledRollout(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.busy["a"] = true
	f.sweep(window, "", "")
	id, _, _, _ := f.rollout("nightly")
	f.exec(`UPDATE rollout_ring_hosts SET status = 'running', patch_run_id = 'late-run', claimed_at = LOCALTIMESTAMP WHERE rollout_id = $1`, id)
	if err := store.NewPoliciesStore(f.d).CancelRollout(f.ctx, id, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.busy["a"] = false
	err := f.insertRun(policysched.Run{RunID: "late-run", HostID: "a", PolicyID: "nightly", RolloutID: id, RolloutHostID: f.ringHostID(id, "a")}, "queued")
	if !errors.Is(err, policysched.ErrClaimLost) {
		t.Errorf("a run for a cancelled rollout must not be created: %v", err)
	}
	f.exec(`UPDATE rollout_ring_hosts SET status = 'pending', patch_run_id = NULL WHERE rollout_id = $1`, id)
	f.sweep(window.Add(time.Minute), "", "")
	if n := f.count(`SELECT count(*) FROM patch_runs`); n != 0 {
		t.Errorf("runs after cancel: %d", n)
	}
	if n := f.count(`SELECT count(*) FROM rollout_ring_hosts WHERE rollout_id = $1 AND claimed_at IS NOT NULL AND status = 'running'`, id); n != 0 {
		t.Errorf("claims after cancel: %d", n)
	}
}

func (f *fixture) ringHostID(rolloutID, hostID string) string {
	f.t.Helper()
	var id string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = $2`, rolloutID, hostID).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func TestAVersionThatCannotBePinnedIsLeftOut(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b"} {
		f.host(h, "")
		f.os(h, "dnf", "Fedora Linux", "40")
		f.pkg(h, "openssl", "1:3.1-1.fc40", "1:3.2-1.fc40")
		f.pkg(h, "snap", "1.0^20240101git-1", "1.0^20240201git-1")
	}
	f.policy("nightly", ringedNightly, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "1:3.2-1.fc40", "1:3.2-1.fc40")
	f.pkg("a", "snap", "1.0^20240201git-1", "1.0^20240201git-1")
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	runs := f.take()
	id, _, _, _ := f.rollout("nightly")
	if len(runs) != 1 || strings.Join(runs[0].Packages, ",") != "openssl" {
		t.Fatalf("ring 2 run: %+v", runs)
	}
	if n := f.events(id, "not_verified"); n != 1 {
		t.Errorf("not_verified events: %d", n)
	}
}

func TestAPatchTuesdayRingWaitsForTheNextMonthsWindow(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "web1"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.group("web", "web1")
	f.policy("pt", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"patch_tuesday","offset_days":1,"window_start":"02:00","window_minutes":60,"timezone":"Europe/London"}}`, "canary")
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pt', 'group', 'web')`)
	f.ring("pt", 1, 0, `[{"type":"host","id":"canary"}]`)
	f.ring("pt", 2, 0, `[{"type":"group","id":"web"}]`)

	june := time.Date(2026, 6, 10, 1, 5, 0, 0, time.UTC)
	f.sweep(june.Add(-24*time.Hour), "", "")
	if runs := f.take(); len(runs) != 0 {
		t.Fatalf("Patch Tuesday itself is not the window with offset_days 1: %+v", runs)
	}
	f.sweep(june, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "canary" || runs[0].Deadline == nil || !runs[0].Deadline.Equal(time.Date(2026, 6, 10, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("ring 1 in the June window (02:00 BST): %+v", runs)
	}
	f.finishRuns("completed", "canary")
	f.pkg("canary", "openssl", "2", "2")
	f.sweep(june.Add(time.Minute), "", "")
	f.sweep(june.Add(2*time.Minute), "", "")
	for _, at := range []time.Time{june.Add(3 * time.Minute), june.Add(24 * time.Hour), time.Date(2026, 7, 14, 1, 5, 0, 0, time.UTC)} {
		f.sweep(at, "", "")
		if runs := f.take(); len(runs) != 0 {
			t.Fatalf("ring 2 at %v must wait for the next matching window: %+v", at, runs)
		}
	}
	if _, status, ring, why := f.rollout("pt"); status != policysched.RolloutRunning || ring != 2 {
		t.Fatalf("waiting for a window never halts the ring: %s %d %s", status, ring, why)
	}
	july := time.Date(2026, 7, 15, 1, 5, 0, 0, time.UTC)
	f.sweep(july, "", "")
	runs = f.take()
	if len(runs) != 1 || runs[0].HostID != "web1" || runs[0].Ring != 2 || runs[0].Deadline == nil || !runs[0].Deadline.Equal(time.Date(2026, 7, 15, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("ring 2 in July's window, the day after Patch Tuesday: %+v", runs)
	}
}

func TestAnNthWeekdayPolicyFiresOnlyOnItsDay(t *testing.T) {
	f := newFixture(t)
	f.host("db", "")
	f.pkg("db", "openssl", "1", "2")
	f.policy("third-sunday", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"monthly_nth_weekday","nth":3,"weekday":0,"window_start":"02:00","window_minutes":120,"timezone":"Europe/London"}}`, "db")
	for _, at := range []time.Time{time.Date(2026, 6, 14, 1, 30, 0, 0, time.UTC), time.Date(2026, 6, 28, 1, 30, 0, 0, time.UTC)} {
		f.sweep(at, "", "")
		if runs := f.take(); len(runs) != 0 {
			t.Fatalf("%v is not the third Sunday: %+v", at, runs)
		}
	}
	f.sweep(time.Date(2026, 6, 21, 2, 30, 0, 0, time.UTC), "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].Deadline == nil || !runs[0].Deadline.Equal(time.Date(2026, 6, 21, 3, 0, 0, 0, time.UTC)) {
		t.Fatalf("the third Sunday, 02:00 to 04:00 BST: %+v", runs)
	}
}

func TestRunsAfterAResumeOrOverrideNameWhoAskedForThem(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES ('alice', 'alice', 'alice@example.test', 'admin', NOW()), ('bob', 'bob', 'bob@example.test', 'admin', NOW())`)
	f.policy("nightly", ringedNightly, "a", "b", "c")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.ring("nightly", 3, 0, `[{"type":"host","id":"c"}]`)
	f.sweep(window, "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].RequestedBy != nil {
		t.Fatalf("a scheduled ring run has no requester: %+v", runs)
	}
	f.finishRuns("failed", "a")
	f.sweep(window.Add(time.Minute), "", "")
	id, _, _, _ := f.rollout("nightly")
	ps := store.NewPoliciesStore(f.d)
	alice, bob := "alice", "bob"
	if err := ps.ResumeRollout(f.ctx, id, 1, &alice, nil); err != nil {
		t.Fatal(err)
	}
	f.sweep(window.Add(2*time.Minute), "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].RequestedBy == nil || *runs[0].RequestedBy != alice {
		t.Fatalf("the resumed host's run names alice: %+v", runs)
	}
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	day := func(n int) time.Time { return window.Add(time.Duration(n) * 24 * time.Hour) }
	f.sweep(window.Add(3*time.Minute), "", "")
	f.sweep(day(1), "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "b" || runs[0].RequestedBy != nil {
		t.Fatalf("a ring that started on its own has no requester: %+v", runs)
	}
	f.finishRuns("failed", "b")
	f.sweep(day(1).Add(time.Minute), "", "")
	if err := ps.OverrideRollout(f.ctx, id, 2, &bob, nil, nil); err != nil {
		t.Fatal(err)
	}
	f.sweep(day(2), "", "")
	f.sweep(day(3), "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "c" || runs[0].RequestedBy == nil || *runs[0].RequestedBy != bob {
		_, st, ring, why := f.rollout("nightly")
		t.Fatalf("the ring bob's override started names bob: %+v (%s %d %s)", runs, st, ring, why)
	}
}

func TestSkippingOneOfTwoFailedHostsKeepsTheHalt(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "a", "b", "c")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"c"}]`)
	f.sweep(window, "", "")
	f.finishRuns("failed", "a", "b")
	f.sweep(window.Add(time.Minute), "", "")
	id, status, _, _ := f.rollout("nightly")
	if status != policysched.RolloutHalted {
		t.Fatalf("halt: %s", status)
	}
	ps := store.NewPoliciesStore(f.d)
	if err := ps.SkipRolloutHost(f.ctx, id, "a", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutHalted {
		t.Fatalf("b still failed, so the rollout stays halted: %s", status)
	}
	if err := ps.SkipRolloutHost(f.ctx, id, "b", 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Fatalf("with no failed host left it runs: %s", status)
	}
}

func TestOverrideRecordsTheNextRingStarting(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	f.finishRuns("failed", "a")
	f.sweep(window.Add(time.Minute), "", "")
	id, _, _, _ := f.rollout("nightly")
	if err := store.NewPoliciesStore(f.d).OverrideRollout(f.ctx, id, 1, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = 'ring_started' AND (detail::jsonb ->> 'ring')::int = 2 AND detail::jsonb ->> 'by' = 'override'`, id); n != 1 {
		t.Errorf("override records ring 2 starting: %d", n)
	}
}

func TestSkipLiftsATimeoutHaltOnlyOnceNoHostIsStuck(t *testing.T) {
	setup := func(t *testing.T, stuck ...string) (*fixture, string) {
		f := newFixture(t)
		hosts := append([]string{"ok"}, stuck...)
		targets := []string{}
		for _, h := range hosts {
			f.host(h, "")
			f.pkg(h, "openssl", "1", "2")
			targets = append(targets, `{"type":"host","id":"`+h+`"}`)
		}
		f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":5}}`, hosts...)
		f.ring("nightly", 1, 0, "["+strings.Join(targets, ",")+"]")
		f.sweep(window, "", "")
		f.take()
		f.finishRuns("completed", "ok")
		f.pkg("ok", "openssl", "2", "2")
		f.sweep(window.Add(policysched.DefaultRingWait+time.Minute), "", "")
		id, status, _, reason := f.rollout("nightly")
		if status != policysched.RolloutHalted || !strings.Contains(reason, "did not pass") {
			t.Fatalf("timeout halt: %s %q", status, reason)
		}
		return f, id
	}
	t.Run("two stuck hosts", func(t *testing.T) {
		f, id := setup(t, "a", "b")
		ps := store.NewPoliciesStore(f.d)
		if err := ps.SkipRolloutHost(f.ctx, id, "a", 1, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutHalted {
			t.Fatalf("b is still stuck, so the rollout stays halted: %s", status)
		}
		if err := ps.SkipRolloutHost(f.ctx, id, "b", 1, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
			t.Fatalf("with no stuck host left it runs: %s", status)
		}
	})
	t.Run("one stuck host", func(t *testing.T) {
		f, id := setup(t, "a")
		if err := store.NewPoliciesStore(f.d).SkipRolloutHost(f.ctx, id, "a", 1, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
			t.Fatalf("skipping the only stuck host lifts the halt: %s", status)
		}
	})
}

func TestADisconnectedRunHaltsOnlyOnceTheAgentIsBackWithoutItsResult(t *testing.T) {
	const detail = "the agent disconnected during the run and its result never arrived"
	cases := map[string]struct {
		online, report, recovers bool
		want                     string
	}{
		"back online and reported":  {online: true, report: true, want: policysched.RolloutHalted},
		"still offline":             {online: false, report: true, want: policysched.RolloutRunning},
		"online but not reported":   {online: true, report: false, want: policysched.RolloutRunning},
		"recovers to a success run": {online: true, report: true, recovers: true, want: policysched.RolloutRunning},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.host("a", "")
			f.host("b", "")
			f.pkg("a", "openssl", "1", "2")
			f.policy("nightly", ringedNightly, "a", "b")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
			sweep := func(at time.Time) {
				t.Helper()
				deps := f.deps(at)
				deps.HostOnline = func(string, string) bool { return c.online }
				if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
					t.Fatal(err)
				}
			}
			sweep(window)
			f.take()
			f.finishRuns("agent_disconnected", "a")
			if c.recovers {
				f.exec(`UPDATE patch_runs SET status = 'completed', completed_at = LOCALTIMESTAMP - INTERVAL '1 second' WHERE host_id = 'a'`)
				f.pkg("a", "openssl", "2", "2")
			}
			if c.report {
				f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
			}
			sweep(window.Add(time.Minute))
			_, status, ring, reason := f.rollout("nightly")
			if status != c.want {
				t.Fatalf("status %s ring %d %q, want %s", status, ring, reason, c.want)
			}
			switch {
			case c.want == policysched.RolloutHalted:
				if !strings.Contains(reason, "a: "+detail) || strings.Contains(reason, " did not pass within ") {
					t.Errorf("the halt names the lost result and is not a timeout halt: %q", reason)
				}
			case c.recovers:
				if ring != 2 {
					t.Errorf("a run that recovers to success passes the ring: ring %d", ring)
				}
			default:
				if ring != 1 {
					t.Errorf("the ring keeps waiting: ring %d", ring)
				}
				sweep(window.Add(policysched.DefaultRingWait + 2*time.Minute))
				if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutHalted || !strings.Contains(reason, " did not pass within ") || !strings.Contains(reason, "waiting for it to reconnect and report") {
					t.Errorf("at the end of the wait it halts as a timeout naming the disconnect: %s %q", status, reason)
				}
			}
		})
	}
}

func disconnectedRollout(t *testing.T, hosts ...string) (*fixture, func(at time.Time, online bool)) {
	t.Helper()
	f := newFixture(t)
	targets := []string{}
	for _, h := range append(hosts, "z") {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
		if h != "z" {
			targets = append(targets, `{"type":"host","id":"`+h+`"}`)
		}
	}
	f.policy("nightly", ringedNightly, append(hosts, "z")...)
	f.ring("nightly", 1, 0, "["+strings.Join(targets, ",")+"]")
	f.ring("nightly", 2, 0, `[{"type":"host","id":"z"}]`)
	sweep := func(at time.Time, online bool) {
		t.Helper()
		deps := f.deps(at)
		deps.HostOnline = func(string, string) bool { return online }
		if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
			t.Fatal(err)
		}
	}
	sweep(window, true)
	f.take()
	return f, sweep
}

func TestALateResultClearsADisconnectFailure(t *testing.T) {
	t.Run("late success", func(t *testing.T) {
		f, sweep := disconnectedRollout(t, "a")
		f.finishRuns("agent_disconnected", "a")
		f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
		sweep(window.Add(time.Minute), true)
		id, status, _, _ := f.rollout("nightly")
		if status != policysched.RolloutHalted {
			t.Fatalf("a mid-patch report halts first: %s", status)
		}
		f.exec(`UPDATE patch_runs SET status = 'completed', completed_at = LOCALTIMESTAMP - INTERVAL '1 second' WHERE host_id = 'a'`)
		f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
		f.pkg("a", "openssl", "2", "2")
		sweep(window.Add(2*time.Minute), true)
		if _, status, ring, reason := f.rollout("nightly"); status != policysched.RolloutRunning || ring != 2 {
			t.Fatalf("the late success clears the failure and the rollout continues: %s ring %d %q", status, ring, reason)
		}
		if f.count(`SELECT count(*) FROM rollout_events WHERE rollout_id = $1 AND event = 'resumed' AND detail::jsonb ->> 'by' = 'late_result'`, id) != 1 {
			t.Error("the un-halt is recorded")
		}
	})
	t.Run("late failure", func(t *testing.T) {
		f, sweep := disconnectedRollout(t, "a")
		f.finishRuns("agent_disconnected", "a")
		f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
		sweep(window.Add(time.Minute), true)
		f.exec(`UPDATE patch_runs SET status = 'failed' WHERE host_id = 'a'`)
		sweep(window.Add(2*time.Minute), true)
		id, status, _, _ := f.rollout("nightly")
		if st, _ := f.ringHost(id, "a"); status != policysched.RolloutHalted || st != policysched.RingHostFailed || f.detail(id, "a") != "patch run failed" {
			t.Errorf("a late failure stays failed under its real reason: %s %s %q", status, st, f.detail(id, "a"))
		}
	})
	t.Run("halt with another cause", func(t *testing.T) {
		f, sweep := disconnectedRollout(t, "a", "b")
		f.finishRuns("agent_disconnected", "a")
		f.finishRuns("failed", "b")
		f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
		sweep(window.Add(time.Minute), true)
		f.exec(`UPDATE patch_runs SET status = 'completed', completed_at = LOCALTIMESTAMP - INTERVAL '1 second' WHERE host_id = 'a'`)
		f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
		f.pkg("a", "openssl", "2", "2")
		sweep(window.Add(2*time.Minute), true)
		id, status, _, _ := f.rollout("nightly")
		if st, _ := f.ringHost(id, "a"); status != policysched.RolloutHalted || st == policysched.RingHostFailed {
			t.Errorf("a heals but b's failure keeps the rollout halted: %s, a %s", status, st)
		}
	})
}

func TestADisconnectedRunWaitsForAReportAfterTheReconnect(t *testing.T) {
	f, _ := disconnectedRollout(t, "a")
	f.finishRuns("agent_disconnected", "a")
	f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
	deps := f.deps(window.Add(time.Minute))
	deps.HostOnline = func(string, string) bool { return true }
	deps.HostConnectedAt = func(string, string) (time.Time, bool) { return time.Now().Add(time.Hour), true }
	if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
		t.Fatal(err)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Errorf("a report from before the reconnect does not count: %s", status)
	}
}

func TestResumeRetriesAHostWhoseAgentDisconnected(t *testing.T) {
	for name, halt := range map[string]func(f *fixture, sweep func(time.Time, bool)){
		"after the disconnect failure": func(f *fixture, sweep func(time.Time, bool)) {
			f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
			sweep(window.Add(time.Minute), true)
		},
		"after the disconnect timeout": func(f *fixture, sweep func(time.Time, bool)) {
			sweep(window.Add(policysched.DefaultRingWait+time.Minute), false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, sweep := disconnectedRollout(t, "a")
			f.finishRuns("agent_disconnected", "a")
			halt(f, sweep)
			id, status, _, reason := f.rollout("nightly")
			if status != policysched.RolloutHalted {
				t.Fatalf("halt: %s %q", status, reason)
			}
			if err := store.NewPoliciesStore(f.d).ResumeRollout(f.ctx, id, 1, nil, nil); err != nil {
				t.Fatal(err)
			}
			if st, _ := f.ringHost(id, "a"); st != policysched.RingHostPending {
				t.Fatalf("one resume resets the host: %s", st)
			}
			sweep(nextDay, true)
			if runs := f.take(); len(runs) != 1 || runs[0].HostID != "a" {
				t.Fatalf("the retry run is created: %+v", runs)
			}
			if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = 'a'`); n != 2 {
				t.Errorf("the retry run is stored beside the disconnected one: %d runs", n)
			}
		})
	}
}

func TestALateReportOnASupersededDisconnectedRunIsRefusedCleanly(t *testing.T) {
	f, sweep := disconnectedRollout(t, "a")
	f.finishRuns("agent_disconnected", "a")
	var oldID string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM patch_runs WHERE host_id = 'a'`).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE hosts SET last_full_report_at = LOCALTIMESTAMP WHERE id = 'a'`)
	sweep(window.Add(time.Minute), true)
	id, _, _, _ := f.rollout("nightly")
	if err := store.NewPoliciesStore(f.d).ResumeRollout(f.ctx, id, 1, nil, nil); err != nil {
		t.Fatal(err)
	}
	var status, msg, cause string
	if err := f.d.RawQueryRow(f.ctx, `SELECT status, COALESCE(error_message, ''), COALESCE(failure_cause, '') FROM patch_runs WHERE id = $1`, oldID).Scan(&status, &msg, &cause); err != nil {
		t.Fatal(err)
	}
	if status != "failed" || msg != store.SupersededDisconnectedRunMessage || cause != "agent_disconnected" {
		t.Fatalf("resume ends the lost run: %s %q, cause %q", status, msg, cause)
	}
	sweep(nextDay, true)
	runs := f.take()
	if len(runs) != 1 {
		t.Fatalf("retry %+v", runs)
	}
	ps := store.NewPatchRunsStore(f.d)
	for _, os := range []string{"linux", "windows"} {
		for _, stage := range []string{"started", "completed", "failed", "cancelled"} {
			ended, err := ps.UpdateOutput(f.ctx, oldID, os, stage, "late output", "")
			if err != nil || ended {
				t.Errorf("%s %s on the superseded run: ended %t, %v", os, stage, ended, err)
			}
		}
	}
	if err := f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, oldID).Scan(&status); err != nil || status != "failed" {
		t.Errorf("the superseded run stays failed: %s %v", status, err)
	}
	if err := f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, runs[0].RunID).Scan(&status); err != nil || status != "queued" {
		t.Errorf("the retry run is unaffected: %s %v", status, err)
	}
}

func TestALateCompletionBlockedByTheRolloutIndexIsNotAServerError(t *testing.T) {
	f, sweep := disconnectedRollout(t, "a")
	f.finishRuns("agent_disconnected", "a")
	var oldID string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM patch_runs WHERE host_id = 'a'`).Scan(&oldID); err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE rollout_ring_hosts SET status = 'pending', patch_run_id = NULL WHERE host_id = 'a'`)
	sweep(window.Add(time.Minute), true)
	if runs := f.take(); len(runs) != 1 {
		t.Fatalf("retry beside the disconnected run: %+v", runs)
	}
	if _, err := store.NewPatchRunsStore(f.d).UpdateOutput(f.ctx, oldID, "linux", "completed", "late", ""); !errors.Is(err, store.ErrPolicyClaimLost) {
		t.Errorf("the index conflict is mapped, and the handler ignores it: %v", err)
	}
}
