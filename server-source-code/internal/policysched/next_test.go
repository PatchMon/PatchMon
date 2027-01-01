package policysched_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) next(hostID, orgTZ string, now time.Time) policysched.Next {
	f.t.Helper()
	n, err := policysched.NextFor(f.ctx, f.d, hostID, orgTZ, now)
	if err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) wantWindow(at time.Time, want string, notBefore bool) policysched.Next {
	f.t.Helper()
	n := f.next("h", "", at)
	if n.Kind != policysched.NextWindow || n.Start.UTC().Format("2006-01-02 15:04") != want || n.NotBefore != notBefore {
		f.t.Errorf("at %s: %s %s, not before %v; want %s, %v", at.Format(time.RFC3339), n.Kind, n.Start.UTC(), n.NotBefore, want, notBefore)
	}
	return n
}

// The sweep a second before the start must do nothing for the host, and the one at the start must patch it.
func TestTheNextWindowIsTheOneTheSchedulerFires(t *testing.T) {
	for name, tc := range map[string]struct{ schedule, orgTZ, now, want, zone string }{
		"daily":                            {`"recurrence":"daily","window_start":"02:00","timezone":"UTC"`, "", "2026-06-01T05:00:00Z", "2026-06-02T02:00:00Z", "UTC"},
		"the policy's zone":                {`"recurrence":"weekly","weekdays":[0],"window_start":"02:00","timezone":"Europe/London"`, "America/New_York", "2026-07-01T00:00:00Z", "2026-07-05T01:00:00Z", "Europe/London"},
		"the organisation's zone":          {`"recurrence":"daily","window_start":"22:00"`, "America/New_York", "2026-07-01T12:00:00Z", "2026-07-02T02:00:00Z", "America/New_York"},
		"the day before clocks go forward": {`"recurrence":"daily","window_start":"02:00","timezone":"Europe/London"`, "", "2027-03-26T12:00:00Z", "2027-03-27T02:00:00Z", "Europe/London"},
		"a time clocks skip":               {`"recurrence":"daily","window_start":"01:30","timezone":"Europe/London"`, "", "2027-03-27T12:00:00Z", "2027-03-28T01:30:00Z", "Europe/London"},
		"the day after clocks go forward":  {`"recurrence":"daily","window_start":"02:00","timezone":"Europe/London"`, "", "2027-03-28T12:00:00Z", "2027-03-29T01:00:00Z", "Europe/London"},
		"a time that comes twice":          {`"recurrence":"daily","window_start":"01:30","timezone":"Europe/London"`, "", "2026-10-24T12:00:00Z", "2026-10-25T01:30:00Z", "Europe/London"},
		"half an hour change":              {`"recurrence":"daily","window_start":"02:15","timezone":"Australia/Lord_Howe"`, "", "2026-10-03T00:00:00Z", "2026-10-03T15:45:00Z", "Australia/Lord_Howe"},
		"the last weekday":                 {`"recurrence":"monthly_nth_weekday","nth":"last","weekday":5,"window_start":"23:00","timezone":"UTC"`, "", "2026-06-01T00:00:00Z", "2026-06-26T23:00:00Z", "UTC"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.host("h", "")
			f.updates("h", 1, false)
			f.policy("p", `{"version":1,"schedule":{"trigger":"recurring","window_minutes":120,`+tc.schedule+`}}`, "h")
			now, _ := time.Parse(time.RFC3339, tc.now)
			n := f.next("h", tc.orgTZ, now)
			if n.Kind != policysched.NextWindow || n.Start.Format(time.RFC3339) != tc.want || n.End.Sub(n.Start) != 2*time.Hour || n.Location.String() != tc.zone || n.NotBefore || n.PolicyName != "p-name" {
				t.Fatalf("%+v", n)
			}
			for _, at := range []time.Time{now, n.Start.Add(-time.Second)} {
				f.sweepIn(at, tc.orgTZ)
				if runs := f.take(); len(runs) != 0 {
					t.Fatalf("a run at %s: %+v", at, runs)
				}
			}
			f.sweepIn(n.Start, tc.orgTZ)
			if runs := f.take(); len(runs) != 1 || !runs[0].FireAt.Equal(n.Start) || !runs[0].Deadline.Equal(n.End) {
				t.Fatalf("runs at the start: %+v", runs)
			}
			if after := f.next("h", tc.orgTZ, n.Start.Add(time.Minute)); !after.Start.After(n.End) {
				t.Errorf("the window that has patched the host is shown again: %+v", after)
			}
		})
	}
}

