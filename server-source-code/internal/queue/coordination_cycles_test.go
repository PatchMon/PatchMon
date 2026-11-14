package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func (f *coordFixture) group(id string, hosts ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1, NOW())`, id)
	for _, h := range hosts {
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1 || '-' || $2, $2, $1)`, id, h)
	}
}

func (f *coordFixture) groupTarget(ruleID, groupID, role string) {
	f.t.Helper()
	f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id, role) VALUES ($1, 'group', $2, $3)`, ruleID, groupID, role)
}

func TestFinishedOrUnboundedPredecessorWorkDoesNotHold(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := newCoordFixture(t)
	f.hosts("db", "web")
	f.rule("r", "after", nil, false, nil, []string{"web"}, "db")
	approved := f.runOn("db", "approved", now.Add(-time.Hour))
	if ok, hold := f.gate("web", DisruptPatch, now); !ok {
		t.Fatalf("an approved validation run is finished and must not hold the member: %+v", hold)
	}
	f.exec(`UPDATE patch_runs SET status = 'pending_approval' WHERE id = $1`, approved)
	if ok, hold := f.gate("web", DisruptPatch, now); !ok {
		t.Fatalf("a run awaiting approval with no deadline must not hold the member for ever: %+v", hold)
	}
	f.exec(`UPDATE patch_runs SET dispatch_deadline = NOW() + INTERVAL '1 hour' WHERE id = $1`, approved)
	if ok, _ := f.gate("web", DisruptPatch, now); ok {
		t.Fatal("a run awaiting approval inside its window holds the member")
	}
	f.exec(`UPDATE patch_runs SET dispatch_deadline = NOW() - INTERVAL '1 minute' WHERE id = $1`, approved)
	if ok, _ := f.gate("web", DisruptPatch, now); !ok {
		t.Fatal("a run awaiting approval past its deadline no longer holds the member")
	}
}

func TestAfterRulesDoNotDeadlock(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	t.Run("group after itself", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.group("g", "a", "b")
		f.rule("r", "after", nil, false, nil, nil)
		f.groupTarget("r", "g", "member")
		f.groupTarget("r", "g", "predecessor")
		f.runOn("a", "queued", now)
		f.runOn("b", "queued", now)
		for _, h := range []string{"a", "b"} {
			if ok, hold := f.gate(h, DisruptPatch, now); !ok {
				t.Errorf("%s waits on a host that is also a member: %+v", h, hold)
			}
		}
	})
	t.Run("overlapping groups", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "x", "p")
		f.group("members", "a", "x")
		f.group("preds", "x", "p")
		f.rule("r", "after", nil, false, nil, nil)
		f.groupTarget("r", "members", "member")
		f.groupTarget("r", "preds", "predecessor")
		f.runOn("x", "queued", now.Add(-time.Minute))
		pRun := f.runOn("p", "queued", now.Add(-time.Minute))
		for _, h := range []string{"a", "x"} {
			if ok, _ := f.gate(h, DisruptPatch, now); ok {
				t.Errorf("%s must wait for p", h)
			}
		}
		if ok, _ := f.gate("p", DisruptPatch, now.Add(-time.Minute)); !ok {
			t.Error("p is only a predecessor")
		}
		f.exec(`UPDATE patch_runs SET status = 'completed' WHERE id = $1`, pRun)
		if ok, hold := f.gate("a", DisruptPatch, now); !ok {
			t.Errorf("x is a member too, so a does not wait for it: %+v", hold)
		}
		if ok, _ := f.gate("x", DisruptPatch, now.Add(-time.Minute)); !ok {
			t.Error("x waits for nobody once p is done")
		}
	})
	t.Run("two rules naming each other", func(t *testing.T) {
		f := newCoordFixture(t)
		f.hosts("a", "b")
		f.rule("r1", "after", nil, false, nil, []string{"a"}, "b")
		f.rule("r2", "after", nil, false, nil, []string{"b"}, "a")
		f.runOn("a", "queued", now)
		f.runOn("b", "queued", now)
		okA, _ := f.gate("a", DisruptPatch, now)
		okB, _ := f.gate("b", DisruptPatch, now)
		if okA == okB {
			t.Fatalf("work due at the same time: exactly one host goes first, got a=%v b=%v", okA, okB)
		}
		g := newCoordFixture(t)
		g.hosts("a", "b")
		g.rule("r1", "after", nil, false, nil, []string{"a"}, "b")
		g.rule("r2", "after", nil, false, nil, []string{"b"}, "a")
		g.runOn("a", "queued", now)
		g.runOn("b", "queued", now.Add(-time.Minute))
		if ok, _ := g.gate("b", DisruptPatch, now.Add(-time.Minute)); !ok {
			t.Error("the earlier job goes first")
		}
		if ok, _ := g.gate("a", DisruptPatch, now); ok {
			t.Error("the later job waits for the earlier one")
		}
	})
}

func TestAQueuedPostPatchRebootCountsAsADisruption(t *testing.T) {
	now := time.Now().UTC()
	f := newCoordFixture(t)
	f.hosts("a", "b")
	f.rule("r", "max_concurrent", 1, false, nil, []string{"a", "b"})
	run := f.runOn("a", "completed", now.Add(-2*time.Minute))
	f.exec(`UPDATE patch_runs SET reboot_policy = 'always', completed_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, run)
	f.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id) VALUES ('rb', 'a', 'queued', 'patch_run', $1)`, run)
	if ok, _ := f.gate("b", DisruptPatch, now); ok {
		t.Fatal("a's post-patch reboot is about to be sent")
	}
	f.exec(`UPDATE host_reboots SET status = 'refused', completed_at = NOW() WHERE id = 'rb'`)
	if ok, hold := f.gate("b", DisruptPatch, now); !ok {
		t.Fatalf("a refused reboot ends the hand-off: %+v", hold)
	}
}

type recordingEnqueuer struct {
	waits    []time.Duration
	payloads []RebootHostPayload
}

func (e *recordingEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	var p RebootHostPayload
	_ = json.Unmarshal(task.Payload(), &p)
	e.payloads = append(e.payloads, p)
	for _, o := range opts {
		if o.Type() == asynq.ProcessInOpt {
			e.waits = append(e.waits, o.Value().(time.Duration))
		}
	}
	return &asynq.TaskInfo{}, nil
}

func TestHeldRebootsBackOff(t *testing.T) {
	q := &recordingEnqueuer{}
	h := &RebootHostHandler{queue: q, log: slog.Default()}
	p := RebootHostPayload{RebootID: uuid.NewString()}
	for range 3 {
		if err := h.holdBack(p, "held", true); err != nil {
			t.Fatal(err)
		}
		p.CoordHolds++
		p.Wait++
	}
	if err := h.holdBack(p, "host busy", false); err != nil {
		t.Fatal(err)
	}
	want := []time.Duration{DisruptionWait, 2 * DisruptionWait, 4 * DisruptionWait, DisruptionWait}
	if len(q.waits) != len(want) {
		t.Fatalf("waits %v", q.waits)
	}
	for i := range want {
		if q.waits[i] != want[i] {
			t.Errorf("hold %d waited %v, want %v", i, q.waits[i], want[i])
		}
	}
}

func TestAHoldMarksTheRetryAndAnOfflineRetryClearsIt(t *testing.T) {
	q := &recordingEnqueuer{}
	h := &RebootHostHandler{queue: q, log: slog.Default()}
	p := RebootHostPayload{RebootID: uuid.NewString()}
	if err := h.holdBack(p, "host busy", false); err != nil {
		t.Fatal(err)
	}
	r := &db.HostReboot{ID: p.RebootID}
	if err := h.retryOrFail(context.Background(), nil, q.payloads[0], r, nil, time.Minute, "offline"); err != nil {
		t.Fatal(err)
	}
	if len(q.payloads) != 2 || !q.payloads[0].Held || q.payloads[1].Held || q.payloads[1].Wait != 1 || q.payloads[1].Attempt != 1 {
		t.Errorf("payloads %+v", q.payloads)
	}
}

func TestACoordinationTimeoutNotifies(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	dest := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO notification_destinations (id, channel_type, display_name) VALUES ($1, 'webhook', 'test')`, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO notification_routes (destination_id, event_types) VALUES ($1, '["patch_run_failed"]')`, dest); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = d.Exec(context.Background(), `DELETE FROM notification_destinations WHERE id = $1`, dest)
	})
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	reg := agentregistry.New()
	h := NewRunPatchHandler(reg, runs, nil, client, slog.Default()).WithEmitter(notifications.NewEmitter(client, nil, slog.Default())).WithDefaultDB(d)
	f := &deadlineFixture{t: t, d: d, ctx: ctx, runs: runs, reg: reg, h: h}
	blocker, _ := f.run(nil, nil)
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'running' WHERE host_id = $1`, blocker); err != nil {
		t.Fatal(err)
	}
	hostID, runID := f.run(nil, nil)
	if _, err := d.Exec(ctx, `INSERT INTO coordination_rules (id, name, kind) VALUES ('r', 'One at a time', 'mutually_exclusive')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO coordination_rule_targets (rule_id, target_type, target_id) VALUES ('r', 'host', $1), ('r', 'host', $2)`, blocker, hostID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.Exec(context.Background(), `DELETE FROM coordination_rules WHERE id = 'r'`) })
	connectAgent(t, reg, hostID)
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all",
		CoordSince: time.Now().Add(-coordinationDefaultWait - time.Minute).Unix()})
	if err := h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	run, err := runs.GetByID(ctx, runID)
	if err != nil || run.Status != "failed" || run.ErrorMessage == nil || !strings.Contains(*run.ErrorMessage, "One at a time") {
		t.Fatalf("run %+v %v", run, err)
	}
	queued := 0
	for _, list := range []func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error){inspector.ListPendingTasks, inspector.ListScheduledTasks} {
		tasks, err := list(notifications.QueueNotifications)
		if err != nil && !errors.Is(err, asynq.ErrQueueNotFound) {
			t.Fatal(err)
		}
		queued += len(tasks)
	}
	if queued == 0 {
		t.Error("no patch_run_failed notification was queued for a run a coordination rule timed out")
	}
}

