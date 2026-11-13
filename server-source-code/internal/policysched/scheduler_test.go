package policysched_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
)

func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }

type fixture struct {
	t    *testing.T
	d    *database.DB
	ctx  context.Context
	mu   sync.Mutex
	runs []policysched.Run
	busy map[string]bool
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, d: pgtest.OpenEmpty(t), busy: map[string]bool{}}
	f.ctx = hostctx.WithDB(context.Background(), f.d)
	return f
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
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

func (f *fixture) deps(now time.Time) policysched.Deps {
	return policysched.Deps{
		Now: func() time.Time { return now },
		CreateRun: func(_ context.Context, r policysched.Run) (string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			if f.busy[r.HostID] {
				return "", policysched.ErrOpenRun
			}
			f.runs = append(f.runs, r)
			id := "run-" + r.HostID + "-" + time.Now().Format("150405.000000000")
			if _, err := f.d.Exec(context.Background(), `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, policy_snapshot, updated_at)
			    VALUES ($1, $2, $1, 'patch_all', 'queued', $3, NOW())`, id, r.HostID, r.Snapshot()); err != nil {
				return "", err
			}
			return id, nil
		},
	}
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

func TestRecurringFiresOncePerWindow(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.policy("nightly", daily0200, "h1", "h2")
	at := time.Date(2026, 6, 1, 2, 10, 0, 0, time.UTC)

	if res := f.sweep(at.Add(-15*time.Minute), "", ""); res.Created != 0 {
		t.Fatalf("fired before the window: %+v", res)
	}
	res := f.sweep(at, "", "")
	runs := f.take()
	if res.Fired != 1 || len(runs) != 2 || runs[0].FireAt == nil || !runs[0].FireAt.Equal(time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("first sweep in the window: %+v %+v", res, runs)
	}
	if runs[0].PolicyID != "nightly" || runs[0].Trigger != "recurring" || runs[0].RebootPolicy != "never" || runs[0].PendingApproval {
		t.Errorf("run %+v", runs[0])
	}
	for _, again := range []time.Time{at, at.Add(time.Minute), at.Add(40 * time.Minute)} {
		if res := f.sweep(again, "", ""); res.Created != 0 || res.Fired != 0 {
			t.Errorf("sweep at %v fired again: %+v", again, res)
		}
	}
	var fires int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM policy_fires WHERE policy_id = 'nightly'`).Scan(&fires); err != nil || fires != 1 {
		t.Errorf("policy_fires rows = %d %v", fires, err)
	}
	f.exec(`UPDATE patch_runs SET status = 'completed'`)
	if res := f.sweep(at.Add(24*time.Hour), "", ""); res.Created != 2 {
		t.Errorf("next day: %+v", res)
	}
}

func TestOneSweepAtATimePerContext(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.policy("nightly", daily0200, "h1")
	tx, err := f.d.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	var got bool
	if err := tx.QueryRow(f.ctx, `SELECT pg_try_advisory_xact_lock(hashtext('policy-scheduler'))`).Scan(&got); err != nil || !got {
		t.Fatalf("could not take the lock: %v", err)
	}
	if res := f.sweep(time.Date(2026, 6, 1, 2, 5, 0, 0, time.UTC), "", ""); res.Locked || res.Created != 0 {
		t.Fatalf("a second process swept while the first held the lock: %+v", res)
	}
	_ = tx.Rollback(f.ctx)
	if res := f.sweep(time.Date(2026, 6, 1, 2, 5, 0, 0, time.UTC), "", ""); !res.Locked || res.Created != 1 {
		t.Fatalf("after the lock was released: %+v", res)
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
	var fires int
	if err := b.d.RawQueryRow(b.ctx, `SELECT count(*) FROM policy_fires`).Scan(&fires); err != nil || fires != 0 {
		t.Errorf("fires in B's database: %d %v", fires, err)
	}
}

func TestOnAvailable(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"now", "later", "clean", "secure", "recent"} {
		f.host(h, "")
	}
	f.policy("instant", `{"version":1,"schedule":{"trigger":"on_available"}}`, "now", "clean", "recent")
	f.policy("delayed", `{"version":1,"schedule":{"trigger":"on_available_delay","delay_minutes":30}}`, "later")
	f.policy("security", `{"version":1,"schedule":{"trigger":"on_available","scope":"security"}}`, "secure")
	f.updates("now", 2, false)
	f.updates("later", 1, false)
	f.updates("secure", 1, true)
	f.updates("recent", 1, false)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, policy_snapshot, created_at, updated_at)
	        VALUES ('r-recent', 'recent', 'j', 'patch_all', 'completed', '{"source":"policy"}', NOW() - INTERVAL '10 minutes', NOW())`)

	res := f.sweep(time.Now(), "", "")
	got := map[string]policysched.Run{}
	for _, r := range f.take() {
		got[r.HostID] = r
	}
	if len(got) != 2 || got["now"].Delay != 0 || got["later"].Delay != 30*time.Minute {
		t.Fatalf("runs %+v (result %+v)", got, res)
	}
	if res.Skipped != 1 {
		t.Errorf("a security-only scope must be skipped until runs can be limited to security updates: %+v", res)
	}
	if again := f.sweep(time.Now(), "", ""); again.Created != 0 {
		t.Errorf("hosts with a queued policy run were queued again: %+v", again)
	}
	f.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id IN ('now', 'later')`)
	if again := f.sweep(time.Now(), "", ""); again.Created != 0 {
		t.Errorf("hosts were queued again within the cooldown and before a new report: %+v", again)
	}
	f.exec(`UPDATE hosts SET last_update = NOW() + INTERVAL '1 second' WHERE id = 'now'`)
	if again := f.sweep(time.Now().Add(2*time.Second), "", ""); again.Created != 0 {
		t.Errorf("a new report inside the cooldown must not queue another run: %+v", again)
	}
	if again := f.sweep(time.Now().Add(policysched.OnAvailableCooldown+time.Minute), "", ""); again.Created != 1 {
		t.Errorf("after the cooldown, only the host that reported again is queued: %+v", again)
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
