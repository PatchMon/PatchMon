package policysched_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t    *testing.T
	d    *database.DB
	ctx  context.Context
	mu   sync.Mutex
	runs []policysched.Run
	busy map[string]bool
	fail func(r policysched.Run) error
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, d: pgtest.OpenEmpty(t), busy: map[string]bool{}}
	f.ctx = context.Background()
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *fixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (f *fixture) host(id string, perms string) {
	f.t.Helper()
	var p any
	if perms != "" {
		p = perms
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, agent_permissions, last_update)
	        VALUES ($1, $1, 'linux', '1', NOW(), $1, $1, $2::jsonb, NOW() - INTERVAL '2 hours')`, id, p)
}

func (f *fixture) policy(id, settings string, hosts ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ($1, $1 || '-name', 10, $2::jsonb)`, id, settings)
	for _, h := range hosts {
		f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, id, h)
	}
}

func (f *fixture) updates(hostID string, n int, security bool) {
	f.t.Helper()
	for i := range n {
		pkg := hostID + "-pkg-" + string(rune('a'+i))
		f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ($1, $1, NOW()) ON CONFLICT DO NOTHING`, pkg)
		f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, is_security_update)
		        VALUES ($1, $2, $3, '1', '2', true, $4)`, hostID+"-"+pkg, hostID, pkg, security)
	}
}

func (f *fixture) createRun(_ context.Context, r policysched.Run) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.busy[r.HostID] {
		return "", policysched.ErrOpenRun
	}
	if f.fail != nil {
		if err := f.fail(r); err != nil {
			return "", err
		}
	}
	if err := f.insertRun(r, "queued"); err != nil {
		return "", err
	}
	f.runs = append(f.runs, r)
	return r.RunID, nil
}

// insertRun creates the run through the store with the scheduler's claim, as CreatePolicyRun does.
func (f *fixture) insertRun(r policysched.Run, status string) error {
	opts := &store.CreateRunOpts{InitialStatus: status, PolicyClaim: &store.PolicyClaim{PolicyID: r.PolicyID, FireAt: r.FireAt, RolloutHostID: r.RolloutHostID}, DispatchDeadline: r.Deadline}
	if r.BatchID != "" {
		opts.BatchID = &r.BatchID
	}
	name := r.PolicyName
	_, err := store.NewPatchRunsStore(f.d).CreateRun(hostctx.WithDB(context.Background(), f.d), r.RunID, r.HostID, r.RunID, "patch_all",
		nil, nil, nil, false, nil, nil, &name, r.Snapshot(), opts)
	if errors.Is(err, store.ErrPolicyClaimLost) {
		return policysched.ErrClaimLost
	}
	return err
}

func (f *fixture) deps(now time.Time) policysched.Deps {
	return policysched.Deps{Now: func() time.Time { return now }, CreateRun: f.createRun}
}

func (f *fixture) sweep(now time.Time, contextHost, only string) policysched.Result {
	f.t.Helper()
	res, err := policysched.Sweep(f.ctx, f.d, contextHost, only, f.deps(now))
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) take() []policysched.Run {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.runs
	f.runs = nil
	return out
}

const daily0200 = `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC"}}`

var window = time.Date(2026, 6, 1, 2, 10, 0, 0, time.UTC)

