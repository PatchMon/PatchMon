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

func TestPendingApplyTasksRunInTheirContextWithItsRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctxDB := &database.DB{}
	var got context.Context
	h := NewPendingApplyHandler(&database.DB{}, nil, rdb, func(ctx context.Context, _ PendingApplyPayload) error {
		got = ctx
		return nil
	}, nil)
	h.resolve = func(ctx context.Context, host string, _ *database.DB, _ *hostctx.PoolCache) (context.Context, *database.DB, error) {
		return hostctx.WithEntry(ctx, &hostctx.Entry{Host: host}), ctxDB, nil
	}
	b, _ := json.Marshal(PendingApplyPayload{Host: "b.example.com", HostIDs: []string{"h"}})
	if err := h.ProcessTask(context.Background(), asynq.NewTask(TypePendingApply, b)); err != nil {
		t.Fatal(err)
	}
	if hostctx.DBFromContext(got) != ctxDB || hostctx.RedisFromContext(got) != rdb || hostctx.TenantKey(got, "k") != "t:b.example.com:k" {
		t.Errorf("the task's context: db %v, redis %v, key %q", hostctx.DBFromContext(got) == ctxDB, hostctx.RedisFromContext(got) == rdb, hostctx.TenantKey(got, "k"))
	}
}
