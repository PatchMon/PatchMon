package queue

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hibiken/asynq"
)

func TestStuckJobsOfOneContextLeaveWorkersForTheOthers(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	started := make(chan string, 256)
	var stuck, done atomic.Int32
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		if tenantHostFromPayload(task.Payload()) == "ctx-a.example.com" {
			stuck.Add(1)
			<-release
			done.Add(1)
			return nil
		}
		started <- task.Type()
		return nil
	}))
	jobs := map[string]string{TypeRunPatch: QueuePatching, TypeRunScan: QueueCompliance}
	const each = 20
	for i := range each {
		for typ, q := range jobs {
			if _, err := client.Enqueue(asynq.NewTask(typ, fmt.Appendf(nil, `{"host":"ctx-a.example.com","n":%d}`, i)), asynq.Queue(q), asynq.MaxRetry(1)); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitFor(t, "the context to use its share of both pools", func() bool { return stuck.Load() == 2*contextWorkers })
	for typ, q := range jobs {
		if _, err := client.Enqueue(asynq.NewTask(typ, []byte(`{"host":"ctx-b.example.com"}`)), asynq.Queue(q)); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started, typ)
	}
	time.Sleep(2500 * time.Millisecond)
	if n := stuck.Load(); n != 2*contextWorkers {
		t.Errorf("the context holds %d workers, want %d", n, 2*contextWorkers)
	}
	for _, q := range jobs {
		tasks, err := inspector.ListRetryTasks(q)
		if err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if task.Retried != 0 || retryTaskState(task) != "delayed" {
				t.Errorf("a waiting job used %d tries and shows as %s: %s", task.Retried, retryTaskState(task), task.LastErr)
			}
		}
	}
	close(release)
	waitFor(t, "every job to run", func() bool { return done.Load() == 2*each })
	for _, q := range jobs {
		if info, err := inspector.GetQueueInfo(q); err != nil || info.Archived != 0 {
			t.Errorf("%s: %+v (%v)", q, info, err)
		}
	}
}

func TestAJobWithoutTriesLeftRunsOverTheShare(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	started := make(chan string, 16)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		started <- task.Type()
		<-release
		return nil
	}))
	defer close(release)
	for i := range contextWorkers + 1 {
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, fmt.Appendf(nil, `{"host":"ctx-a.example.com","n":%d}`, i)), asynq.Queue(QueuePatching), asynq.MaxRetry(0)); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started, TypeRunPatch)
	}
	if info, err := inspector.GetQueueInfo(QueuePatching); err != nil || info.Archived != 0 {
		t.Errorf("%+v (%v)", info, err)
	}
}

func TestAServerWithOneContextUsesEveryWorker(t *testing.T) {
	mr, client, _ := newMiniredisClient(t)
	release := make(chan struct{})
	started := make(chan string, 16)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		started <- task.Type()
		<-release
		return nil
	}))
	defer close(release)
	for range poolWorkers[PoolCritical] {
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, []byte(`{"host":""}`)), asynq.Queue(QueuePatching)); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started, TypeRunPatch)
	}
}