func TestRecurringFiresOncePerWindow(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.policy("nightly", daily0200, "h1", "h2")

	if res := f.sweep(window.Add(-15*time.Minute), "", ""); res.Created != 0 {
		t.Fatalf("fired before the window: %+v", res)
	}
	res := f.sweep(window, "", "")
	runs := f.take()
	if res.Fired != 1 || len(runs) != 2 || runs[0].FireAt == nil || !runs[0].FireAt.Equal(time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("first sweep in the window: %+v %+v", res, runs)
	}
	if runs[0].PolicyID != "nightly" || runs[0].Trigger != "recurring" || runs[0].RebootPolicy != "never" || runs[0].PendingApproval || runs[0].BatchID == "" {
		t.Errorf("run %+v", runs[0])
	}
	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	for _, again := range []time.Time{window, window.Add(time.Minute), window.Add(40 * time.Minute)} {
		if res := f.sweep(again, "", ""); res.Created != 0 || res.Fired != 0 {
			t.Errorf("sweep at %v fired again after the hosts finished: %+v", again, res)
		}
	}
	if n := f.count(`SELECT count(*) FROM policy_fires WHERE policy_id = 'nightly'`); n != 1 {
		t.Errorf("policy_fires rows = %d", n)
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'policy_fired' AND details::jsonb ->> 'host_count' = '2'`); n != 1 {
		t.Errorf("policy_fired audit rows = %d", n)
	}
	if res := f.sweep(window.Add(24*time.Hour), "", ""); res.Created != 2 {
		t.Errorf("next day: %+v", res)
	}
}

func TestAnIncompleteRecurringWindowNeverFires(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.host("h3", "")
	f.policy("no-recurrence", `{"version":1,"schedule":{"scope":"security","trigger":"recurring"}}`, "h1")
	f.policy("weekly-no-days", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"weekly","window_start":"02:00"}}`, "h2")
	f.policy("monthly-no-day", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"monthly","window_start":"02:00"}}`, "h3")
	for _, h := range []string{"h1", "h2", "h3"} {
		f.updates(h, 1, true)
	}
	start := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for at := start; at.Before(start.AddDate(0, 0, 35)); at = at.Add(30 * time.Minute) {
		if res := f.sweep(at, "", ""); res.Created != 0 || res.Fired != 0 {
			t.Fatalf("sweep at %v fired an incomplete window: %+v %+v", at, res, f.take())
		}
	}
}

func TestWindowBatchesHostsWithTheirLimitAndStagger(t *testing.T) {
	f := newFixture(t)
	var hosts []string
	for _, h := range []string{"a", "b", "c"} {
		f.host(h, "")
		hosts = append(hosts, h)
	}
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":2,"stagger_seconds":60}}`, hosts...)
	f.busy["c"] = true
	f.sweep(window, "", "")
	runs := f.take()
	if len(runs) != 2 || runs[0].Stagger != 0 || runs[1].Stagger != time.Minute || runs[0].BatchID != runs[1].BatchID {
		t.Fatalf("runs %+v", runs)
	}
	var maxC, stagger int
	if err := f.d.RawQueryRow(f.ctx, `SELECT max_concurrent, stagger_seconds FROM patch_batches WHERE id = $1`, runs[0].BatchID).Scan(&maxC, &stagger); err != nil || maxC != 2 || stagger != 60 {
		t.Errorf("batch %d %d %v", maxC, stagger, err)
	}
	if n := f.count(`SELECT count(*) FROM policy_fires WHERE batch_id = $1`, runs[0].BatchID); n != 1 {
		t.Errorf("the fire does not name its batch")
	}
	delete(f.busy, "c")
	f.sweep(window.Add(5*time.Minute), "", "")
	late := f.take()
	if len(late) != 1 || late[0].HostID != "c" || late[0].BatchID != runs[0].BatchID || late[0].Stagger != 0 {
		t.Errorf("a host busy at the start is picked up later in the same window and batch: %+v", late)
	}
	if res := f.sweep(window.Add(61*time.Minute), "", ""); res.Created != 0 {
		t.Errorf("after the window: %+v", res)
	}
}

func TestOneSweepAtATimePerContext(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.policy("nightly", daily0200, "h1")
	f.exec(`INSERT INTO policy_scheduler_leases (name, holder, expires_at) VALUES ('sweep', 'other', NOW() + INTERVAL '1 minute')`)
	if res := f.sweep(window, "", ""); res.Locked || res.Created != 0 {
		t.Fatalf("a second process swept while the first held the lease: %+v", res)
	}
	if res := f.sweep(window, "", "h1"); !res.Locked {
		t.Errorf("the report hook uses its own per-host lease: %+v", res)
	}
	f.exec(`UPDATE policy_scheduler_leases SET expires_at = NOW() - INTERVAL '1 second' WHERE name = 'sweep'`)
	if res := f.sweep(window, "", ""); !res.Locked || res.Created != 1 {
		t.Fatalf("an expired lease must not block: %+v", res)
	}
	if n := f.count(`SELECT count(*) FROM policy_scheduler_leases`); n != 0 {
		t.Errorf("leases left behind: %d", n)
	}
}

