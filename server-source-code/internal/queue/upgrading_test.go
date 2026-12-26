package queue

import (
	"context"
	"errors"
	"fmt"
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
	if err := srv.Start(skipUpgrading(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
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