func (f *fixture) sweepIn(now time.Time, orgTZ string) {
	f.t.Helper()
	d := f.deps(now)
	d.OrgTimezone = func(context.Context) string { return orgTZ }
	if _, err := policysched.Sweep(f.ctx, f.d, "", "", d); err != nil {
		f.t.Fatal(err)
	}
}

func TestNextWithoutAFixedWindow(t *testing.T) {
	f := newFixture(t)
	f.host("h", "")
	if n := f.next("h", "", window); n.Kind != policysched.NextNothing {
		t.Errorf("no policy: %+v", n)
	}
	if _, err := policysched.NextFor(f.ctx, f.d, "missing", "", window); !errors.Is(err, policy.ErrHostNotFound) {
		t.Errorf("missing host: %v", err)
	}
	f.policy("p", `{"version":1}`, "h")
	for _, tc := range []struct{ schedule, want string }{
		{`{"trigger":"manual"}`, policysched.NextNothing},
		{`{"trigger":"recurring","recurrence":"weekly"}`, policysched.NextNothing},
		{`{"trigger":"on_available"}`, policysched.NextAvailable},
		{`{"trigger":"on_available_delay","delay_minutes":5}`, policysched.NextAvailable},
		{`{"trigger":"recurring","recurrence":"daily","window_start":"02:00","timezone":"UTC"}`, policysched.NextWindow},
	} {
		f.exec(`UPDATE policies SET settings = jsonb_build_object('version', 1, 'schedule', $1::jsonb) WHERE id = 'p'`, tc.schedule)
		if n := f.next("h", "", window); n.Kind != tc.want {
			t.Errorf("%s: %+v", tc.schedule, n)
		}
	}
	n := f.wantWindow(window.Add(10*time.Minute), "2026-06-01 02:00", false)
	if n.End.Sub(n.Start) != time.Hour {
		t.Errorf("an open window that has not patched the host yet: %+v", n)
	}
	f.exec(`UPDATE hosts SET status = 'pending' WHERE id = 'h'`)
	if n := f.next("h", "", window); n.Kind != policysched.NextNothing {
		t.Errorf("a host that never reported: %+v", n)
	}
}