func TestQueuedRebootsInALimitOneRuleGoOneAfterTheOther(t *testing.T) {
	f := newCoordFixture(t)
	f.hosts("a", "b")
	f.rule("r", "max_concurrent", 1, true, nil, []string{"a", "b"})
	due := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	for _, h := range []string{"a", "b"} {
		f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, reboot_policy, completed_at, created_at, updated_at)
			VALUES ($1 || '-run', $1, $1 || '-run', 'patch_all', 'completed', 'always', NOW() - INTERVAL '1 minute', NOW(), NOW())`, h)
		f.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, created_at) VALUES ($1 || '-rb', $1, 'queued', 'patch_run', $1 || '-run', $2)`, h, due)
	}
	okA, _ := f.gate("a", DisruptReboot, due)
	okB, _ := f.gate("b", DisruptReboot, due)
	if !okA || okB {
		t.Fatalf("two queued reboots due together: the lower host goes first, got a=%v b=%v", okA, okB)
	}
	f.exec(`UPDATE host_reboots SET status = 'sent', sent_at = NOW() WHERE id = 'a-rb'`)
	if ok, _ := f.gate("b", DisruptReboot, due); ok {
		t.Fatal("b waits while a restarts")
	}
	f.exec(`UPDATE host_reboots SET status = 'completed', completed_at = NOW() WHERE id = 'a-rb'`)
	if ok, hold := f.gate("b", DisruptReboot, due); !ok {
		t.Fatalf("b goes once a is back: %+v", hold)
	}
	f.exec(`UPDATE host_reboots SET created_at = $1 WHERE id = 'b-rb'`, due.Add(-time.Minute))
	f.exec(`UPDATE host_reboots SET status = 'queued', completed_at = NULL WHERE id = 'a-rb'`)
	if ok, _ := f.gate("a", DisruptReboot, due); ok {
		t.Fatal("an earlier queued reboot goes before a later one whatever the host IDs")
	}
	if ok, _ := f.gate("b", DisruptPatch, due); !ok {
		t.Error("a reboots-only rule never holds a patch run")
	}
}

