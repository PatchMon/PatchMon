package queue

import (
	"context"
	"sync"
	"testing"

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
	if calls != 3 || len(tasks) != 1 || tasks[0].Type != TypeLicenseRefresh || tasks[0].ID != "license-refresh:" {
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
