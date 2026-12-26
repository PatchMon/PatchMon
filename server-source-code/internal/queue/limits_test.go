package queue

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/hibiken/asynq"
)

func TestEveryCriticalJobHasATimeLimit(t *testing.T) {
	mr, client, _ := newMiniredisClient(t)
	left := make(chan time.Duration, 1)
	quietWorkers(t, mr.Addr(), asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		deadline, _ := ctx.Deadline()
		left <- time.Until(deadline)
		return nil
	}))
	critical := PoolQueues(PoolCritical)
	for typ, queues := range jobQueues {
		for _, q := range queues {
			if _, err := client.Enqueue(asynq.NewTask(typ, nil), asynq.Queue(q)); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-left:
				if _, ok := critical[q]; ok != (got <= 2*time.Minute) {
					t.Errorf("%s on %s may run for %s", typ, q, got.Round(time.Second))
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("%s did not start", typ)
			}
		}
	}
}

func TestASweepLeavesABusyContextBehind(t *testing.T) {
	prev := sweepContextLimit
	sweepContextLimit = 300 * time.Millisecond
	t.Cleanup(func() { sweepContextLimit = prev })
	reg := hostctxtest.Registry(t,
		&hostctx.Entry{ID: "ca", Host: "a.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/a"},
		&hostctx.Entry{ID: "cb", Host: "b.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/b"})
	a, b := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	pc := hostctxtest.PoolCache(reg, map[string]*database.DB{"a.example.test": a, "b.example.test": b})
	var mu sync.Mutex
	done := map[string]bool{}
	began := time.Now()
	n := sweepContexts(t.Context(), "test", b, pc, discardLog(), func(ctx context.Context, d *database.DB, host string) {
		pause := 0
		if host == "a.example.test" {
			pause = 30
		}
		_, err := d.Exec(ctx, "SELECT pg_sleep($1)", pause)
		mu.Lock()
		defer mu.Unlock()
		done[host] = err == nil
	})
	want := map[string]bool{"": true, "a.example.test": false, "b.example.test": true}
	if n != 3 || !maps.Equal(done, want) || time.Since(began) > 5*time.Second {
		t.Fatalf("%d contexts in %s: %v, want %v", n, time.Since(began), done, want)
	}
}

func TestATimeLimitDuringTheSendReturnsTheRun(t *testing.T) {
	prev := taskSendTimeout
	taskSendTimeout = 1500 * time.Millisecond
	t.Cleanup(func() { taskSendTimeout = prev })
	f := newDeadlineFixture(t)
	hostID, runID := f.run(nil, nil)
	stallAgent(t, f.reg, hostID)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			var status string
			if f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, runID).Scan(&status) == nil && status == "running" {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := f.h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("the job ended before its limit")
	}
	if status, _ := f.status(runID); status != "queued" {
		t.Errorf("run is %s, want queued", status)
	}
}