func TestMutuallyExclusiveQueuedRebootsTakeTurnsWithinTheirWait(t *testing.T) {
	f := newCoordFixture(t)
	f.hosts("a", "b")
	f.rule("r", "mutually_exclusive", nil, true, 5, []string{"a", "b"})
	due := time.Now().UTC().Add(-time.Minute).Truncate(time.Millisecond)
	for _, h := range []string{"a", "b"} {
		f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, reboot_policy, completed_at, created_at, updated_at)
			VALUES ($1 || '-run', $1, $1 || '-run', 'patch_all', 'completed', 'always', NOW() - INTERVAL '1 minute', NOW(), NOW())`, h)
		f.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, created_at) VALUES ($1 || '-rb', $1, 'queued', 'patch_run', $1 || '-run', $2)`, h, due)
	}
	okA, _ := f.gate("a", DisruptReboot, due)
	okB, holdB := f.gate("b", DisruptReboot, due)
	if !okA || okB || holdB == nil {
		t.Fatalf("exactly one queued reboot goes now: a=%v b=%v", okA, okB)
	}
	if time.Until(coordinationDeadline(holdB, time.Now(), nil)) < 4*time.Minute {
		t.Fatal("b is held within the rule's 5 minute wait")
	}
	f.exec(`UPDATE host_reboots SET status = 'sent', sent_at = NOW() WHERE id = 'a-rb'`)
	if ok, _ := f.gate("b", DisruptReboot, due); ok {
		t.Fatal("b waits while a's reboot is sent")
	}
	f.exec(`UPDATE host_reboots SET status = 'completed', completed_at = NOW() WHERE id = 'a-rb'`)
	if ok, hold := f.gate("b", DisruptReboot, due); !ok {
		t.Fatalf("b goes once a is back: %+v", hold)
	}
}

