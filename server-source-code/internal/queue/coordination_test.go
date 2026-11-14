package queue

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
)

type coordFixture struct {
	t    *testing.T
	d    *database.DB
	ctx  context.Context
	runs *store.PatchRunsStore
}

func newCoordFixture(t *testing.T) *coordFixture {
	d := pgtest.OpenEmpty(t)
	return &coordFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d), runs: store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})}
}

func (f *coordFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *coordFixture) hosts(ids ...string) {
	for _, id := range ids {
		f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at) VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, id)
	}
}

func (f *coordFixture) rule(id, kind string, limit any, rebootsOnly bool, wait any, members []string, preds ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO coordination_rules (id, name, kind, limit_count, reboots_only, wait_minutes) VALUES ($1, $1 || '-name', $2, $3, $4, $5)`, id, kind, limit, rebootsOnly, wait)
	for _, m := range members {
		f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES ($1, 'host', $2, 'member')`, id, m)
	}
	for _, p := range preds {
		f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES ($1, 'host', $2, 'predecessor')`, id, p)
	}
}

func (f *coordFixture) runOn(hostID, status string, due time.Time) string {
	f.t.Helper()
	id := hostID + "-" + status + "-" + due.Format("150405.000")
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, scheduled_at, created_at, updated_at) VALUES ($1, $2, $1, 'patch_all', $3, $4, $4, NOW())`, id, hostID, status, due)
	return id
}

func (f *coordFixture) reboot(hostID, status string) {
	f.exec(`INSERT INTO host_reboots (id, host_id, status, source) VALUES ($1 || '-reboot', $1, $2, 'manual')`, hostID, status)
}

func (f *coordFixture) gate(hostID, kind string, due time.Time) (bool, *store.CoordinationHold) {
	f.t.Helper()
	var ok bool
	var hold *store.CoordinationHold
	if err := f.runs.Disrupt(f.ctx, hostID, func(tx store.DisruptionTx) error {
		var err error
		ok, _, hold, err = canDisrupt(f.ctx, tx, disruption{hostID: hostID, kind: kind, dueAt: due})
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return ok, hold
}

func TestCoordinationRuleKinds(t *testing.T) {
	now := time.Now().UTC()
	t.Run("max_concurrent", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b", "c")
		f.rule("r", "max_concurrent", 1, false, nil, []string{"a", "b", "c"})
		if ok, _ := f.gate("b", DisruptPatch, now); !ok {
			t.Fatal("nothing else is disrupted")
		}
		f.runOn("a", "running", now)
		if ok, hold := f.gate("b", DisruptPatch, now); ok || hold == nil || !strings.Contains(hold.Reason, "allows 1") {
			t.Errorf("patch with a running sibling: %v %+v", ok, hold)
		}
		if ok, _ := f.gate("b", DisruptReboot, now); ok {
			t.Error("a reboot is a disruption too")
		}
	})
	t.Run("reboots_only", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.rule("r", "max_concurrent", 1, true, nil, []string{"a", "b"})
		f.runOn("a", "running", now)
		if ok, _ := f.gate("b", DisruptReboot, now); !ok {
			t.Error("a patch run does not count for a reboots-only rule")
		}
		f.reboot("a", "rebooting")
		if ok, _ := f.gate("b", DisruptPatch, now); !ok {
			t.Error("a reboots-only rule never holds a patch run")
		}
		if ok, _ := f.gate("b", DisruptReboot, now); ok {
			t.Error("two reboots at once")
		}
	})
	t.Run("mutually_exclusive", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.rule("r", "mutually_exclusive", nil, false, nil, []string{"a", "b"})
		f.reboot("a", "sent")
		if ok, hold := f.gate("b", DisruptPatch, now); ok || hold == nil || !strings.Contains(hold.Reason, "another of its hosts") {
			t.Errorf("%v %+v", ok, hold)
		}
	})
	t.Run("after", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("db", "web")
		f.rule("r", "after", nil, false, nil, []string{"web"}, "db")
		run := f.runOn("db", "queued", now.Add(-time.Minute))
		if ok, _ := f.gate("web", DisruptPatch, now); ok {
			t.Error("the predecessor's earlier run has not finished")
		}
		if ok, _ := f.gate("db", DisruptPatch, now); !ok {
			t.Error("a predecessor is not held by its own rule")
		}
		f.exec(`UPDATE patch_runs SET status = 'completed' WHERE id = $1`, run)
		f.runOn("db", "queued", now.Add(time.Hour))
		if ok, _ := f.gate("web", DisruptPatch, now); !ok {
			t.Error("a predecessor run due after the member's does not hold it")
		}
	})
	t.Run("strictest wins", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.rule("loose", "max_concurrent", 5, false, 30, []string{"a", "b"})
		f.rule("strict", "mutually_exclusive", nil, false, 10, []string{"a", "b"})
		f.rule("slow", "mutually_exclusive", nil, false, 60, []string{"a", "b"})
		f.runOn("a", "running", now)
		if ok, hold := f.gate("b", DisruptPatch, now); ok || hold == nil || hold.RuleID != "strict" {
			t.Errorf("the blocking rule with the shortest wait applies: %v %+v", ok, hold)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.rule("r", "mutually_exclusive", nil, false, nil, []string{"a", "b"})
		f.exec(`UPDATE coordination_rules SET enabled = false`)
		f.runOn("a", "running", now)
		if ok, _ := f.gate("b", DisruptPatch, now); !ok {
			t.Error("a disabled rule holds nothing")
		}
	})
}

