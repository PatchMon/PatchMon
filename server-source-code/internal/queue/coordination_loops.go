package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// TypeCoordinationLoops recomputes a context's coordination loop warnings.
const TypeCoordinationLoops = "coordination-loops"

// CoordinationLoopsDebounce is how long a recompute waits, so a burst of writes runs it once.
const CoordinationLoopsDebounce = 10 * time.Second

// CoordinationLoopsPayload names the context and who made the change that asked for the recompute.
type CoordinationLoopsPayload struct {
	Host    string `json:"host"`
	ActorID string `json:"actor_id,omitempty"`
}

// CoordinationLoopsDirtyTTL bounds how long a dirty mark can stand with no task behind it.
const CoordinationLoopsDirtyTTL = 10 * time.Minute

// CoordinationLoopsDirtyKey marks a context whose loop warnings need a recompute; whoever sets it queues the task.
func CoordinationLoopsDirtyKey(host string) string {
	return "coordination-loops:dirty:" + host
}

// NewCoordinationLoopsTask creates the debounced recompute for one context.
func NewCoordinationLoopsTask(p CoordinationLoopsPayload) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeCoordinationLoops, b, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(3),
		asynq.ProcessIn(CoordinationLoopsDebounce)), nil
}

// MarkCoordinationLoopsDirty sets the context's dirty mark and reports whether it was clear, in which case
// the caller queues the task. Without Redis every caller queues one.
func MarkCoordinationLoopsDirty(ctx context.Context, rdb *redis.Client, host string) (bool, error) {
	if rdb == nil {
		return true, nil
	}
	return rdb.SetNX(ctx, CoordinationLoopsDirtyKey(host), "1", CoordinationLoopsDirtyTTL).Result()
}

// ClearCoordinationLoopsDirty drops the mark, so a change from now on queues a new task.
func ClearCoordinationLoopsDirty(ctx context.Context, rdb *redis.Client, host string) error {
	if rdb == nil {
		return nil
	}
	return rdb.Del(ctx, CoordinationLoopsDirtyKey(host)).Err()
}

// CoordinationLoopsHandler runs the recompute in the context each task names.
type CoordinationLoopsHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	rdb       *redis.Client
	redisFor  func(ctx context.Context, host string) (*redis.Client, error)
	log       *slog.Logger
}

// NewCoordinationLoopsHandler creates the handler; each task's Redis comes from redisCache, else rdb.
func NewCoordinationLoopsHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, redisCache *hostctx.RedisCache, log *slog.Logger) *CoordinationLoopsHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &CoordinationLoopsHandler{defaultDB: defaultDB, poolCache: poolCache, rdb: rdb, log: log}
	if redisCache != nil {
		h.redisFor = redisCache.GetOrCreate
	}
	return h
}

const auditEventCoordinationLoopDetected = "coordination_loop_detected"

// coordinationLoopsStarted runs once a check has cleared its mark; tests use it to change things mid-check.
var coordinationLoopsStarted = func() {}

// ProcessTask implements asynq.Handler.
func (h *CoordinationLoopsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p CoordinationLoopsPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("coordination loops payload: %v: %w", err, asynq.SkipRetry)
	}
	rdb := h.rdb
	if h.redisFor != nil && p.Host != "" {
		if c, err := h.redisFor(ctx, p.Host); err == nil && c != nil {
			rdb = c
		}
	}
	if err := ClearCoordinationLoopsDirty(ctx, rdb, p.Host); err != nil {
		h.log.Warn("coordination: could not clear the loop check mark", "error", err)
	}
	coordinationLoopsStarted()
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	resolver := &hostctx.DBResolver{Default: d}
	change, err := store.NewCoordinationStore(resolver).RecomputeLoopWarnings(ctx)
	if err != nil {
		return err
	}
	if len(change.Rules) == 0 {
		return nil
	}
	hosts := change.Hosts
	if len(hosts) > 50 {
		hosts = hosts[:50]
	}
	if err := store.NewAuditLogsStore(resolver).Record(ctx, store.AuditEntry{Event: auditEventCoordinationLoopDetected, ActorUserID: p.ActorID, Success: true,
		Metadata: map[string]any{"rules": change.Rules, "host_ids": hosts, "hosts": len(change.Hosts)}}); err != nil {
		h.log.Warn("coordination: loop audit write failed", "error", err)
	}
	return nil
}
