package queue

import (
	"context"
	"encoding/json"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func TestCalendarMaintainQueuesAFullRebuildPerContext(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, nil, nil, q, func(context.Context, *database.DB, bool) error {
		t.Error("the daily tick must not rebuild inline")
		return nil
	}, nil)
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypeCalendarMaintain, nil)); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 1 || q.tasks[0].Type() != TypeCalendarRebuild {
		t.Fatalf("tasks %+v", q.tasks)
	}
	var p CalendarRebuildPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.Host != "" || !p.Full {
		t.Errorf("payload %s %v", q.tasks[0].Payload(), err)
	}
}

func TestCalendarRebuildRunsInTheDefaultContext(t *testing.T) {
	def := &database.DB{}
	var got *database.DB
	var gotFull bool
	h := NewCalendarRebuildHandler(def, nil, nil, nil, nil, func(ctx context.Context, d *database.DB, full bool) error {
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

func TestRequestCalendarRebuildWithoutRedisQueuesEachTime(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	for i := 0; i < 2; i++ {
		if err := RequestCalendarRebuild(context.Background(), nil, q, "ctx.example"); err != nil {
			t.Fatal(err)
		}
	}
	if len(q.tasks) != 2 {
		t.Fatalf("queued %d", len(q.tasks))
	}
}

func TestRequestCalendarRebuildDebouncesUntilTheTaskStarts(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	q := &fakeSchedEnqueuer{}
	for i := 0; i < 3; i++ {
		if err := RequestCalendarRebuild(context.Background(), rdb, q, "ctx.example"); err != nil {
			t.Fatal(err)
		}
	}
	if len(q.tasks) != 1 {
		t.Fatalf("queued %d, want 1 while the first is waiting", len(q.tasks))
	}
	h := NewCalendarRebuildHandler(&database.DB{}, nil, rdb, nil, nil, func(context.Context, *database.DB, bool) error { return nil }, nil)
	if err := h.ProcessTask(context.Background(), q.tasks[0]); err != nil {
		t.Fatal(err)
	}
	if err := RequestCalendarRebuild(context.Background(), rdb, q, "ctx.example"); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 2 {
		t.Fatalf("a change after the task started must queue another: %d", len(q.tasks))
	}
}