func TestMaxConcurrentHoldsUnderConcurrentDispatch(t *testing.T) {
	f := newCoordFixture(t)
	hosts := []string{"h1", "h2", "h3", "h4", "h5", "h6"}
	f.hosts(hosts...)
	f.rule("r", "max_concurrent", 1, false, nil, hosts)
	now := time.Now().UTC()
	runs := map[string]string{}
	for _, h := range hosts {
		runs[h] = f.runOn(h, "queued", now)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed := 0
	for _, h := range hosts {
		wg.Go(func() {
			err := f.runs.Disrupt(f.ctx, h, func(tx store.DisruptionTx) error {
				ok, _, _, err := canDisrupt(f.ctx, tx, disruption{hostID: h, kind: DisruptPatch, dueAt: now})
				if err != nil || !ok {
					return err
				}
				c, err := tx.ClaimRun(f.ctx, runs[h], nil)
				if c {
					mu.Lock()
					claimed++
					mu.Unlock()
				}
				return err
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if claimed != 1 {
		t.Errorf("%d hosts passed a max_concurrent 1 rule at once", claimed)
	}
}

func TestACoordinationHoldWaitsThenFailsNamingTheRule(t *testing.T) {
	f := newDeadlineFixture(t)
	blocker, _ := f.run(nil, nil)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'running' WHERE host_id = $1`, blocker); err != nil {
		t.Fatal(err)
	}
	hostID, runID := f.run(nil, nil)
	if _, err := f.d.Exec(f.ctx, `INSERT INTO coordination_rules (id, name, kind) VALUES ('r', 'One DB at a time', 'mutually_exclusive')`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Exec(f.ctx, `INSERT INTO coordination_rule_targets (rule_id, target_type, target_id) VALUES ('r', 'host', $1), ('r', 'host', $2)`, blocker, hostID); err != nil {
		t.Fatal(err)
	}
	connectAgent(t, f.reg, hostID)
	process := func(since int64) {
		t.Helper()
		payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all", CoordSince: since})
		if err := f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
			t.Fatal(err)
		}
	}
	status := func() (string, string) {
		var st string
		var msg *string
		if err := f.d.RawQueryRow(f.ctx, `SELECT status, error_message FROM patch_runs WHERE id = $1`, runID).Scan(&st, &msg); err != nil {
			t.Fatal(err)
		}
		if msg == nil {
			return st, ""
		}
		return st, *msg
	}
	process(0)
	if st, _ := status(); st != "queued" {
		t.Fatalf("a held run waits: %s", st)
	}
	process(time.Now().Add(-coordinationDefaultWait - time.Minute).Unix())
	if st, msg := status(); st != "failed" || !strings.Contains(msg, `"One DB at a time"`) {
		t.Errorf("after the default wait: %s %q", st, msg)
	}
}

func TestCoordinationRulesStayInTheirContext(t *testing.T) {
	d1, d2 := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d1})
	now := time.Now().UTC()
	for _, d := range []*database.DB{d1, d2} {
		f := &coordFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d)}
		f.hosts("a", "b")
		f.runOn("a", "running", now)
	}
	f2 := &coordFixture{t: t, d: d2, ctx: hostctx.WithDB(context.Background(), d2), runs: runs}
	f2.rule("r", "mutually_exclusive", nil, false, nil, []string{"a", "b"})
	if ok, _ := f2.gate("b", DisruptPatch, now); ok {
		t.Error("the rule applies in its own context")
	}
	f1 := &coordFixture{t: t, d: d1, ctx: hostctx.WithDB(context.Background(), d1), runs: runs}
	if ok, _ := f1.gate("b", DisruptPatch, now); !ok {
		t.Error("another context's rule must not apply")
	}
}