func TestContextsAreSweptSeparately(t *testing.T) {
	a, b := newFixture(t), newFixture(t)
	a.host("a1", "")
	b.host("b1", "")
	a.policy("pa", daily0200, "a1")
	b.policy("pb", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"05:00","timezone":"UTC"}}`, "b1")
	now := time.Date(2026, 6, 1, 2, 5, 0, 0, time.UTC)
	ra, err := policysched.Sweep(hostctx.WithEntry(a.ctx, &hostctx.Entry{Host: "a.example.com"}), a.d, "a.example.com", "", a.deps(now))
	if err != nil {
		t.Fatal(err)
	}
	rb, err := policysched.Sweep(hostctx.WithEntry(b.ctx, &hostctx.Entry{Host: "b.example.com"}), b.d, "b.example.com", "", b.deps(now))
	if err != nil {
		t.Fatal(err)
	}
	runsA, runsB := a.take(), b.take()
	if ra.Created != 1 || len(runsA) != 1 || runsA[0].HostID != "a1" || runsA[0].ContextHost != "a.example.com" {
		t.Errorf("context A: %+v %+v", ra, runsA)
	}
	if rb.Created != 0 || len(runsB) != 0 {
		t.Errorf("context B's 05:00 window must not fire at 02:05, or pick up A's policy: %+v %+v", rb, runsB)
	}
	if n := b.count(`SELECT count(*) FROM policy_fires`); n != 0 {
		t.Errorf("fires in B's database: %d", n)
	}
	if n := a.count(`SELECT count(*) FROM audit_logs WHERE event = 'policy_fired' AND details::jsonb ->> 'context' = 'a.example.com'`); n != 1 {
		t.Errorf("audit in A's database names A: %d", n)
	}
}

func TestOnAvailableFiresOnNewUpdatesAndBacksOff(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"now", "later", "clean", "new"} {
		f.host(h, "")
	}
	f.exec(`UPDATE hosts SET status = 'pending' WHERE id = 'new'`)
	f.policy("instant", `{"version":1,"schedule":{"trigger":"on_available"}}`, "now", "clean", "new")
	f.policy("delayed", `{"version":1,"schedule":{"trigger":"on_available_delay","delay_minutes":30}}`, "later")
	f.updates("now", 2, false)
	f.updates("later", 1, false)
	f.updates("new", 1, false)
	t0 := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)

	res := f.sweep(t0, "", "")
	got := map[string]policysched.Run{}
	for _, r := range f.take() {
		got[r.HostID] = r
	}
	if len(got) != 2 || got["now"].Delay != 0 || got["later"].Delay != 30*time.Minute || got["now"].Fingerprint == "" ||
		got["now"].DispatchWait != policysched.DefaultDispatchWait {
		t.Fatalf("runs %+v (result %+v)", got, res)
	}
	for trigger, want := range map[string]int{"on_available": 1, "on_available_delay": 1} {
		if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'policy_fired' AND details::jsonb ->> 'trigger' = $1`, trigger); n != want {
			t.Errorf("policy_fired with trigger %s: %d", trigger, n)
		}
	}
	if again := f.sweep(t0.Add(time.Minute), "", ""); again.Created != 0 {
		t.Errorf("hosts with a queued policy run were queued again: %+v", again)
	}
	f.exec(`UPDATE patch_runs SET status = 'failed'`)
	f.exec(`UPDATE hosts SET last_update = NOW()`)
	if again := f.sweep(t0.Add(30*time.Minute), "", ""); again.Created != 0 {
		t.Errorf("the same pending updates were retried inside the back-off, after a ping: %+v", again)
	}
	if again := f.sweep(t0.Add(policysched.RetryBase+time.Minute), "", ""); again.Created != 2 {
		t.Errorf("after the back-off the same updates are tried once more: %+v", again)
	}
	f.exec(`UPDATE patch_runs SET status = 'failed'`)
	if again := f.sweep(t0.Add(2*policysched.RetryBase+2*time.Minute), "", ""); again.Created != 0 {
		t.Errorf("the second retry waits twice as long: %+v", again)
	}
	f.exec(`UPDATE host_packages SET available_version = '3' WHERE host_id = 'now'`)
	if again := f.sweep(t0.Add(2*policysched.RetryBase+3*time.Minute), "", ""); again.Created != 1 {
		t.Errorf("new pending updates fire at once: %+v", again)
	}
	if got := policysched.RetryAfter(10); got != policysched.RetryMax {
		t.Errorf("RetryAfter(10) = %v", got)
	}
}

