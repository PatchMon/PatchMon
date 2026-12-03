package queue

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
)

func TestListRunScanTasksIncludesScansWaitingForAnOfflineAgent(t *testing.T) {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })

	retried := make(chan struct{}, 1)
	srv := asynq.NewServer(opt, asynq.Config{
		Queues:         map[string]int{QueueCompliance: 1},
		Concurrency:    1,
		LogLevel:       asynq.FatalLevel,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Hour },
	})
	mux := asynq.NewServeMux()
	mux.HandleFunc(TypeRunScan, func(context.Context, *asynq.Task) error {
		retried <- struct{}{}
		return fmt.Errorf("agent offline: %w", ErrRetryLater)
	})
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown()

	offline := "8ab66de3-b7ef-45f1-bcc9-105075f77623"
	queuedAt := time.Now().Add(-10 * time.Minute).UTC().Truncate(time.Second)
	task, err := NewRunScanTask(RunScanPayload{HostID: offline, ApiID: "api-offline", ProfileType: "openscap", QueuedAt: queuedAt})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	select {
	case <-retried:
	case <-time.After(10 * time.Second):
		t.Fatal("worker never ran the scan")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := inspector.GetTaskInfo(QueueCompliance, RunScanTaskID(offline))
		if err == nil && info.State == asynq.TaskStateRetry {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task never reached the retry state: %v %v", info, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	srv.Shutdown()

	later := "5f0d7f7e-2f3c-4c55-8a6f-2b8f3c2e9d11"
	task, err = NewRunScanTask(RunScanPayload{HostID: later, ApiID: "api-later", ProfileType: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(task, asynq.ProcessIn(time.Hour)); err != nil {
		t.Fatal(err)
	}

	got, err := ListRunScanTasks(t.Context(), inspector)
	if err != nil {
		t.Fatal(err)
	}
	byHost := map[string]RunScanTaskInfo{}
	for _, s := range got {
		byHost[s.HostID] = s
	}
	r, ok := byHost[offline]
	if !ok {
		t.Fatalf("a scan retrying while its agent is offline must be listed, got %+v", got)
	}
	if r.State != "retry" || r.ApiID != "api-offline" || r.ProfileName != "OpenSCAP" {
		t.Errorf("retrying scan = %+v", r)
	}
	if !r.StartedAt.Equal(queuedAt) {
		t.Errorf("StartedAt = %v, want the time it was queued %v, not the next retry", r.StartedAt, queuedAt)
	}
	if s, ok := byHost[later]; !ok || s.State != "scheduled" {
		t.Errorf("a scheduled scan must be listed, got %+v", got)
	}
}
