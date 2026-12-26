package queue

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/context/hostctxtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

func upgradingPools(t *testing.T) *hostctx.PoolCache {
	t.Helper()
	ready := &database.DB{}
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "a", Host: "ready.example.test", DatabaseURL: "a"}, &hostctx.Entry{ID: "b", Host: "upgrading.example.test", DatabaseURL: "b"})
	return hostctx.NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(_ context.Context, e *hostctx.Entry) (*database.DB, error) {
		if e.ID == "b" {
			return nil, hostctx.ErrUpgrading
		}
		return ready, nil
	})
}

func TestARoundLeavesOutContextsThatAreBeingUpgraded(t *testing.T) {
	var got []string
	forEachDB(context.Background(), nil, upgradingPools(t), func(_ context.Context, _ *database.DB, host string) { got = append(got, host) })
	if fmt.Sprint(got) != "[ ready.example.test]" {
		t.Errorf("contexts visited %q", got)
	}
}

func TestAJobWaitsForItsContextWithoutUsingARetry(t *testing.T) {
	pools := upgradingPools(t)
	mr, client, inspector := newMiniredisClient(t)
	const q = "upgrade-test"
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{Concurrency: 1, Queues: map[string]int{q: 1}, LogLevel: asynq.FatalLevel,
		RetryDelayFunc: retryDelay, IsFailure: isFailure})
	if err := srv.Start(waitForUpgrade(client)(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		_, _, err := resolveDBForHost(ctx, "upgrading.example.test", nil, pools)
		return err
	}))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	if _, err := client.Enqueue(asynq.NewTask("once", nil), asynq.Queue(q), asynq.MaxRetry(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Enqueue(asynq.NewTask("again", nil), asynq.Queue(q), asynq.MaxRetry(3)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		tasks, _ := inspector.ListRetryTasks(q)
		if len(tasks) == 1 {
			wait := time.Until(tasks[0].NextProcessAt)
			if tasks[0].Type != "again" || tasks[0].Retried != 0 || wait > upgradeRetryDelay || wait < upgradeRetryDelay-10*time.Second {
				t.Errorf("waiting job %q, %d retries used, next try in %s", tasks[0].Type, tasks[0].Retried, wait)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the job is not waiting for another try")
		}
	}
	if archived, err := inspector.ListArchivedTasks(q); err != nil || len(archived) != 0 {
		t.Errorf("%d jobs archived (%v), want none", len(archived), err)
	}
	if info, err := inspector.GetQueueInfo(q); err != nil || info.Pending+info.Active != 0 {
		t.Errorf("queue %+v (%v)", info, err)
	}
	if isFailure(errors.New("boom")) != true || isFailure(nil) {
		t.Error("other errors must count as failures")
	}
}

func TestStartUpWorkComesBackForContextsThatWereNotReady(t *testing.T) {
	prev := startupRoundPause
	startupRoundPause = 20 * time.Millisecond
	t.Cleanup(func() { startupRoundPause = prev })
	reg := hostctxtest.Registry(t, &hostctx.Entry{ID: "a", Host: "a.example.test", DatabaseURL: "a"}, &hostctx.Entry{ID: "b", Host: "b.example.test", DatabaseURL: "b"},
		&hostctx.Entry{ID: "c", Host: "c.example.test", DatabaseURL: "c"})
	tries := map[string]int{}
	pools := hostctx.NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(_ context.Context, e *hostctx.Entry) (*database.DB, error) {
		tries[e.ID]++
		switch {
		case e.ID == "b" && tries["b"] < 3:
			return nil, hostctx.ErrUpgrading
		case e.ID == "c":
			return nil, errors.New("broken")
		}
		return &database.DB{}, nil
	})
	visits := map[string]int{}
	onceForEachContext(context.Background(), pools, func(_ context.Context, _ *database.DB, host string) { visits[host]++ })
	if fmt.Sprint(visits) != "map[a.example.test:1 b.example.test:1]" || tries["b"] != 3 || tries["c"] != 1 {
		t.Errorf("visits %v after tries %v; want a and b once, and no second try of the broken one", visits, tries)
	}

	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	never := hostctx.NewPoolCache(reg, &config.Config{}, 0, nil).WithOpener(func(context.Context, *hostctx.Entry) (*database.DB, error) { return nil, hostctx.ErrUpgrading })
	done := make(chan struct{})
	go func() {
		onceForEachContext(stopped, never, func(context.Context, *database.DB, string) {})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the start-up work does not end with its context")
	}
	onceForEachContext(context.Background(), nil, func(context.Context, *database.DB, string) { t.Error("a server without contexts") })
}

func TestAJobOnItsLastTryIsNotLostToAnUpgrade(t *testing.T) {
	mr, client, inspector := newMiniredisClient(t)
	const q = "last-try-test"
	var tries atomic.Int64
	srv := asynq.NewServer(asynq.RedisClientOpt{Addr: mr.Addr()}, asynq.Config{Concurrency: 1, Queues: map[string]int{q: 1}, LogLevel: asynq.FatalLevel,
		DelayedTaskCheckInterval: 50 * time.Millisecond, IsFailure: isFailure,
		RetryDelayFunc: func(int, error, *asynq.Task) time.Duration { return 10 * time.Millisecond }})
	if err := srv.Start(waitForUpgrade(client)(asynq.HandlerFunc(func(context.Context, *asynq.Task) error {
		if tries.Add(1) == 1 {
			return errors.New("the mail server is away")
		}
		return fmt.Errorf("resolve database: %w", hostctx.ErrUpgrading)
	}))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	if _, err := client.Enqueue(asynq.NewTask("mail", []byte(`{"host":"a"}`)), asynq.Queue(q), asynq.MaxRetry(1), asynq.Timeout(7*time.Minute)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		waiting, _ := inspector.ListScheduledTasks(q)
		if len(waiting) == 1 {
			c := waiting[0]
			if c.Type != "mail" || string(c.Payload) != `{"host":"a"}` || c.MaxRetry != 1 || c.Timeout != 7*time.Minute || time.Until(c.NextProcessAt) > upgradeRetryDelay {
				t.Errorf("the copy %+v", c)
			}
			break
		}
		if time.Now().After(deadline) {
			archived, _ := inspector.ListArchivedTasks(q)
			t.Fatalf("no copy is waiting after %d tries; %d jobs archived", tries.Load(), len(archived))
		}
	}
	if archived, err := inspector.ListArchivedTasks(q); err != nil || len(archived) != 0 {
		t.Errorf("%d jobs archived (%v), want none", len(archived), err)
	}
}