func TestApprovalLocksOpenRunsAndRings(t *testing.T) {
	f := newFixture(t)
	f.host("approve", "")
	f.host("locked", `{"mode":"full","allow_reboot":false}`)
	f.host("busy", "")
	f.host("ringed", "")
	f.policy("approve", `{"version":1,"schedule":{"trigger":"on_available","approval":"approve_first"}}`, "approve")
	f.policy("reboots", `{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}`, "locked", "busy")
	f.policy("rings", `{"version":1,"schedule":{"trigger":"on_available"}}`, "ringed")
	f.exec(`INSERT INTO rollout_rings (id, policy_id, ordinal) VALUES ('ring1', 'rings', 1)`)
	for _, h := range []string{"approve", "locked", "busy", "ringed"} {
		f.updates(h, 1, false)
	}
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at) VALUES ('open', 'busy', 'j', 'patch_all', 'queued', NOW())`)

	res := f.sweep(time.Now(), "", "")
	got := map[string]policysched.Run{}
	for _, r := range f.take() {
		got[r.HostID] = r
	}
	if !got["approve"].PendingApproval {
		t.Errorf("approve_first: %+v", got["approve"])
	}
	if r, ok := got["locked"]; !ok || r.RebootPolicy != "never" {
		t.Errorf("allow_reboot false must force never: %+v", r)
	}
	if _, ok := got["busy"]; ok {
		t.Error("a host with an open run was queued again")
	}
	if _, ok := got["ringed"]; ok {
		t.Error("a policy with rings must not fire through the plain scheduler")
	}
	if res.Skipped != 1 {
		t.Errorf("result %+v", res)
	}
}

func TestReportHookChecksOneHostAndOnlyOnAvailable(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.host("h3", "")
	f.policy("instant", `{"version":1,"schedule":{"trigger":"on_available"}}`, "h1", "h2")
	f.policy("nightly", daily0200, "h3")
	f.updates("h1", 1, false)
	f.updates("h2", 1, false)
	f.sweep(time.Date(2026, 6, 1, 2, 5, 0, 0, time.UTC), "", "h1")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "h1" {
		t.Fatalf("report hook for h1: %+v", runs)
	}
	f.sweep(time.Date(2026, 6, 1, 2, 5, 0, 0, time.UTC), "", "h3")
	if runs := f.take(); len(runs) != 0 {
		t.Errorf("the report hook must not fire recurring windows: %+v", runs)
	}
}

func TestRefusedRunsAreNotRetriedEveryMinute(t *testing.T) {
	f := newFixture(t)
	f.host("w", "")
	f.host("a", "")
	f.policy("nightly", daily0200, "w")
	f.policy("instant", `{"version":1,"schedule":{"trigger":"on_available"}}`, "a")
	f.updates("a", 1, false)
	calls := map[string]int{}
	f.fail = func(r policysched.Run) error {
		calls[r.HostID]++
		return &policysched.RefusedError{Reason: "licence"}
	}
	for i := range 5 {
		f.sweep(window.Add(time.Duration(i)*time.Minute), "", "")
	}
	if calls["w"] != 1 || calls["a"] != 1 {
		t.Errorf("refused hosts were retried: %v", calls)
	}
	if n := f.count(`SELECT count(*) FROM policy_fire_hosts WHERE host_id = 'w' AND refusal = 'licence'`); n != 1 {
		t.Errorf("the window refusal is not recorded")
	}
	if n := f.count(`SELECT count(*) FROM policy_host_triggers WHERE host_id = 'a' AND refusal = 'licence'`); n != 1 {
		t.Errorf("the on-available refusal is not recorded")
	}
	f.sweep(window.Add(policysched.RetryBase+time.Minute), "", "")
	if calls["a"] != 2 {
		t.Errorf("the on-available host tries again after the back-off: %v", calls)
	}
}

func TestFailuresAndCancellationLeaveOneRunPerHostPerFire(t *testing.T) {
	f := newFixture(t)
	hosts := []string{"h1", "h2", "h3", "h4"}
	for _, h := range hosts {
		f.host(h, "")
	}
	f.policy("nightly", daily0200, hosts...)

	f.fail = func(r policysched.Run) error {
		if r.HostID == "h2" {
			return errors.New("queue is down")
		}
		return nil
	}
	res := f.sweep(window, "", "")
	if res.Created != 3 || res.Failures != 1 {
		t.Fatalf("enqueue failure: %+v", res)
	}
	f.fail = nil
	if res := f.sweep(window.Add(time.Minute), "", ""); res.Created != 1 {
		t.Fatalf("the failed host is retried in the window: %+v", res)
	}

	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	next := window.Add(24 * time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	f.fail = func(policysched.Run) error {
		calls++
		if calls == 2 {
			cancel()
			return context.Canceled
		}
		return nil
	}
	if _, err := policysched.Sweep(ctx, f.d, "", "", f.deps(next)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled sweep returned %v", err)
	}
	f.fail = nil
	f.sweep(next.Add(time.Minute), "", "")
	f.sweep(next.Add(2*time.Minute), "", "")
	for _, h := range hosts {
		if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = $1 AND policy_snapshot ->> 'fire_at' = '2026-06-02T02:00:00Z'`, h); n != 1 {
			t.Errorf("%s has %d runs for the cancelled fire", h, n)
		}
	}

	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	third := next.Add(24 * time.Hour)
	calls = 0
	f.fail = func(policysched.Run) error {
		calls++
		if calls == 2 {
			if _, err := f.d.Exec(context.Background(), `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
			    WHERE datname = current_database() AND pid <> pg_backend_pid()`); err != nil {
				t.Errorf("terminate: %v", err)
			}
		}
		return nil
	}
	_, _ = policysched.Sweep(context.Background(), f.d, "", "", f.deps(third))
	f.fail = nil
	f.sweep(third.Add(time.Minute), "", "")
	f.sweep(third.Add(3*time.Minute), "", "")
	for _, h := range hosts {
		if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = $1 AND policy_snapshot ->> 'fire_at' = '2026-06-03T02:00:00Z'`, h); n != 1 {
			t.Errorf("%s has %d runs after its connections were terminated", h, n)
		}
	}
}

func TestStaleClaimsAreRetakenAndFreshOnesAreNot(t *testing.T) {
	f := newFixture(t)
	f.host("dead", "")
	f.host("fresh", "")
	f.policy("nightly", daily0200, "dead", "fresh")
	fire := time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO policy_fires (policy_id, fire_at) VALUES ('nightly', $1)`, fire)
	f.exec(`INSERT INTO policy_fire_hosts (policy_id, fire_at, host_id, patch_run_id, claimed_at) VALUES
	        ('nightly', $1, 'dead', 'never-created', LOCALTIMESTAMP - INTERVAL '5 minutes'), ('nightly', $1, 'fresh', 'in-flight', LOCALTIMESTAMP - INTERVAL '30 seconds')`,
		fire)
	f.sweep(window, "", "")
	runs := f.take()
	if len(runs) != 1 || runs[0].HostID != "dead" {
		t.Errorf("runs %+v", runs)
	}
}

