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

	var refused *policysched.RefusedError
	if _, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: "missing", PolicyID: "p1", RebootPolicy: "never"}); !errors.As(err, &refused) {
		t.Errorf("a run for an unknown host is refused: %v", err)
	}

	batched := insertBulkTestHost(t, f.d, "apt")
	const runID = "0b6c3a4e-1d7f-4e55-9a51-2f7f0e4c9d10"
	for _, q := range []string{
		`INSERT INTO patch_batches (id, max_concurrent, stagger_seconds) VALUES ('b-policy', 2, 60)`,
		`INSERT INTO policies (id, name, priority) VALUES ('p1', 'Nightly', 10) ON CONFLICT DO NOTHING`,
		`INSERT INTO policy_fires (policy_id, fire_at) VALUES ('p1', '2026-06-01 02:00:00') ON CONFLICT DO NOTHING`,
	} {
		if _, err := f.d.Exec(f.ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	batchedRun := policysched.Run{RunID: runID, HostID: batched, PolicyID: "p1", PolicyName: "Nightly",
		Trigger: "recurring", FireAt: &fire, RebootPolicy: "never", BatchID: "b-policy", Stagger: 2 * time.Minute}
	if _, err := f.h.CreatePolicyRun(f.ctx, batchedRun); !errors.Is(err, policysched.ErrClaimLost) {
		t.Fatalf("a run whose claim does not name it must not be created: %v", err)
	}
	if _, err := f.d.Exec(f.ctx, `INSERT INTO policy_fire_hosts (policy_id, fire_at, host_id, patch_run_id, claimed_at)
	    VALUES ('p1', '2026-06-01 02:00:00', $1, $2, LOCALTIMESTAMP)`, batched, runID); err != nil {
		t.Fatal(err)
	}
	id, err := f.h.CreatePolicyRun(f.ctx, batchedRun)
	if err != nil || id != runID {
		t.Fatalf("batched run: %s %v", id, err)
	}
	var batch string
	var sched *time.Time
	if err := f.d.RawQueryRow(f.ctx, `SELECT batch_id, scheduled_at FROM patch_runs WHERE id = $1`, id).Scan(&batch, &sched); err != nil {
		t.Fatal(err)
	}
	if batch != "b-policy" || sched == nil || time.Until(*sched) < 90*time.Second {
		t.Errorf("batch %q scheduled %v: the stagger must delay dispatch", batch, sched)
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
	if len(q.tasks) != 1 || q.tasks[0].Type() != queue.TypePolicyHostCheck {
		t.Fatalf("tasks %v", q.tasks)
	}
	var p queue.PolicySchedulerPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.HostID != hostID {
		t.Errorf("payload %s %v", q.tasks[0].Payload(), err)
	}
}

func TestReportQueuesTheCVEStatesOfAScannedHost(t *testing.T) {
	queue.RegisterModuleTask(queue.ModuleTask{Type: queue.TypeVulnRestate, Queue: queue.QueueContextWork})
	f := newPostPatchFixture(t)
	q := &recordingQueue{}
	f.install.WithPolicyScheduler(q).WithNotifier(nil, f.d)
	scanned, other := insertBulkTestHost(t, f.d, "apt"), insertBulkTestHost(t, f.d, "apt")
	if _, err := f.d.Exec(f.ctx, `INSERT INTO vuln_host_state (host_id) VALUES ($1)`, scanned); err != nil {
		t.Fatal(err)
	}
	f.reportWith(scanned, false, 0, "")
	f.reportWith(other, false, 0, "")
	var got []string
	for _, task := range q.tasks {
		var p queue.VulnRestatePayload
		if task.Type() == queue.TypeVulnRestate && json.Unmarshal(task.Payload(), &p) == nil {
			got = append(got, p.HostID)
		}
	}
	if len(got) != 1 || got[0] != scanned {
		t.Errorf("queued for %v, want only %s", got, scanned)
	}
}
