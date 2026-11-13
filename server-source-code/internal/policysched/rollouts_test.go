package policysched_test

import (
	"context"
	"encoding/json"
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
		f.exec(`UPDATE patch_runs SET status = $2, started_at = NOW(), completed_at = NOW() WHERE host_id = $1 AND status IN ('queued', 'scheduled', 'running')`, h, status)
	}
}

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
	runs = f.take()
	if len(runs) != 1 || runs[0].HostID != "web1" || strings.Join(runs[0].Packages, ",") != "openssl" || runs[0].PackageVersions["openssl"] != "2" || runs[0].Ring != 2 {
		t.Fatalf("ring 2 runs %+v", runs)
	}
	if st, _ := f.ringHost(id, "web2"); st != policysched.RingHostSucceeded {
		t.Errorf("web2 is offered 3, which ring 1 never installed, so it gets nothing: %s", st)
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
	f.sweep(window.Add(34*time.Minute), "", "")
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
	if err := ps.ResumeRollout(f.ctx, id, nil); err != nil {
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
	if err := ps.SkipRolloutHost(f.ctx, id, "a", nil); err != nil {
		t.Fatal(err)
	}
	if err := ps.ResumeRollout(f.ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	sweep(window.Add(4 * time.Minute))
	if _, status, ring, _ := f.rollout("nightly"); status != policysched.RolloutRunning || ring != 2 {
		t.Fatalf("after skipping a: %s ring %d", status, ring)
	}
	sweep(window.Add(5 * time.Minute))
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "c" || runs[0].PackageVersions["openssl"] != "2" {
		t.Fatalf("ring 2 run for c: %+v", runs)
	}
	f.finishRuns("failed", "c")
	sweep(window.Add(6 * time.Minute))
	if err := ps.OverrideRollout(f.ctx, id, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutCompleted {
		t.Errorf("override on the last ring completes the rollout: %s", status)
	}
	for _, ev := range []string{"halted", "resumed", "host_skipped", "override", "completed"} {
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
		"reboot": func(f *fixture) { f.exec(`UPDATE hosts SET needs_reboot = true`) },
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
				deps.HostOnline = func(string) bool { return name != "offline" }
				if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
					t.Fatal(err)
				}
			}
			sweep(window)
			f.finishRuns("completed", "a")
			setup(f)
			sweep(window.Add(time.Minute))
			if _, status, ring, _ := f.rollout("nightly"); status != policysched.RolloutRunning || ring != 1 {
				t.Fatalf("the gate let ring 2 start: %s ring %d", status, ring)
			}
			sweep(window.Add(policysched.DefaultRingWait + time.Minute))
			_, status, _, reason := f.rollout("nightly")
			want := map[string]string{"offline": "offline", "no report": "no inventory report", "reboot": "reboot is pending"}[name]
			if status != policysched.RolloutHalted || !strings.Contains(reason, want) {
				t.Errorf("after the ring's wait: %s %q, want %q", status, reason, want)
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
	if st, _ := f.ringHost(id, "b"); st != policysched.RingHostSkipped {
		t.Errorf("ring 1 verified nothing, so b gets nothing: %s", st)
	}
	if n := f.count(`SELECT count(*) FROM patch_runs`); n != 0 {
		t.Errorf("runs %d", n)
	}
	if n := f.count(`SELECT count(*) FROM rollouts`); n != 1 {
		t.Errorf("rollouts %d", n)
	}
}
