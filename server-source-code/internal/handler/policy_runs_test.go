package handler

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
)

func TestCreatePolicyRunUsesTheTriggerPath(t *testing.T) {
	f := newPostPatchFixture(t)
	fire := time.Date(2026, 6, 1, 2, 0, 0, 0, time.UTC)
	check := func(hostID, wantStatus, wantReboot string, scheduled bool) {
		t.Helper()
		var status, reboot, name string
		var snap []byte
		var sched *time.Time
		var by *string
		if err := f.d.RawQueryRow(f.ctx, `SELECT status, reboot_policy, policy_name, policy_snapshot, scheduled_at, triggered_by_user_id FROM patch_runs WHERE host_id = $1`, hostID).
			Scan(&status, &reboot, &name, &snap, &sched, &by); err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		_ = json.Unmarshal(snap, &m)
		if status != wantStatus || reboot != wantReboot || name != "Nightly" || m["source"] != "policy" || m["policy_id"] != "p1" || by != nil || (sched != nil) != scheduled {
			t.Errorf("%s: status=%s reboot=%s name=%s snap=%s scheduled=%v by=%v", hostID, status, reboot, name, snap, sched, by)
		}
	}

	now := insertBulkTestHost(t, f.d, "apt")
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: now, ContextHost: "ctx.example.com", PolicyID: "p1", PolicyName: "Nightly", Trigger: "recurring", FireAt: &fire, RebootPolicy: "if_required"}); err != nil {
		t.Fatal(err)
	}
	check(now, "queued", "if_required", false)
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: now, PolicyID: "p1", PolicyName: "Nightly", RebootPolicy: "never"}); !errors.Is(err, policysched.ErrOpenRun) {
		t.Errorf("a second run for a busy host: %v", err)
	}

	later := insertBulkTestHost(t, f.d, "apt")
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: later, PolicyID: "p1", PolicyName: "Nightly", Trigger: "on_available_delay", Delay: 30 * time.Minute, RebootPolicy: "never"}); err != nil {
		t.Fatal(err)
	}
	check(later, "scheduled", "never", true)

	approve := insertBulkTestHost(t, f.d, "apt")
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: approve, PolicyID: "p1", PolicyName: "Nightly", Trigger: "on_available", PendingApproval: true, RebootPolicy: "never"}); err != nil {
		t.Fatal(err)
	}
	check(approve, "pending_approval", "never", false)

	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: "missing", PolicyID: "p1", RebootPolicy: "never"}); err == nil {
		t.Error("a run for an unknown host must fail")
	}
}

type recordingQueue struct{ tasks []*asynq.Task }

func (q *recordingQueue) Enqueue(t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, t)
	return &asynq.TaskInfo{}, nil
}

func TestReportQueuesThePolicyCheck(t *testing.T) {
	f := newPostPatchFixture(t)
	q := &recordingQueue{}
	f.install.WithPolicyScheduler(q)
	hostID := insertBulkTestHost(t, f.d, "apt")
	f.reportWith(hostID, false, 0, "")
	if len(q.tasks) != 1 || q.tasks[0].Type() != queue.TypePolicyScheduler {
		t.Fatalf("tasks %v", q.tasks)
	}
	var p queue.PolicySchedulerPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.HostID != hostID {
		t.Errorf("payload %s %v", q.tasks[0].Payload(), err)
	}
}
