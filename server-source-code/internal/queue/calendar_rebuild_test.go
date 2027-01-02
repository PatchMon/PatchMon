package queue

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

func calendarPayload(t *testing.T, task *asynq.Task) CalendarRebuildPayload {
	t.Helper()
	var p CalendarRebuildPayload
	if err := json.Unmarshal(task.Payload(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCalendarMaintainQueuesAFullRebuildPerContext(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		t.Error("the daily tick must not rebuild inline")
		return nil
	}, nil)
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeCalendarMaintain, nil)); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 1 || q.tasks[0].Type() != TypeCalendarRebuild {
		t.Fatalf("tasks %+v", q.tasks)
	}
	if p := calendarPayload(t, q.tasks[0]); p.Host != "" || !p.Full {
		t.Errorf("payload %+v", p)
	}
}

func TestCalendarRebuildRunsInTheDefaultContext(t *testing.T) {
	def := &database.DB{}
	var got *database.DB
	var gotFull bool
	h := NewCalendarRebuildHandler(def, nil, nil, func(ctx context.Context, d *database.DB, full, _ bool) error {
		got, gotFull = d, full
		if hostctx.TenantHostKey(ctx) != "" {
			t.Errorf("context host %q", hostctx.TenantHostKey(ctx))
		}
		return nil
	}, nil)
	task, err := NewCalendarRebuildTask("", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if got != def || gotFull {
		t.Fatalf("rebuilt %p full=%v, want the default DB", got, gotFull)
	}
}

func TestCalendarRebuildWaitsForAFreeSlot(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	ran := 0
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		ran++
		return nil
	}, nil)
	h.slots = make(chan struct{}, 2)
	h.slots <- struct{}{}
	h.slots <- struct{}{}
	task, _ := NewCalendarRebuildTask("ctx.example", false)
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if ran != 0 || len(q.tasks) != 1 {
		t.Fatalf("ran %d, queued %d; a busy process must hand the task back", ran, len(q.tasks))
	}
	if p := calendarPayload(t, q.tasks[0]); p.Host != "ctx.example" || p.Deferred != 1 {
		t.Errorf("deferred payload %+v", p)
	}
	<-h.slots
	if err := h.ProcessTask(context.Background(), task); err != nil || ran != 1 || len(h.slots) != 1 {
		t.Fatalf("with a free slot: err=%v ran=%d slots=%d", err, ran, len(h.slots))
	}
}

func TestCalendarRebuildLaterRequeues(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		return &CalendarRebuildLater{After: 3 * time.Minute}
	}, nil)
	task, _ := NewCalendarRebuildTask("ctx.example", false)
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 1 || calendarPayload(t, q.tasks[0]).Deferred != 1 {
		t.Fatalf("tasks %+v", q.tasks)
	}
}

func TestRequestCalendarRebuildQueuesAUniqueTask(t *testing.T) {
	q := &fakeSchedEnqueuer{err: asynq.ErrDuplicateTask}
	if err := RequestCalendarRebuild(context.Background(), q, "ctx.example"); err != nil {
		t.Fatalf("a duplicate is not an error: %v", err)
	}
	if len(q.tasks) != 1 || calendarPayload(t, q.tasks[0]).Full {
		t.Fatalf("tasks %+v", q.tasks)
	}
}

func TestCalendarRebuildDropsAfterTooManyDeferrals(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		return &CalendarRebuildLater{After: time.Second}
	}, nil)
	task, err := newCalendarRebuildTask(CalendarRebuildPayload{Host: "ctx.example", Deferred: calendarMaxDeferrals}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), task); err != nil || len(q.tasks) != 0 {
		t.Fatalf("err=%v queued=%d", err, len(q.tasks))
	}
}

func TestCalendarRebuildAgedTaskWaitsForASlot(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	ran := make(chan struct{}, 1)
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		ran <- struct{}{}
		return nil
	}, nil)
	h.slots = make(chan struct{}, 1)
	h.slots <- struct{}{}
	go func() {
		time.Sleep(200 * time.Millisecond)
		<-h.slots
	}()
	task, _ := newCalendarRebuildTask(CalendarRebuildPayload{Host: "ctx.example", Deferred: calendarAgedAfter}, 0)
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ran:
	default:
		t.Fatalf("an aged task must wait for the slot instead of deferring again (queued %d)", len(q.tasks))
	}
}

func TestCalendarRebuildHoldsAtMostOneWaiter(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error { return nil }, nil)
	h.slots, h.waiters = make(chan struct{}, 2), make(chan struct{}, 1)
	h.slots <- struct{}{}
	h.slots <- struct{}{}
	h.waiters <- struct{}{}
	task, _ := newCalendarRebuildTask(CalendarRebuildPayload{Host: "ctx.example", Deferred: calendarAgedAfter + 1}, 0)
	start := time.Now()
	if err := h.ProcessTask(context.Background(), task); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond || len(q.tasks) != 1 {
		t.Fatalf("with a waiter already blocked, an aged task must defer at once: %v, queued %d", elapsed, len(q.tasks))
	}
}

func TestCalendarRebuildWorkerOccupancy(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	release := make(chan struct{})
	var mu sync.Mutex
	inside := 0
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, bool, bool) error {
		<-release
		return nil
	}, nil)
	h.slots, h.waiters = make(chan struct{}, CalendarRebuildSlots), make(chan struct{}, 1)
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task, _ := newCalendarRebuildTask(CalendarRebuildPayload{Host: "ctx.example", Deferred: calendarAgedAfter + i%2}, 0)
			mu.Lock()
			inside++
			mu.Unlock()
			_ = h.ProcessTask(context.Background(), task)
			mu.Lock()
			inside--
			mu.Unlock()
		}()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := inside
		mu.Unlock()
		if n <= CalendarRebuildSlots+1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	held := inside
	mu.Unlock()
	if held > CalendarRebuildSlots+1 {
		t.Fatalf("%d calendar tasks still hold a worker, want at most %d", held, CalendarRebuildSlots+1)
	}
	close(release)
	wg.Wait()
}

func TestCalendarFirstBuildsFanOutOnlyMissing(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	var got []bool
	h := NewCalendarRebuildHandler(&database.DB{}, nil, q, func(_ context.Context, _ *database.DB, full, ifMissing bool) error {
		got = append(got, full, ifMissing)
		return nil
	}, nil)
	start, err := NewCalendarFirstBuildsTask()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), start); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 1 {
		t.Fatalf("queued %d", len(q.tasks))
	}
	if p := calendarPayload(t, q.tasks[0]); !p.Full || !p.IfMissing || p.Host != "" {
		t.Fatalf("payload %+v", p)
	}
	if err := h.ProcessTask(context.Background(), q.tasks[0]); err != nil || len(got) != 2 || !got[0] || !got[1] {
		t.Fatalf("rebuild called with %v: %v", got, err)
	}
}
