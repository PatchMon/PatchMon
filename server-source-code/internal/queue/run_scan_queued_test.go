package queue

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestRunScanQueuedAtFallsBackForTasksWithoutAQueueTime(t *testing.T) {
	queued := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	failed := queued.Add(time.Hour)
	next := failed.Add(time.Hour)
	cases := []struct {
		name string
		info asynq.TaskInfo
		p    RunScanPayload
		want time.Time
	}{
		{"payload time", asynq.TaskInfo{LastFailedAt: failed, NextProcessAt: next}, RunScanPayload{QueuedAt: queued}, queued},
		{"retrying legacy task", asynq.TaskInfo{LastFailedAt: failed, NextProcessAt: next}, RunScanPayload{}, failed},
		{"waiting legacy task", asynq.TaskInfo{NextProcessAt: next}, RunScanPayload{}, next},
	}
	for _, c := range cases {
		if got := RunScanQueuedAt(&c.info, c.p); !got.Equal(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRunScanKeepsItsQueuedRecordOnlyWhileWaitingForTheAgent(t *testing.T) {
	d := pgtest.Open(t)
	ctx := t.Context()
	hostID, apiID := uuid.NewString(), "api-"+uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled)
		VALUES ($1, 'offline', 'linux', '1', NOW(), $2, $2, true)`, hostID, apiID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO compliance_queued_scans (host_id, profile_type) VALUES ($1, 'all')`, hostID); err != nil {
		t.Fatal(err)
	}
	recorded := func() bool {
		rows, err := d.Queries.ListComplianceQueuedScans(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows) == 1 && rows[0].HostID == hostID
	}
	h := NewRunScanHandler(agentregistry.New(), d, nil, store.NewComplianceStore(d), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))

	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	srv := asynq.NewServer(opt, asynq.Config{
		Queues:         map[string]int{QueueCompliance: 1},
		Concurrency:    1,
		LogLevel:       asynq.FatalLevel,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return time.Hour },
	})
	mux := asynq.NewServeMux()
	mux.Handle(TypeRunScan, h)
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown()

	task, err := NewRunScanTask(RunScanPayload{HostID: hostID, ApiID: apiID, ProfileType: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(task); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		info, err := inspector.GetTaskInfo(QueueCompliance, RunScanTaskID(hostID))
		if err == nil && info.State == asynq.TaskStateRetry {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("task never reached the retry state: %v %v", info, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	srv.Shutdown()
	if !recorded() {
		t.Fatal("a scan waiting for its offline agent must stay recorded as queued")
	}

	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatalf("final attempt = %v", err)
	}
	if recorded() {
		t.Fatal("a scan that gave up waiting must no longer be recorded as queued")
	}
}
