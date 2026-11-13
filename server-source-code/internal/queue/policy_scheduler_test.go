package queue

import (
	"context"
	"errors"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

func TestPolicySchedulerHandlerRoutesByPayload(t *testing.T) {
	def := &database.DB{}
	type call struct{ host, only string }
	var calls []call
	h := NewPolicySchedulerHandler(def, nil, func(ctx context.Context, d *database.DB, host, only string) error {
		if d != def || hostctx.DBFromContext(ctx) != def {
			t.Errorf("sweep got db %p (ctx %p), want %p", d, hostctx.DBFromContext(ctx), def)
		}
		calls = append(calls, call{host, only})
		return nil
	}, nil)
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); err != nil || len(calls) != 1 || calls[0] != (call{}) {
		t.Fatalf("sweep of every context: %v %+v", err, calls)
	}
	task, err := NewPolicySchedulerHostTask("", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ProcessTask(context.Background(), task); err != nil || len(calls) != 2 || calls[1].only != "h1" {
		t.Fatalf("one host: %v %+v", err, calls)
	}
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, []byte("{bad"))); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("bad payload: %v", err)
	}

	pc := hostctx.NewPoolCache(&hostctx.Registry{}, nil, 0, nil)
	named := NewPolicySchedulerHandler(def, pc, func(context.Context, *database.DB, string, string) error {
		t.Error("an unknown context must never be swept against the default database")
		return nil
	}, nil)
	task, _ = NewPolicySchedulerHostTask("unknown.example.com", "h1")
	if err := named.ProcessTask(context.Background(), task); !errors.Is(err, asynq.SkipRetry) {
		t.Errorf("unknown context: %v", err)
	}
	if err := NewPolicySchedulerHandler(def, nil, nil, nil).ProcessTask(context.Background(), asynq.NewTask(TypePolicyScheduler, nil)); err != nil {
		t.Errorf("no sweep configured: %v", err)
	}
}
