package policysched_test

import (
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) override(hostID, schedule string) {
	f.t.Helper()
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, $2::jsonb)
	        ON CONFLICT (host_id) DO UPDATE SET settings = EXCLUDED.settings`, hostID, `{"version":1,`+schedule+`}`)
}

func (f *fixture) ringDetail(rolloutID, hostID string) string {
	f.t.Helper()
	var detail *string
	if err := f.d.RawQueryRow(f.ctx, `SELECT detail FROM rollout_ring_hosts WHERE rollout_id = $1 AND host_id = $2`, rolloutID, hostID).Scan(&detail); err != nil {
		f.t.Fatalf("ring host %s: %v", hostID, err)
	}
	return deref(detail)
}

func (f *fixture) hostRuns(hostID string) int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM patch_runs WHERE host_id = $1`, hostID)
}

func hostsOf(runs []policysched.Run) string {
	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.HostID
	}
	return strings.Join(ids, ",")
}

const manualTrigger = `"schedule":{"trigger":"manual"}`

func TestARolloutLeavesOutHostsSetToManual(t *testing.T) {
	for name, tc := range map[string]struct {
		settings string
		ringTwo  time.Time
	}{
		"recurring":    {ringedNightly, nextDay},
		"on available": {`{"version":1,"schedule":{"trigger":"on_available"}}`, window.Add(2 * time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			for _, h := range []string{"a-manual", "b", "c-manual", "d"} {
				f.host(h, "")
				f.pkg(h, "openssl", "1", "2")
			}
			f.override("a-manual", manualTrigger)
			f.override("c-manual", manualTrigger)
			f.policy("nightly", tc.settings, "a-manual", "b", "c-manual", "d")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a-manual"},{"type":"host","id":"b"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"c-manual"},{"type":"host","id":"d"}]`)

			f.sweep(window, "", "")
			if runs := f.take(); hostsOf(runs) != "b" {
				t.Fatalf("ring 1 patched %q, want b only", hostsOf(runs))
			}
			id, _, _, _ := f.rollout("nightly")
			for _, h := range []string{"a-manual", "c-manual"} {
				if st, _ := f.ringHost(id, h); st != policysched.RingHostSkipped || !strings.Contains(f.ringDetail(id, h), "Manual") {
					t.Errorf("%s: %s %q, want it skipped with the reason", h, st, f.ringDetail(id, h))
				}
			}
			f.finishRuns("completed", "b")
			f.pkg("b", "openssl", "2", "2")
			f.sweep(window.Add(time.Minute), "", "")
			f.sweep(tc.ringTwo, "", "")
			if runs := f.take(); hostsOf(runs) != "d" {
				t.Fatalf("ring 2 patched %q, want d only", hostsOf(runs))
			}
			f.finishRuns("completed", "d")
			f.pkg("d", "openssl", "2", "2")
			f.sweep(tc.ringTwo.Add(time.Minute), "", "")
			if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutCompleted {
				t.Errorf("rollout %s %q, want it completed without the manual hosts", status, reason)
			}
			if n := f.hostRuns("a-manual") + f.hostRuns("c-manual"); n != 0 {
				t.Errorf("manual hosts got %d runs", n)
			}
		})
	}
}