func TestACoordinationRuleOnlyMakesTheStartUncertainWhenItHoldsPatchRuns(t *testing.T) {
	f := newFixture(t)
	f.host("h", "")
	f.policy("p", ringedNightly, "h")
	f.exec(`INSERT INTO coordination_rules (id, name, kind, limit_count, reboots_only, enabled) VALUES ('r', 'r', 'max_concurrent', 1, true, true)`)
	f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES ('r', 'host', 'h', 'member')`)
	at := window.Add(-time.Hour)
	f.wantWindow(at, "2026-06-01 02:00", false)
	f.exec(`UPDATE coordination_rules SET reboots_only = false`)
	f.wantWindow(at, "2026-06-01 02:00", true)
	f.exec(`UPDATE coordination_rules SET enabled = false`)
	f.wantWindow(at, "2026-06-01 02:00", false)
}

// In every step of a rollout the host must not be patched before the time that is shown.
func TestNextInARolloutIsNeverLaterThanTheRun(t *testing.T) {
	for _, tc := range []struct {
		soak int
		own  string
	}{{0, ""}, {30, ""}, {30 * 60, ""}, {0, `{"version":1,"schedule":{"window_start":"05:00"}}`}, {0, `{"version":1,"schedule":{"window_start":"02:30","window_minutes":60}}`}} {
		t.Run(fmt.Sprintf("soak %d own %v", tc.soak, tc.own != ""), func(t *testing.T) {
			f := newFixture(t)
			for _, h := range []string{"canary", "h", "alone"} {
				f.host(h, "")
				f.pkg(h, "openssl", "1", "2")
			}
			f.policy("nightly", ringedNightly, "canary", "h", "alone")
			f.ring("nightly", 1, tc.soak, `[{"type":"host","id":"canary"}]`)
			f.ring("nightly", 2, 0, `[{"type":"host","id":"h"}]`)
			if tc.own != "" {
				f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h', $1::jsonb)`, tc.own)
			}
			if n := f.next("alone", "", window); n.Kind != policysched.NextNothing {
				t.Errorf("a host in no ring: %+v", n)
			}
			type said struct{ at, start time.Time }
			var shown []said
			for at := window.Add(-10 * time.Minute); at.Before(window.Add(96 * time.Hour)); at = at.Add(10 * time.Minute) {
				n := f.next("h", "", at)
				if n.Kind != policysched.NextWindow || !n.NotBefore {
					t.Fatalf("at %s: %+v", at, n)
				}
				shown = append(shown, said{at, n.Start})
				f.sweep(at, "", "")
				for _, r := range f.take() {
					if r.HostID == "canary" {
						f.finishRuns("completed", "canary")
						f.pkg("canary", "openssl", "2", "2")
						continue
					}
					for _, s := range shown {
						if s.start.After(at) {
							t.Errorf("at %s the line said not before %s, and the run came at %s", s.at, s.start, at)
						}
					}
					if last := shown[len(shown)-1]; last.start.After(at) || at.Sub(last.start) > time.Hour {
						t.Errorf("just before the run at %s the line said %s", at, last.start)
					}
					return
				}
			}
			t.Fatal("the host was never patched")
		})
	}
}

func TestAHaltedRolloutGivesNoDate(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "h"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "canary", "h")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"canary"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"h"}]`)
	f.wantWindow(window.Add(-time.Hour), "2026-06-02 02:00", true)
	f.sweep(window, "", "")
	f.take()
	f.finishRuns("failed", "canary")
	f.sweep(window.Add(time.Minute), "", "")
	for _, h := range []string{"canary", "h"} {
		if n := f.next(h, "", window.Add(2*time.Minute)); n.Kind != policysched.NextHalted || n.PolicyName != "nightly-name" {
			t.Errorf("%s: %+v", h, n)
		}
	}
	f.exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"trigger":"manual"}}'`)
	if n := f.next("h", "", window.Add(2*time.Minute)); n.Kind != policysched.NextNothing {
		t.Errorf("a manual policy: %+v", n)
	}
}

func TestAHostWhoseRunRanOutOfItsWindowWaitsForTheNextOne(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"canary", "h"} {
		f.host(h, "")
		f.pkg(h, "openssl", "1", "2")
	}
	f.policy("nightly", ringedNightly, "canary", "h")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"canary"}]`)
	f.ring("nightly", 2, 0, `[{"type":"host","id":"h"}]`)
	f.sweep(window, "", "")
	f.finishRuns("completed", "canary")
	f.pkg("canary", "openssl", "2", "2")
	f.sweep(window.Add(time.Minute), "", "")
	f.take()
	f.sweep(nextDay, "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "h" {
		t.Fatalf("ring 2: %+v", runs)
	}
	f.exec(`UPDATE patch_runs SET status = 'timed_out', error_message = $1, completed_at = LOCALTIMESTAMP WHERE host_id = 'h'`, store.WindowClosedMessage)
	closed := nextDay.Add(61 * time.Minute)
	f.wantWindow(closed, "2026-06-03 02:00", true)
	f.sweep(closed, "", "")
	f.wantWindow(closed.Add(time.Minute), "2026-06-03 02:00", true)
	f.sweep(nextDay.Add(24*time.Hour), "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].HostID != "h" {
		t.Fatalf("the next window: %+v", runs)
	}
}
