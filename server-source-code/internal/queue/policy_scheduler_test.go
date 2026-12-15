package queue

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

type fakeSchedEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
	err   error
}

func (f *fakeSchedEnqueuer) EnqueueContext(_ context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tasks = append(f.tasks, t)
	return &asynq.TaskInfo{}, f.err
}

func TestPolicySchedulerTickFansOutOneTaskPerContext(t *testing.T) {
	q := &fakeSchedEnqueuer{}
	h := NewPolicySchedulerHandler(&database.DB{}, nil, q, func(context.Context, *database.DB, string, string) error {
		t.Error("the tick must not sweep inline")
		return nil
	}, nil)
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); err != nil {
		t.Fatal(err)
	}
	if len(q.tasks) != 1 || q.tasks[0].Type() != TypePolicySchedulerContext {
		t.Fatalf("tasks %+v", q.tasks)
	}
	var p PolicySchedulerPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.Host != "" || p.HostID != "" {
		t.Errorf("payload %s %v", q.tasks[0].Payload(), err)
	}
	q.err = asynq.ErrDuplicateTask
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); err != nil {
		t.Errorf("a sweep still queued from the last minute is not an error: %v", err)
	}
	if err := NewPolicySchedulerHandler(&database.DB{}, nil, nil, func(context.Context, *database.DB, string, string) error { return nil }, nil).
		ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("no queue: %v", err)
	}
}

func TestPolicySchedulerTasksRouteByType(t *testing.T) {
	def := &database.DB{}
	type call struct{ host, only string }
	var calls []call
	var deadlines []time.Duration
	h := NewPolicySchedulerHandler(def, nil, &fakeSchedEnqueuer{}, func(ctx context.Context, d *database.DB, host, only string) error {
		if d != def || hostctx.DBFromContext(ctx) != def {
			t.Errorf("sweep got db %p (ctx %p), want %p", d, hostctx.DBFromContext(ctx), def)
		}
		dl, ok := ctx.Deadline()
		if !ok {
			t.Error("a sweep must run under a deadline")
		}
		deadlines = append(deadlines, time.Until(dl))
		calls = append(calls, call{host, only})
		return nil
	}, nil)
	ctxTask, err := NewPolicySchedulerContextTask("")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), ctxTask); err != nil || len(calls) != 1 || calls[0] != (call{}) {
		t.Fatalf("context sweep: %v %+v", err, calls)
	}
	hostTask, err := NewPolicySchedulerHostTask("", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if hostTask.Type() != TypePolicyHostCheck {
		t.Errorf("report hook type %q", hostTask.Type())
	}
	if err := h.ProcessTask(context.Background(), hostTask); err != nil || len(calls) != 2 || calls[1].only != "h1" {
		t.Fatalf("one host: %v %+v", err, calls)
	}
	if deadlines[0] > policySweepTimeout || deadlines[1] > policyHostCheckTimeout {
		t.Errorf("deadlines %v", deadlines)
	}
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicySchedulerContext, []byte("{bad"))); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("bad payload: %v", err)
	}
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicyHostCheck, []byte(`{}`))); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("host check without a host: %v", err)
	}

	pc := hostctx.NewPoolCache(&hostctx.Registry{}, nil, 0, nil)
	named := NewPolicySchedulerHandler(def, pc, &fakeSchedEnqueuer{}, func(context.Context, *database.DB, string, string) error {
		t.Error("an unknown context must never be swept against the default database")
		return nil
	}, nil)
	task, _ := NewPolicySchedulerHostTask("unknown.example.com", "h1")
	if err := named.ProcessTask(context.Background(), task); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("unknown context: %v", err)
	}
	if err := NewPolicySchedulerHandler(def, nil, nil, nil, nil).ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); err != nil {
		t.Errorf("no sweep configured: %v", err)
	}
}
