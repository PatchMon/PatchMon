package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestLicenseSweepEnqueuesOneRefreshPerDueContext(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	var mu sync.Mutex
	calls := 0
	h := NewLicenseSweepHandler(nil, nil, func(context.Context, string) bool {
		mu.Lock()
		calls++
		mu.Unlock()
		return true
	}, client, nil)
	for i := 0; i < 3; i++ {
		if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeLicenseSweep, nil)); err != nil {
			t.Fatal(err)
		}
	}
	tasks, err := inspector.ListPendingTasks(QueueLicense)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(tasks) != 1 || tasks[0].Type != TypeLicenseRefresh {
		t.Fatalf("calls %d tasks %+v, want 3 sweeps and one refresh task", calls, tasks)
	}
}

func TestLicenseSweepEnqueuesNothingWhenNotDue(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	h := NewLicenseSweepHandler(nil, nil, func(context.Context, string) bool { return false }, client, nil)
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeLicenseSweep, nil)); err != nil {
		t.Fatal(err)
	}
	if tasks, _ := inspector.ListPendingTasks(QueueLicense); len(tasks) != 0 {
		t.Fatalf("enqueued %d refresh tasks for a context that is not due", len(tasks))
	}
}

func TestLicenseRefreshRunsAgainstTheDefaultDatabase(t *testing.T) {
	ran := false
	h := NewLicenseRefreshHandler(nil, nil, func(context.Context) { ran = true })
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeLicenseRefresh, []byte(`{"host":""}`))); err != nil || !ran {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
}

func TestAFailedLicenseRefreshIsQueuedAgain(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	sweep := NewLicenseSweepHandler(nil, nil, func(context.Context, string) bool { return true }, client, nil)
	run := func() {
		t.Helper()
		if err := sweep.ProcessTask(context.Background(), asynq.NewTask(TypeLicenseSweep, nil)); err != nil {
			t.Fatal(err)
		}
	}
	run()

	failRefresh := asynq.HandlerFunc(func(context.Context, *asynq.Task) error { return errors.New("database unreachable") })
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{Concurrency: 1, Queues: map[string]int{QueueLicense: 1}, LogLevel: asynq.FatalLevel})
	if err := srv.Start(failRefresh); err != nil {
		t.Fatal(err)
	}
	waitForArchived(t, inspector, QueueLicense, 1)
	srv.Shutdown()

	mr.FastForward(licenseRefreshUnique + time.Second)
	run()
	if tasks, err := inspector.ListPendingTasks(QueueLicense); err != nil || len(tasks) != 1 {
		t.Fatalf("pending refreshes after a failed one = %d (%v), want 1", len(tasks), err)
	}
}

func TestAnArchivedRefreshWithAFixedIDDoesNotBlockTheNext(t *testing.T) {
	_, client, inspector := newMiniredisClient(t)
	const id = "license-refresh:"
	if _, err := client.Enqueue(asynq.NewTask(TypeLicenseRefresh, []byte(`{"host":""}`)), asynq.Queue(QueueLicense), asynq.TaskID(id)); err != nil {
		t.Fatal(err)
	}
	if err := inspector.ArchiveTask(QueueLicense, id); err != nil {
		t.Fatal(err)
	}
	if err := enqueueLicenseRefresh(client, ""); err != nil {
		t.Fatal(err)
	}
	if tasks, err := inspector.ListPendingTasks(QueueLicense); err != nil || len(tasks) != 1 {
		t.Fatalf("pending refreshes = %d (%v), want 1", len(tasks), err)
	}
}

func waitForArchived(t *testing.T, inspector *asynq.Inspector, queueName string, want int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		tasks, err := inspector.ListArchivedTasks(queueName)
		if err == nil && len(tasks) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("archived tasks on %s = %d (%v), want %d", queueName, len(tasks), err, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