func TestAHostSetToManualDuringARolloutIsLeftOutOfItsRing(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "a", "b", "c")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"b"}]`)
	f.ring("nightly", 3, 0, `[{"type":"host","id":"c"}]`)
	f.sweep(window, "", "")
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.override("b", manualTrigger)
	f.sweep(nextDay, "", "")
	id, status, ring, _ := f.rollout("nightly")
	if runs := f.take(); len(runs) != 0 {
		t.Fatalf("runs %+v", runs)
	}
	if st, _ := f.ringHost(id, "b"); st != policysched.RingHostSkipped || !strings.Contains(f.ringDetail(id, "b"), "Manual") {
		t.Errorf("b: %s %q", st, f.ringDetail(id, "b"))
	}
	if n := f.events(id, "host_skipped"); n != 1 {
		t.Errorf("host_skipped events: %d", n)
	}
	if status != policysched.RolloutRunning || ring != 3 {
		t.Errorf("the manual host holds the next ring back: %s ring %d", status, ring)
	}
}

func TestAHostOverrideDoesNotMoveTheRolloutsSchedule(t *testing.T) {
	for name, override := range map[string]string{
		"own window":   `"schedule":{"window_start":"05:00"}`,
		"on available": `"schedule":{"trigger":"on_available"}`,
		"manual":       manualTrigger,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			for _, h := range []string{"a", "b"} {
				f.host(h, "")
				f.pkg(h, "openssl", "1", "2")
			}
			f.override("a", override)
			f.policy("nightly", ringedNightly, "a", "b")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
			f.sweep(window.Add(-time.Hour), "", "")
			if n := f.count(`SELECT count(*) FROM rollouts`); n != 0 {
				t.Fatal("the rollout started outside the policy's window")
			}
			f.sweep(window, "", "")
			var b *policysched.Run
			for _, r := range f.take() {
				if r.HostID == "b" {
					b = &r
				}
			}
			end := time.Date(2026, 6, 1, 3, 0, 0, 0, time.UTC)
			if b == nil || b.Deadline == nil || !b.Deadline.Equal(end) {
				t.Fatalf("b must run in the policy's window: %+v", b)
			}
		})
	}
}

func TestAManualPolicyStartsNoRolloutForAHostsOwnSchedule(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.override("a", `"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","timezone":"UTC"}`)
	f.policy("byhand", `{"version":1,"schedule":{"trigger":"manual"}}`, "a", "b")
	f.ring("byhand", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	if runs := f.take(); len(runs) != 0 {
		t.Errorf("runs under a manual policy: %+v", runs)
	}
}

func TestARingHostWithItsOwnWindowRunsInThatWindow(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.override("a", `"schedule":{"window_start":"22:00","window_minutes":30}`)
	f.policy("nightly", ringedNightly, "a", "b", "c")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"c"}]`)
	f.sweep(window, "", "")
	if runs := f.take(); hostsOf(runs) != "b" {
		t.Fatalf("in the policy's window: %q, want b only", hostsOf(runs))
	}
	f.finishRuns("completed", "b")
	f.pkg("b", "openssl", "2", "2")
	f.sweep(window.Add(5*time.Hour), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Fatalf("a host waiting for its own window must not halt the ring: %s %q", status, reason)
	}
	own := time.Date(2026, 6, 1, 22, 5, 0, 0, time.UTC)
	f.sweep(own, "", "")
	runs := f.take()
	if hostsOf(runs) != "a" || runs[0].Deadline == nil || !runs[0].Deadline.Equal(time.Date(2026, 6, 1, 22, 30, 0, 0, time.UTC)) {
		t.Fatalf("in a's own window: %+v", runs)
	}
	f.sweep(own.Add(40*time.Minute), "", "")
	if _, status, _, reason := f.rollout("nightly"); status != policysched.RolloutRunning {
		t.Fatalf("the ring's wait counts from a's own window: %s %q", status, reason)
	}
	f.sweep(own.Add(policysched.DefaultRingWait), "", "")
	if _, status, _, _ := f.rollout("nightly"); status != policysched.RolloutHalted {
		t.Errorf("a run that does not finish within the wait halts the ring: %s", status)
	}
}

func TestARingHostWithItsOwnWindowGoesBackWhenThatWindowCloses(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.pkg("a", "openssl", "1", "2")
	f.host("b", "")
	f.pkg("b", "openssl", "1", "2")
	f.override("a", `"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"22:00","window_minutes":30,"timezone":"UTC"}`)
	f.policy("avail", `{"version":1,"schedule":{"trigger":"on_available"}}`, "a", "b")
	f.ring("avail", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	if runs := f.take(); hostsOf(runs) != "b" {
		t.Fatalf("outside a's window: %q, want b only", hostsOf(runs))
	}
	own := time.Date(2026, 6, 1, 22, 5, 0, 0, time.UTC)
	f.sweep(own, "", "")
	if runs := f.take(); hostsOf(runs) != "a" {
		t.Fatalf("in a's window: %q", hostsOf(runs))
	}
	f.exec(`UPDATE patch_runs SET status = 'timed_out', error_message = $1 WHERE host_id = 'a'`, store.WindowClosedMessage)
	f.finishRuns("completed", "b")
	f.sweep(own.Add(30*time.Minute), "", "")
	id, status, _, reason := f.rollout("avail")
	if st, _ := f.ringHost(id, "a"); st != policysched.RingHostPending || status != policysched.RolloutRunning {
		t.Fatalf("a: %s, rollout %s %q", st, status, reason)
	}
	f.sweep(own.Add(24*time.Hour), "", "")
	if runs := f.take(); hostsOf(runs) != "a" {
		t.Errorf("a's next window: %q", hostsOf(runs))
	}
}

func TestRingRunsFollowTheHostsOwnApprovalScopeAndReboot(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.exec(`UPDATE host_packages SET is_security_update = true`)
	f.override("a", `"schedule":{"approval":"approve_first","scope":"security"},"reboot":{"reboot_policy":"never"}`)
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"},"reboot":{"reboot_policy":"always"}}`, "a", "b")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
	f.sweep(window, "", "")
	runs := f.take()
	if hostsOf(runs) != "a,b" {
		t.Fatalf("runs %+v", runs)
	}
	if a := runs[0]; !a.PendingApproval || !a.Security || a.RebootPolicy != "never" {
		t.Errorf("a ignores its override: %+v", a)
	}
	if b := runs[1]; b.PendingApproval || b.Security || b.RebootPolicy != "always" {
		t.Errorf("b must follow the policy: %+v", b)
	}
}
