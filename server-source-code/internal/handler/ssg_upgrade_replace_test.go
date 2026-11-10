package handler

import (
	"errors"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestReplaceDeadSSGUpgrade(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	h := &ComplianceHandler{queueClient: client, queueInspector: inspector}

	mk := func(hostID, version string) *asynq.Task {
		t.Helper()
		task, err := queue.NewSSGUpgradeTask(queue.SSGUpgradePayload{HostID: hostID, ApiID: "api-" + hostID, SSGVersion: version})
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	enqueue := func(task *asynq.Task) string {
		t.Helper()
		info, err := client.Enqueue(task)
		if err != nil {
			t.Fatalf("enqueue: %v", err)
		}
		return info.ID
	}

	pending := enqueue(mk("h1", "0.1.82"))
	if _, err := client.Enqueue(mk("h1", "0.1.82")); !errors.Is(err, asynq.ErrDuplicateTask) {
		t.Fatalf("second enqueue: %v, want ErrDuplicateTask", err)
	}
	live, info, err := h.replaceDeadSSGUpgrade(mk("h1", "0.1.82"), "h1", "")
	if live != pending || info != nil || err != nil {
		t.Fatalf("pending upgrade: live=%q info=%v err=%v, want the pending task reported as already queued", live, info, err)
	}

	otherHost := enqueue(mk("h2", "0.1.82"))
	olderVersion := enqueue(mk("h1", "0.1.79"))
	for _, id := range []string{pending, otherHost, olderVersion} {
		if err := inspector.ArchiveTask(queue.QueueCompliance, id); err != nil {
			t.Fatalf("archive %s: %v", id, err)
		}
	}

	live, info, err = h.replaceDeadSSGUpgrade(mk("h1", "0.1.82"), "h1", "")
	if live != "" || err != nil || info == nil || info.ID == pending {
		t.Fatalf("archived upgrade: live=%q info=%v err=%v, want a new upgrade queued", live, info, err)
	}
	if _, err := inspector.GetTaskInfo(queue.QueueCompliance, pending); !errors.Is(err, asynq.ErrTaskNotFound) {
		t.Errorf("archived task holding the lock: err=%v, want it removed", err)
	}
	for _, id := range []string{otherHost, olderVersion} {
		if ti, err := inspector.GetTaskInfo(queue.QueueCompliance, id); err != nil || ti.State != asynq.TaskStateArchived {
			t.Errorf("unrelated archived task %s was touched: %v %v", id, ti, err)
		}
	}

	otherContext, err := queue.NewSSGUpgradeTask(queue.SSGUpgradePayload{HostID: "h4", ApiID: "api-h4", Host: "other.example.com", SSGVersion: "0.1.82"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := enqueue(otherContext)
	live, info, err = h.replaceDeadSSGUpgrade(mk("h4", "0.1.82"), "h4", "")
	if live == foreign || err != nil || info == nil {
		t.Fatalf("same host ID in another context: live=%q info=%v err=%v, want it ignored and an upgrade queued here", live, info, err)
	}

	if _, _, err := (&ComplianceHandler{queueClient: client}).replaceDeadSSGUpgrade(mk("h3", "0.1.82"), "h3", ""); !errors.Is(err, asynq.ErrDuplicateTask) {
		t.Errorf("no inspector: err=%v, want ErrDuplicateTask", err)
	}
}