func TestAQueuedPostPatchRebootCountsUntilItEnds(t *testing.T) {
	now := time.Now().UTC()
	f := newCoordFixture(t)
	f.hosts("a", "b")
	f.rule("r", "max_concurrent", 1, false, nil, []string{"a", "b"})
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, reboot_policy, completed_at, created_at, updated_at)
		VALUES ('a-run', 'a', 'a-run', 'patch_all', 'completed', 'always', NOW() - INTERVAL '3 hours', NOW() - INTERVAL '3 hours', NOW())`)
	f.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, created_at) VALUES ('a-rb', 'a', 'queued', 'patch_run', 'a-run', NOW() - INTERVAL '3 hours')`)
	if ok, _ := f.gate("b", DisruptPatch, now); ok {
		t.Fatal("an offline host's post-patch reboot still queued 3 hours later counts")
	}
	f.exec(`UPDATE host_reboots SET created_at = NOW() - INTERVAL '25 hours' WHERE id = 'a-rb'`)
	if ok, hold := f.gate("b", DisruptPatch, now); !ok {
		t.Fatalf("a reboot past its 24 hour expiry no longer counts: %+v", hold)
	}
	f.exec(`UPDATE host_reboots SET created_at = NOW(), status = 'failed', completed_at = NOW() WHERE id = 'a-rb'`)
	if ok, _ := f.gate("b", DisruptPatch, now); !ok {
		t.Fatal("a reboot that ended no longer counts")
	}
}

func TestAPredecessorThatOnlyLooksMutualStillHoldsTheMember(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	f := newCoordFixture(t)
	f.hosts("a", "p")
	f.group("both", "a", "p")
	f.rule("r1", "after", nil, false, nil, []string{"a"}, "p")
	f.rule("r2", "after", nil, false, nil, nil)
	f.groupTarget("r2", "both", "member")
	f.groupTarget("r2", "both", "predecessor")
	f.runOn("a", "queued", now)
	f.runOn("p", "queued", now)
	if ok, _ := f.gate("a", DisruptPatch, now); ok {
		t.Fatal("r2 drops a as its own member's predecessor, so p does not wait on a and a must wait for p")
	}
	g := newCoordFixture(t)
	g.hosts("a", "p")
	g.rule("r1", "after", nil, false, nil, []string{"a"}, "p")
	g.rule("r2", "after", nil, true, nil, []string{"p"}, "a")
	g.runOn("a", "queued", now)
	g.runOn("p", "queued", now)
	if ok, _ := g.gate("a", DisruptPatch, now); ok {
		t.Fatal("a reboots-only r2 never holds p's patch run, so a must wait for p")
	}
}

