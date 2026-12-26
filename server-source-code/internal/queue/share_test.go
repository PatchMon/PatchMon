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
	setMultiContext(t, true)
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
	setMultiContext(t, true)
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

func waitLong(t *testing.T) {
	t.Helper()
	share, pool := shareWait, poolWait
	shareWait, poolWait = time.Minute, time.Minute
	t.Cleanup(func() { shareWait, poolWait = share, pool })
}

func TestJobsAtHandDoNotStartDuringAShutdown(t *testing.T) {
	setMultiContext(t, true)
	waitLong(t)
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	var started atomic.Int32
	w := quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
		started.Add(1)
		<-release
		return nil
	}))
	const waiting = 6
	for i := range contextWorkers + waiting {
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, fmt.Appendf(nil, `{"host":"ctx-a.example.com","n":%d}`, i)), asynq.Queue(QueuePatching), asynq.MaxRetry(1)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "every job to be at hand", func() bool {
		active, err := inspector.ListActiveTasks(QueuePatching)
		return err == nil && len(active) == contextWorkers+waiting
	})
	done := make(chan struct{})
	go func() { w.Shutdown(); close(done) }()
	waitFor(t, "the waiting jobs to go back", func() bool {
		back, err := inspector.ListRetryTasks(QueuePatching)
		return err == nil && len(back) == waiting && back[0].Retried == 0
	})
	close(release)
	<-done
	if started.Load() != contextWorkers {
		t.Errorf("%d jobs started, want %d", started.Load(), contextWorkers)
	}
}

func TestJobsOverTheShareStartAsSoonAsOneEnds(t *testing.T) {
	setMultiContext(t, true)
	waitLong(t)
	mr, client, inspector := newMiniredisClient(t)
	const jobs = 10 * contextWorkers
	next := make(chan struct{})
	var started, most, running atomic.Int32
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
		most.Store(max(most.Load(), running.Add(1)))
		defer running.Add(-1)
		started.Add(1)
		<-next
		return nil
	}))
	for i := range jobs {
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, fmt.Appendf(nil, `{"host":"ctx-a.example.com","n":%d}`, i)), asynq.Queue(QueuePatching), asynq.MaxRetry(1)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "every job to be at hand", func() bool {
		active, err := inspector.ListActiveTasks(QueuePatching, asynq.PageSize(jobs))
		return err == nil && len(active) == jobs
	})
	for n := range jobs {
		if want := min(int32(n+contextWorkers), jobs); started.Load() != want {
			t.Fatalf("%d jobs started after %d ended, want %d", started.Load(), n, want)
		}
		next <- struct{}{}
		waitFor(t, "the next job", func() bool { return started.Load() == min(int32(n+1+contextWorkers), jobs) })
	}
	if most.Load() != contextWorkers {
		t.Errorf("the context held %d workers, want %d", most.Load(), contextWorkers)
	}
	if away, err := inspector.ListRetryTasks(QueuePatching); err != nil || len(away) != 0 {
		t.Errorf("%d jobs were sent away (%v)", len(away), err)
	}
}

func TestJobsSentAwayComeBackOneAfterAnother(t *testing.T) {
	now := time.Now()
	s := &contextShare{limit: contextWorkers, running: contextWorkers, moved: now, took: 400 * time.Millisecond}
	var last time.Duration
	for i := range 1000 {
		away := s.away(now)
		if away < shortestAway || away > longestAway || away < last {
			t.Fatalf("job %d stays away for %s after one of %s", i, away, last)
		}
		if i == 19 && away != shortestAway+20*50*time.Millisecond {
			t.Errorf("job 20 stays away for %s", away)
		}
		last = away
	}
	if last != longestAway {
		t.Errorf("the last job stays away for %s, want %s", last, longestAway)
	}
	if away := (&contextShare{limit: contextWorkers, moved: now.Add(-time.Hour)}).away(now); away != shortestAway {
		t.Errorf("a job that waits for the other contexts stays away for %s", away)
	}
}

func TestAServerWithOneContextUsesEveryWorker(t *testing.T) {
	setMultiContext(t, false)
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
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, []byte(`{"host":"patchmon.example.com"}`)), asynq.Queue(QueuePatching)); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started, TypeRunPatch)
	}
}
