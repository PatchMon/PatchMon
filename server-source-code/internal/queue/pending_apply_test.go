package queue

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

func TestPendingApplyTasksRunInTheirContextWithItsRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	fallback := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	ctxRedis := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = fallback.Close(); _ = ctxRedis.Close() })
	ctxDB := &database.DB{}
	var got context.Context
	h := NewPendingApplyHandler(&database.DB{}, nil, fallback, nil, func(ctx context.Context, _ PendingApplyPayload) error {
		got = ctx
		return nil
	}, nil)
	h.resolve = func(ctx context.Context, host string, _ *database.DB, _ *hostctx.PoolCache) (context.Context, *database.DB, error) {
		return hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), ctxDB, nil
	}
	var asked []string
	h.redisFor = func(_ context.Context, host string) (*redis.Client, error) {
		asked = append(asked, host)
		if host == "b.example.com" {
			return ctxRedis, nil
		}
		return nil, errors.New("no such context")
	}
	run := func(host string) {
		t.Helper()
		b, _ := json.Marshal(PendingApplyPayload{Host: host, HostIDs: []string{"h"}})
		if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePendingApply, b)); err != nil {
			t.Fatal(err)
		}
	}
	run("b.example.com")
	if hostctx.DBFromContext(got) != ctxDB || hostctx.RedisFromContext(got) != ctxRedis || hostctx.TenantKey(got, "k") != "t:b.example.com:k" {
		t.Errorf("the task's context: db %v, redis is the context's %v, key %q", hostctx.DBFromContext(got) == ctxDB, hostctx.RedisFromContext(got) == ctxRedis, hostctx.TenantKey(got, "k"))
	}
	run("c.example.com")
	if hostctx.RedisFromContext(got) != fallback {
		t.Error("a context whose Redis cannot be resolved falls back to the default client")
	}
	run("")
	if hostctx.RedisFromContext(got) != fallback || len(asked) != 2 {
		t.Errorf("a task without a context uses the default client without asking: %v", asked)
	}
}

func TestAPendingApplyTaskThatWillNotRunAgainClearsItsMarks(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	h := NewPendingApplyHandler(&database.DB{}, nil, rdb, nil, func(context.Context, PendingApplyPayload) error {
		return asynq.SkipRetry
	}, nil)
	h.resolve = func(ctx context.Context, host string, _ *database.DB, _ *hostctx.PoolCache) (context.Context, *database.DB, error) {
		return hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), &database.DB{}, nil
	}
	for _, id := range []string{"a", "b"} {
		_ = mr.Set(PendingApplyMarkKey("c.example", id), "1")
	}
	_ = mr.Set(PendingApplyMarkKey("other.example", "a"), "1")
	b, _ := json.Marshal(PendingApplyPayload{Host: "c.example", HostIDs: []string{"a", "b"}})
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePendingApply, b)); !errors.Is(err, asynq.SkipRetry) {
		t.Fatalf("err %v", err)
	}
	if mr.Exists(PendingApplyMarkKey("c.example", "a")) || mr.Exists(PendingApplyMarkKey("c.example", "b")) {
		t.Error("a task that will not run again clears its chunk's marks")
	}
	if !mr.Exists(PendingApplyMarkKey("other.example", "a")) {
		t.Error("another context's marks are left alone")
	}
}

func TestAFailedPendingApplyTaskClearsMarksInTheServerRedis(t *testing.T) {
	server := miniredis.RunT(t)
	other := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: server.Addr()})
	ctxRedis := redis.NewClient(&redis.Options{Addr: other.Addr()})
	t.Cleanup(func() { _ = rdb.Close(); _ = ctxRedis.Close() })
	h := NewPendingApplyHandler(&database.DB{}, nil, rdb, nil, func(context.Context, PendingApplyPayload) error {
		return asynq.SkipRetry
	}, nil)
	h.resolve = func(ctx context.Context, host string, _ *database.DB, _ *hostctx.PoolCache) (context.Context, *database.DB, error) {
		return hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), &database.DB{}, nil
	}
	h.redisFor = func(context.Context, string) (*redis.Client, error) { return ctxRedis, nil }
	_ = server.Set(PendingApplyMarkKey("c.example", "a"), "1")
	b, _ := json.Marshal(PendingApplyPayload{Host: "c.example", HostIDs: []string{"a"}})
	_ = h.ProcessTask(context.Background(), asynq.NewTask(TypePendingApply, b))
	if server.Exists(PendingApplyMarkKey("c.example", "a")) {
		t.Error("the mark in the server's Redis is cleared")
	}
}
