package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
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

func TestAPanicInOneContextOfASweepIsThatContextsFailure(t *testing.T) {
	entries := []*hostctx.Entry{{ID: "ca", Host: "a.example.test", DatabaseURL: "a"}, {ID: "cb", Host: "b.example.test", DatabaseURL: "b"}}
	pc := hostctxtest.PoolCache(hostctxtest.Registry(t, entries...), map[string]*database.DB{"a.example.test": {}, "b.example.test": {}})
	var logs bytes.Buffer
	var mu sync.Mutex
	done := map[string]bool{}
	sweepContexts(t.Context(), "license-sweep", &database.DB{}, pc, slog.New(slog.NewTextHandler(&logs, nil)), func(_ context.Context, _ *database.DB, host string) {
		if host != "b.example.test" {
			panic("boom")
		}
		mu.Lock()
		defer mu.Unlock()
		done[host] = true
	})
	if !done["b.example.test"] {
		t.Error("the other context was not swept")
	}
	if s := logs.String(); strings.Count(s, "panic=boom") != 2 || !strings.Contains(s, "job=license-sweep context=a.example.test") {
		t.Errorf("log: %s", s)
	}
}

func TestAPanicInOneContextOfARoundLeavesTheOthers(t *testing.T) {
	entries := []*hostctx.Entry{{ID: "ca", Host: "a.example.test", DatabaseURL: "a"}, {ID: "cb", Host: "b.example.test", DatabaseURL: "b"}}
	pc := hostctxtest.PoolCache(hostctxtest.Registry(t, entries...), map[string]*database.DB{"a.example.test": {}, "b.example.test": {}})
	visited := map[string]bool{}
	forEachDB(t.Context(), &database.DB{}, pc, func(_ context.Context, _ *database.DB, host string) {
		visited[host] = true
		panic("boom")
	})
	if len(visited) != 3 {
		t.Errorf("visited %v, want the default database and both contexts", visited)
	}
}

func TestOpeningAPoolCountsTowardsTheContextsPart(t *testing.T) {
	prev := sweepContextLimit
	sweepContextLimit = 100 * time.Millisecond
	t.Cleanup(func() { sweepContextLimit = prev })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "ca", Host: "a.example.test", DatabaseURL: "a"})
	pc := hostctx.NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(ctx context.Context, _ *hostctx.Entry) (*database.DB, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(30 * time.Second):
			return &database.DB{}, nil
		}
	})
	began := time.Now()
	sweepContexts(t.Context(), "test", nil, pc, discardLog(), func(context.Context, *database.DB, string) {
		t.Error("the context was swept without its database")
	})
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the sweep took %s", took)
	}
}

func TestATimeLimitDuringTheSendReturnsTheRun(t *testing.T) {
	prev := taskSendTimeout
	t.Cleanup(func() { taskSendTimeout = prev })
	// The job's limit passes while it writes to an agent that does not read. A machine so slow that the write ends before this is seen gets more time.
	for taskSendTimeout = 500 * time.Millisecond; ; taskSendTimeout *= 2 {
		f := newDeadlineFixture(t)
		hostID, runID := f.run(nil, nil)
		stallAgent(t, f.reg, hostID)
		ctx, cancel := context.WithCancel(f.ctx)
		sent := make(chan struct{})
		go func() {
			for ctx.Err() == nil {
				select {
				case <-sent:
					return
				case <-time.After(5 * time.Millisecond):
				}
				if sendsToAnAgent() {
					cancel()
				}
			}
		}()
		payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
		err := f.h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload))
		close(sent)
		inTime := errors.Is(ctx.Err(), context.Canceled)
		cancel()
		if !inTime && taskSendTimeout < 8*time.Second {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !inTime {
			t.Fatal("the job ended before its limit")
		}
		if status, _ := f.status(runID); status != "queued" {
			t.Errorf("run is %s, want queued", status)
		}
		return
	}
}

// sendsToAnAgent says whether a job is in the middle of a send with a time limit.
func sendsToAnAgent() bool {
	stacks := make([]byte, 1<<20)
	return bytes.Contains(stacks[:runtime.Stack(stacks, true)], []byte("agentregistry.(*agentConn).writeWithin("))
}

func TestAFailedHostDownCheckIsLoggedAndTheOthersCarryOn(t *testing.T) {
	reg := hostctxtest.Registry(t,
		&hostctx.Entry{ID: "ca", Host: "a.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/a"},
		&hostctx.Entry{ID: "cb", Host: "b.example.test", DatabaseURL: "postgresql://u:p@127.0.0.1:1/b"})
	main, a, b := pgtest.OpenEmpty(t), pgtest.OpenEmpty(t), pgtest.OpenEmpty(t)
	if _, err := a.Exec(t.Context(), `ALTER TABLE host_policy_overrides RENAME TO gone`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exec(t.Context(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, last_update, updated_at, api_id, api_key)
		VALUES ('h', 'h', 'linux', '1', 'active', NOW() - interval '2 days', NOW(), 'h', 'h')`); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	pc := hostctxtest.PoolCache(reg, map[string]*database.DB{"a.example.test": a, "b.example.test": b})
	h := NewHostStatusMonitorHandler(main, pc, nil, notifications.NewEmitter(nil, nil, nil), slog.New(slog.NewTextHandler(&logs, nil)))
	if err := h.ProcessTask(t.Context(), asynq.NewTask(TypeHostStatusMonitor, nil)); err != nil {
		t.Fatal(err)
	}
	s := logs.String()
	if strings.Count(s, "level=WARN") != 1 || !strings.Contains(s, "context=a.example.test error=") || !strings.Contains(s, "alerts_created=1 hosts_processed=3") {
		t.Errorf("log: %s", s)
	}
}
