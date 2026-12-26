package queue

import (
	"context"
	"fmt"
	"sync"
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

func TestAJobOnItsLastTryMayRunOverTheShare(t *testing.T) {
	setMultiContext(t, true)
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	started := make(chan string, 16)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		started <- task.Type()
		<-release
		return nil
	}))
	queueOne := func(n, tries int) {
		t.Helper()
		if _, err := client.Enqueue(asynq.NewTask(TypeRunPatch, fmt.Appendf(nil, `{"host":"ctx-a.example.com","n":%d}`, n)), asynq.Queue(QueuePatching), asynq.MaxRetry(tries)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range contextWorkers {
		queueOne(i, 1)
		waitStarted(t, started, TypeRunPatch)
	}
	for i := range lastTryWorkers {
		queueOne(10+i, 0)
		waitStarted(t, started, TypeRunPatch)
	}
	queueOne(20, 0)
	waitFor(t, "the last job to be at hand", func() bool {
		active, err := inspector.ListActiveTasks(QueuePatching)
		return err == nil && len(active) == contextWorkers+lastTryWorkers+1
	})
	time.Sleep(300 * time.Millisecond)
	if len(started) != 0 {
		t.Error("a context holds more workers than its share and the ones for last tries")
	}
	close(release)
	waitStarted(t, started, TypeRunPatch)
	if info, err := inspector.GetQueueInfo(QueuePatching); err != nil || info.Archived != 0 {
		t.Errorf("%+v (%v)", info, err)
	}
}

func queueSweeps(t *testing.T, client *asynq.Client, contexts int) {
	t.Helper()
	for i := range contexts {
		task, err := NewPolicySchedulerContextTask(fmt.Sprintf("ctx-%d.example.com", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Enqueue(task); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJobsWithOneTryNeverRunWithoutAWorker(t *testing.T) {
	setMultiContext(t, true)
	share, pool := shareWait, poolWait
	shareWait, poolWait = 20*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { shareWait, poolWait = share, pool })
	mr, client, inspector := newMiniredisClient(t)
	const contexts = 60
	var mu sync.Mutex
	running, most, runs := 0, 0, map[string]int{}
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		mu.Lock()
		running++
		most = max(most, running)
		runs[string(task.Payload())]++
		mu.Unlock()
		time.Sleep(100 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	}))
	queueSweeps(t, client, contexts)
	waitFor(t, "every context to be swept", func() bool {
		info, err := inspector.GetQueueInfo(QueuePolicyScheduler)
		return err == nil && info.Completed == contexts
	})
	mu.Lock()
	defer mu.Unlock()
	if most > poolWorkers[PoolCritical] || len(runs) != contexts {
		t.Errorf("%d jobs at once in a pool of %d, %d of %d contexts swept", most, poolWorkers[PoolCritical], len(runs), contexts)
	}
	for sweep, n := range runs {
		if n != 1 {
			t.Errorf("%s ran %d times", sweep, n)
		}
	}
}

func TestJobsWithOneTryGoBackAtAShutdown(t *testing.T) {
	setMultiContext(t, true)
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	var started atomic.Int32
	w := quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
		started.Add(1)
		<-release
		return nil
	}))
	workers := poolWorkers[PoolCritical]
	const waiting = 15
	queueSweeps(t, client, workers+waiting)
	waitFor(t, "every job to be at hand", func() bool {
		active, err := inspector.ListActiveTasks(QueuePolicyScheduler)
		return err == nil && len(active) == workers+waiting
	})
	done := make(chan struct{})
	go func() { w.Shutdown(); close(done) }()
	<-w.closing
	close(release)
	<-done
	info, err := inspector.GetQueueInfo(QueuePolicyScheduler)
	if err != nil || info.Pending != waiting || info.Completed != workers || info.Archived != 0 {
		t.Errorf("%+v (%v), want %d jobs back in the queue", info, err, waiting)
	}
	if n := int(started.Load()); n != workers {
		t.Errorf("%d jobs started, want %d", n, workers)
	}
}

func TestAJobThatStillWaitsCoversItsNextCopy(t *testing.T) {
	setMultiContext(t, true)
	mr, client, inspector := newMiniredisClient(t)
	release := make(chan struct{})
	var sweeps atomic.Int32
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(_ context.Context, task *asynq.Task) error {
		if tenantHostFromPayload(task.Payload()) == "ctx-late.example.com" {
			sweeps.Add(1)
			return nil
		}
		<-release
		return nil
	}))
	queueSweeps(t, client, poolWorkers[PoolCritical])
	waitFor(t, "the pool to be full", func() bool {
		active, err := inspector.ListActiveTasks(QueuePolicyScheduler)
		return err == nil && len(active) == poolWorkers[PoolCritical]
	})
	for range 3 {
		if _, err := client.Enqueue(asynq.NewTask(TypePolicySchedulerContext, []byte(`{"host":"ctx-late.example.com"}`)), asynq.Queue(QueuePolicyScheduler), asynq.MaxRetry(0)); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "one of the three to wait", func() bool {
		info, err := inspector.GetQueueInfo(QueuePolicyScheduler)
		return err == nil && info.Pending == 0 && info.Active == poolWorkers[PoolCritical]+1
	})
	close(release)
	waitFor(t, "the queue to be empty", func() bool {
		info, err := inspector.GetQueueInfo(QueuePolicyScheduler)
		return err == nil && info.Pending+info.Active == 0
	})
	if n := sweeps.Load(); n != 1 {
		t.Errorf("the context was swept %d times, want once", n)
	}
}

func TestTheLineServesQueuesByTheirWeight(t *testing.T) {
	p := newPoolLine(1, map[string]int{"light": 1, "heavy": 3}, make(chan struct{}))
	stuck := &contextShare{limit: 1, running: 1}
	p.line = []*job{{queue: "heavy", canReturn: true, of: stuck}, {queue: "light", of: &contextShare{limit: 1}}, {queue: "light", of: &contextShare{limit: 1}}, {queue: "heavy", of: &contextShare{limit: 1}}}
	picks := map[int]int{}
	const rounds = 10000
	for range rounds {
		picks[p.next()]++
	}
	if picks[1]+picks[3] != rounds || picks[3] < rounds*70/100 || picks[3] > rounds*80/100 {
		t.Errorf("picked %v, want the first job that may start of each queue, 1 to 3", picks)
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