func TestSweepNeedsOnlyOneConnection(t *testing.T) {
	d, err := database.NewFromURL(context.Background(), pgtest.URL(t), 1, 1, &config.Config{DBConnectTimeout: 5})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	f := &fixture{t: t, d: d, ctx: context.Background(), busy: map[string]bool{}}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), `DELETE FROM hosts WHERE id = 'solo'`)
		_, _ = d.Exec(context.Background(), `DELETE FROM policies WHERE id = 'solo'`)
	})
	f.host("solo", "")
	f.policy("solo", daily0200, "solo")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := policysched.Sweep(ctx, d, "", "", f.deps(window))
	if err != nil || res.Created != 1 {
		t.Fatalf("a one-connection pool: %+v %v", res, err)
	}
}

func TestSweepCostAtFiveThousandHosts(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	f := newFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
	        SELECT 'h' || i, 'h' || i, 'linux', '1', NOW(), 'h' || i, 'h' || i FROM generate_series(1, 5000) i`)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'm' || i, 'h' || i, 'g' FROM generate_series(1, 5000) i`)
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'p', 10, '{"version":1,"schedule":{"trigger":"on_available"}}')`)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'group', 'g')`)
	f.exec(`INSERT INTO packages (id, name, updated_at) SELECT 'p' || i, 'p' || i, NOW() FROM generate_series(1, 20) i`)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update)
	        SELECT 'hp' || h || '-' || p, 'h' || h, 'p' || p, '1', '2', p <= 3 FROM generate_series(1, 5000) h, generate_series(1, 20) p`)
	start := time.Now()
	first := f.sweep(window, "", "")
	firstTook := time.Since(start)
	start = time.Now()
	idle := f.sweep(window.Add(time.Minute), "", "")
	idleTook := time.Since(start)
	t.Logf("5000 hosts: first sweep created %d (the batch cap) in %v; next sweep %v", first.Created, firstTook, idleTook)
	if first.Created != 2*policy.DefaultMaxConcurrent || idle.Created != 0 {
		t.Errorf("first %+v idle %+v", first, idle)
	}
	if idleTook > 5*time.Second {
		t.Errorf("an idle sweep of 5000 hosts took %v", idleTook)
	}
	if !strings.Contains(f.take()[0].BatchID, "-") {
		t.Error("on-available runs share the policy's batch")
	}
}

func TestRebootsDisabledForcesNever(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.policy("reboots", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","timezone":"UTC"},"reboot":{"reboot_policy":"always"}}`, "h1")
	deps := f.deps(window)
	deps.RebootsEnabled = func(context.Context) bool { return false }
	if _, err := policysched.Sweep(f.ctx, f.d, "", "", deps); err != nil {
		t.Fatal(err)
	}
	if runs := f.take(); len(runs) != 1 || runs[0].RebootPolicy != "never" {
		t.Errorf("runs %+v", runs)
	}
}

func TestAFireNeverQueuesMoreThanItsBatchCanUse(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	f := newFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
	        SELECT 'h' || i, 'h' || i, 'linux', '1', NOW(), 'h' || i, 'h' || i FROM generate_series(1, 2000) i`)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'm' || i, 'h' || i, 'g' FROM generate_series(1, 2000) i`)
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('p', 'p', 10,
	        '{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":50}}')`)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p', 'group', 'g')`)
	for i := 0; i < 25; i++ {
		res := f.sweep(window.Add(time.Duration(i)*time.Minute), "", "")
		if res.Created > 100 {
			t.Fatalf("sweep %d created %d runs for a batch of 50", i, res.Created)
		}
		if open := f.count(`SELECT count(*) FROM patch_runs WHERE status IN ('queued', 'scheduled', 'running')`); open > 100 {
			t.Fatalf("sweep %d left %d open runs", i, open)
		}
		f.take()
		f.exec(`UPDATE patch_runs SET status = 'completed' WHERE status = 'queued'`)
	}
	if n := f.count(`SELECT count(DISTINCT host_id) FROM patch_runs`); n != 2000 {
		t.Errorf("hosts reached within the window: %d", n)
	}
	if n := f.count(`SELECT count(*) FROM (SELECT host_id FROM patch_runs GROUP BY host_id HAVING count(*) > 1) x`); n != 0 {
		t.Errorf("%d hosts ran twice", n)
	}
	if n := f.count(`SELECT (details::jsonb ->> 'left_for_next_window')::int FROM audit_logs WHERE event = 'policy_fired' ORDER BY created_at LIMIT 1`); n != 1900 {
		t.Errorf("first policy_fired left_for_next_window = %d, want 1900", n)
	}
	if n := f.count(`SELECT reserved_slots FROM patch_batches`); n != 0 {
		t.Errorf("reserved_slots grew to %d", n)
	}
}