func TestTheLoopTaskStoresWarningsAndAuditsNewLoops(t *testing.T) {
	f := newCoordFixture(t)
	f.hosts("a", "b")
	f.rule("r1", "after", nil, false, nil, []string{"a"}, "b")
	f.rule("r2", "after", nil, false, nil, []string{"b"}, "a")
	h := NewCoordinationLoopsHandler(f.d, nil, nil, nil, nil)
	task, err := NewCoordinationLoopsTask(CoordinationLoopsPayload{ActorID: ""})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.ProcessTask(f.ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	var warned, audits int
	if err := f.d.RawQueryRow(f.ctx, `SELECT (SELECT count(*) FROM coordination_rules WHERE cycle_warning), (SELECT count(*) FROM audit_logs WHERE event = 'coordination_loop_detected')`).Scan(&warned, &audits); err != nil {
		t.Fatal(err)
	}
	if warned != 2 || audits != 1 {
		t.Fatalf("warned %d, audited %d times", warned, audits)
	}
	if key := CoordinationLoopsDirtyKey("a.example.com"); key != "coordination-loops:dirty:a.example.com" {
		t.Errorf("one mark per context: %s", key)
	}
}

func TestAChangeDuringALoopRecomputeIsPickedUp(t *testing.T) {
	f := newCoordFixture(t)
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	if fresh, err := MarkCoordinationLoopsDirty(ctx, rdb, "c1"); err != nil || !fresh {
		t.Fatalf("the first change queues a check: %v %v", fresh, err)
	}
	if fresh, _ := MarkCoordinationLoopsDirty(ctx, rdb, "c1"); fresh {
		t.Fatal("a second change before the check starts rides on it")
	}
	if fresh, _ := MarkCoordinationLoopsDirty(ctx, rdb, "c2"); !fresh {
		t.Fatal("another context has its own mark")
	}
	h := NewCoordinationLoopsHandler(f.d, nil, rdb, nil, nil)
	var during bool
	coordinationLoopsStarted = func() { during, _ = MarkCoordinationLoopsDirty(ctx, rdb, "c1") }
	t.Cleanup(func() { coordinationLoopsStarted = func() {} })
	task, _ := NewCoordinationLoopsTask(CoordinationLoopsPayload{Host: "c1"})
	if err := h.ProcessTask(f.ctx, task); err != nil {
		t.Fatal(err)
	}
	if !during {
		t.Fatal("a change made while the check runs must queue another check")
	}
	if ttl := mr.TTL(CoordinationLoopsDirtyKey("c1")); ttl <= 0 || ttl > CoordinationLoopsDirtyTTL {
		t.Errorf("the mark expires on its own: %v", ttl)
	}
}

func TestAFailedLoopRecomputeNeverBlocksLaterOnes(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()
	d := pgtest.OpenEmpty(t)
	d.Close()
	h := NewCoordinationLoopsHandler(d, nil, rdb, nil, nil)
	if fresh, _ := MarkCoordinationLoopsDirty(ctx, rdb, ""); !fresh {
		t.Fatal("mark")
	}
	task, _ := NewCoordinationLoopsTask(CoordinationLoopsPayload{})
	if err := h.ProcessTask(ctx, task); err == nil {
		t.Fatal("the check fails with its database gone")
	}
	if fresh, _ := MarkCoordinationLoopsDirty(ctx, rdb, ""); !fresh {
		t.Fatal("after a failed check the next change queues a new one")
	}
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	for range 2 {
		if _, err := client.Enqueue(task); err != nil {
			t.Fatalf("checks carry no task ID, so an archived one never blocks: %v", err)
		}
	}
}