func TestAHungSweepPastClaimStaleNeverDoublesARun(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.policy("nightly", daily0200, "h1", "h2")
	release := make(chan struct{})
	var hung sync.Once
	first := f.deps(window)
	first.CreateRun = func(_ context.Context, r policysched.Run) (string, error) {
		waited := false
		hung.Do(func() { <-release; waited = true })
		err := f.insertRun(r, "scheduled")
		if waited && !errors.Is(err, policysched.ErrClaimLost) {
			t.Errorf("the hung sweep's insert after its claim was retaken: %v", err)
		}
		return r.RunID, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = policysched.Sweep(context.Background(), f.d, "", "", first)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for f.count(`SELECT count(*) FROM policy_fire_hosts`) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	f.exec(`UPDATE policy_fire_hosts SET claimed_at = LOCALTIMESTAMP - INTERVAL '5 minutes'`)
	f.exec(`UPDATE policy_scheduler_leases SET expires_at = NOW() - INTERVAL '1 second'`)
	second := f.deps(window.Add(time.Minute))
	second.CreateRun = func(_ context.Context, r policysched.Run) (string, error) {
		return r.RunID, f.insertRun(r, "scheduled")
	}
	if _, err := policysched.Sweep(context.Background(), f.d, "", "", second); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	for _, h := range []string{"h1", "h2"} {
		if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = $1`, h); n != 1 {
			t.Errorf("%s has %d runs", h, n)
		}
	}
}

func TestOnAvailableMinimumIntervalAndPolicyChange(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.policy("a", `{"version":1,"schedule":{"trigger":"on_available"}}`, "h1")
	f.policy("b", `{"version":1,"schedule":{"trigger":"on_available"}}`)
	f.updates("h1", 1, false)
	t0 := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	if res := f.sweep(t0, "", ""); res.Created != 1 {
		t.Fatalf("first: %+v", res)
	}
	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	f.exec(`UPDATE host_packages SET available_version = '3'`)
	if res := f.sweep(t0.Add(10*time.Minute), "", ""); res.Created != 0 {
		t.Errorf("changed updates inside the minimum interval: %+v", res)
	}
	f.exec(`UPDATE policy_assignments SET policy_id = 'b' WHERE target_id = 'h1'`)
	if res := f.sweep(t0.Add(11*time.Minute), "", ""); res.Created != 1 {
		t.Errorf("a new winning policy starts afresh: %+v", res)
	}
	if n := f.count(`SELECT attempts FROM policy_host_triggers WHERE host_id = 'h1' AND policy_id = 'b'`); n != 1 {
		t.Errorf("attempts after the policy changed: %d", n)
	}
}

func TestAStaleRetakeWhileTheFirstInsertIsUncommittedNeverDoublesARun(t *testing.T) {
	f := newFixture(t)
	f.host("h000", "")
	f.policy("nightly", daily0200, "h000")
	fire := time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)
	f.exec(`INSERT INTO policy_fires (policy_id, fire_at) VALUES ('nightly', $1)`, fire)
	f.exec(`INSERT INTO policy_fire_hosts (policy_id, fire_at, host_id, patch_run_id, claimed_at)
	        VALUES ('nightly', $1, 'h000', 'r1', LOCALTIMESTAMP - INTERVAL '3 minutes')`, fire)
	tx, err := f.d.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(context.Background(), `SELECT host_id FROM policy_fire_hosts
	    WHERE policy_id = 'nightly' AND fire_at = $1 AND host_id = 'h000' AND patch_run_id = 'r1' FOR UPDATE`, fire); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, policy_snapshot, updated_at, scheduled_at)
	    VALUES ('r1', 'h000', 'r1', 'patch_all', 'scheduled',
	            jsonb_build_object('fire_at', '2026-06-01T02:00:00Z', 'source', 'policy', 'policy_id', 'nightly'), NOW(), NOW() + INTERVAL '1 hour')`); err != nil {
		t.Fatal(err)
	}
	deps := f.deps(window.Add(3 * time.Minute))
	deps.CreateRun = func(_ context.Context, r policysched.Run) (string, error) {
		return r.RunID, f.insertRun(r, "scheduled")
	}
	done := make(chan policysched.Result)
	go func() {
		res, err := policysched.Sweep(context.Background(), f.d, "", "", deps)
		if err != nil {
			t.Errorf("second sweep: %v", err)
		}
		done <- res
	}()
	time.Sleep(700 * time.Millisecond)
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	res := <-done
	if n := f.count(`SELECT count(*) FROM patch_runs WHERE host_id = 'h000'`); n != 1 || res.Created != 0 {
		t.Errorf("runs for h000: %d, second sweep %+v", n, res)
	}
}

func TestPendingApprovalRunsCountAgainstTheBatch(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for i := range 40 {
		id := "h" + string(rune('A'+i%26)) + string(rune('a'+i/26))
		f.host(id, "")
		ids = append(ids, id)
	}
	f.policy("approve", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","approval":"approve_first"}}`, ids...)
	for i := range 5 {
		deps := f.deps(window.Add(time.Duration(i) * time.Minute))
		deps.CreateRun = func(_ context.Context, r policysched.Run) (string, error) {
			return r.RunID, f.insertRun(r, "pending_approval")
		}
		if _, err := policysched.Sweep(context.Background(), f.d, "", "", deps); err != nil {
			t.Fatal(err)
		}
	}
	if n := f.count(`SELECT count(*) FROM patch_runs WHERE status = 'pending_approval'`); n != 2*policy.DefaultMaxConcurrent {
		t.Errorf("runs awaiting approval: %d, want %d", n, 2*policy.DefaultMaxConcurrent)
	}
}

func TestOnePolicyRunPerHostPerFireIsEnforcedByTheDatabase(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	ins := func(id, snap string, validation any) error {
		_, err := f.d.Exec(f.ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, policy_snapshot, validation_run_id, updated_at)
		    VALUES ($1, 'h1', $1, 'patch_all', 'completed', $2::jsonb, $3, NOW())`, id, snap, validation)
		return err
	}
	fired := `{"source":"policy","policy_id":"p","fire_at":"2026-06-01T02:00:00Z"}`
	for _, id := range []string{"legacy-1", "legacy-2"} {
		if err := ins(id, `{"patch_delay_type":"immediate"}`, nil); err != nil {
			t.Fatalf("legacy runs are not constrained: %v", err)
		}
	}
	for _, id := range []string{"avail-1", "avail-2"} {
		if err := ins(id, `{"source":"policy","policy_id":"p","trigger":"on_available"}`, nil); err != nil {
			t.Fatalf("on-available runs are not constrained: %v", err)
		}
	}
	if err := ins("fire-1", fired, nil); err != nil {
		t.Fatal(err)
	}
	if err := ins("fire-2", fired, nil); err == nil {
		t.Error("a second run for the same host and fire was accepted")
	}
	if err := ins("fire-approved", fired, "fire-1"); err != nil {
		t.Errorf("the run an approval creates must be allowed: %v", err)
	}
}

func TestSecurityScopeRunsOnlyForSecurityUpdates(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"sec", "plain", "nightly-sec", "nightly-plain", "mac"} {
		f.host(h, "")
	}
	f.exec(`UPDATE hosts SET os_type = 'macOS', package_manager = 'macos' WHERE id = 'mac'`)
	f.policy("avail", `{"version":1,"schedule":{"trigger":"on_available","scope":"security"},"reboot":{"wait_minutes":45}}`, "sec", "plain", "mac")
	f.policy("nightly", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":90,"timezone":"UTC","scope":"security"}}`, "nightly-sec", "nightly-plain")
	f.updates("sec", 1, true)
	f.updates("plain", 2, false)
	f.updates("nightly-sec", 1, true)
	f.updates("nightly-plain", 1, false)
	f.updates("mac", 1, false)
	f.sweep(window, "", "")
	got := map[string]policysched.Run{}
	for _, r := range f.take() {
		got[r.HostID] = r
	}
	if len(got) != 3 || !got["sec"].Security || !got["nightly-sec"].Security || !got["mac"].Security {
		t.Fatalf("runs %+v, want sec, nightly-sec and the unflagged macOS host (to be refused)", got)
	}
	if !strings.HasPrefix(got["sec"].Fingerprint, "security:") || got["sec"].DispatchWait != 45*time.Minute {
		t.Errorf("on-available security run %+v", got["sec"])
	}
	if d := got["nightly-sec"].Deadline; d == nil || !d.Equal(time.Date(2026, 6, 1, 3, 30, 0, 0, time.UTC)) {
		t.Errorf("recurring deadline %v, want the end of the 90 minute window", d)
	}

	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	f.exec(`UPDATE host_packages SET available_version = '9' WHERE host_id = 'sec' AND NOT is_security_update`)
	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ('sec-extra', 'sec-extra', NOW())`)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, available_version, needs_update, is_security_update)
	        VALUES ('sec-extra', 'sec', 'sec-extra', '1', '2', true, false)`)
	var fp string
	if err := f.d.RawQueryRow(f.ctx, `SELECT fingerprint FROM policy_host_triggers WHERE host_id = 'sec'`).Scan(&fp); err != nil {
		t.Fatal(err)
	}
	f.sweep(window.Add(62*time.Minute), "", "sec")
	var after string
	if err := f.d.RawQueryRow(f.ctx, `SELECT fingerprint FROM policy_host_triggers WHERE host_id = 'sec'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != fp {
		t.Errorf("a non-security update changed the security fingerprint: %s -> %s", fp, after)
	}
}

func TestARecurringRunAwaitingApprovalPastItsWindowFreesTheHost(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.policy("approve", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","approval":"approve_first"}}`, "h1")
	pending := f.deps(window)
	pending.CreateRun = func(_ context.Context, r policysched.Run) (string, error) {
		return r.RunID, f.insertRun(r, "pending_approval")
	}
	if _, err := policysched.Sweep(f.ctx, f.d, "", "", pending); err != nil {
		t.Fatal(err)
	}
	if res := f.sweep(window.Add(24*time.Hour), "", ""); res.Created != 0 {
		t.Fatalf("a run awaiting approval keeps the host busy until its window closes: %+v", res)
	}
	msg := store.WindowClosedMessage
	closed, err := f.d.Queries.CloseWindowForPatchRuns(f.ctx, &msg)
	if err != nil || len(closed) != 1 {
		t.Fatalf("closing the window: %v %v", closed, err)
	}
	if n := f.count(`SELECT count(*) FROM patch_runs WHERE status = 'timed_out' AND error_message = $1`, msg); n != 1 {
		t.Errorf("timed out runs: %d", n)
	}
	if res := f.sweep(window.Add(24*time.Hour), "", ""); res.Created != 1 {
		t.Errorf("the next window picks the host up again: %+v", res)
	}
}

func TestStaggerNeverRunsPastTheWindow(t *testing.T) {
	f := newFixture(t)
	var ids []string
	for i := range 10 {
		id := "s" + string(rune('a'+i))
		f.host(id, "")
		ids = append(ids, id)
	}
	f.policy("staggered", `{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","window_minutes":60,"timezone":"UTC","max_concurrent":50,"stagger_seconds":600}}`, ids...)
	f.sweep(time.Date(2026, 6, 1, 2, 10, 0, 0, time.UTC), "", "")
	runs := f.take()
	if len(runs) != 5 || runs[4].Stagger != 40*time.Minute {
		t.Fatalf("runs due before 03:00: %d %+v", len(runs), runs)
	}
	for _, r := range runs {
		if r.Deadline == nil || !r.Deadline.Equal(time.Date(2026, 6, 1, 3, 0, 0, 0, time.UTC)) {
			t.Errorf("deadline %v", r.Deadline)
		}
	}
	if n := f.count(`SELECT (details::jsonb ->> 'left_for_next_window')::int FROM audit_logs WHERE event = 'policy_fired'`); n != 5 {
		t.Errorf("left_for_next_window = %d, want 5", n)
	}
	f.sweep(time.Date(2026, 6, 1, 2, 55, 0, 0, time.UTC), "", "")
	if late := f.take(); len(late) != 1 || late[0].Stagger != 0 {
		t.Errorf("a late check queues only what can start before the window closes: %+v", late)
	}
	if res := f.sweep(time.Date(2026, 6, 1, 2, 59, 59, 0, time.UTC), "", ""); res.Created != 1 {
		t.Errorf("one second before the end: %+v", res)
	}
}

func TestOnAvailableDispatchWaitHasAFloor(t *testing.T) {
	f := newFixture(t)
	f.host("short", "")
	f.policy("short", `{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"wait_minutes":5}}`, "short")
	f.updates("short", 1, false)
	f.sweep(window, "", "")
	if runs := f.take(); len(runs) != 1 || runs[0].DispatchWait != policysched.MinDispatchWait {
		t.Errorf("runs %+v, want a %v dispatch wait", runs, policysched.MinDispatchWait)
	}
}

func TestScheduledRunsCarryThePolicysRunOptions(t *testing.T) {
	f := newFixture(t)
	f.host("opt", "")
	f.host("plain", "")
	f.policy("opt", `{"version":1,"schedule":{"trigger":"on_available"},"run_options":{"autoremove":true,"apt_lock_wait_seconds":90}}`, "opt")
	f.policy("plain", `{"version":1,"schedule":{"trigger":"on_available"}}`, "plain")
	f.updates("opt", 1, false)
	f.updates("plain", 1, false)
	f.sweep(window, "", "")
	got := map[string]policysched.Run{}
	for _, r := range f.take() {
		got[r.HostID] = r
	}
	if !strings.Contains(string(got["opt"].RunOptions), `"autoremove":true`) || !strings.Contains(string(got["opt"].RunOptions), `"apt_lock_wait_seconds":90`) {
		t.Errorf("run options %s", got["opt"].RunOptions)
	}
	if got["plain"].RunOptions != nil {
		t.Errorf("a policy with default options sends none: %s", got["plain"].RunOptions)
	}
}
