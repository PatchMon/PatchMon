package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// TypePendingApply applies a chunk of a policy's bulk Apply of pending integration config.
const TypePendingApply = "pending-config-apply"

// PendingApplyChunk is how many hosts one pending apply task covers.
const PendingApplyChunk = 500

// PendingApplyPayload is one chunk of a bulk Apply, in the context named by Host.
type PendingApplyPayload struct {
	Host      string   `json:"host"`
	ContextID string   `json:"context_id,omitempty"`
	JobID     string   `json:"job_id"`
	PolicyID  string   `json:"policy_id"`
	HostIDs   []string `json:"host_ids"`
	Chunk     int      `json:"chunk"`
	Chunks    int      `json:"chunks"`
	ActorID   string   `json:"actor_id,omitempty"`
	IPAddress string   `json:"ip_address,omitempty"`
	UserAgent string   `json:"user_agent,omitempty"`
	RequestID string   `json:"request_id,omitempty"`
	// Waits counts how often the chunk waited for a free turn in its context.
	Waits int `json:"waits,omitempty"`
}

// PendingApplyMarkKey marks a host as waiting in a queued pending apply task of its context.
func PendingApplyMarkKey(contextHost, hostID string) string {
	return "pending-apply:" + contextHost + ":" + hostID
}

// NewPendingApplyTask builds the task for one chunk.
func NewPendingApplyTask(p PendingApplyPayload) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePendingApply, b, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(1)), nil
}

// PendingApplyFunc applies one chunk; ctx carries the chunk's context and its database.
type PendingApplyFunc func(ctx context.Context, p PendingApplyPayload) error

// NewPendingApplyTasks splits a bulk Apply into tasks of PendingApplyChunk hosts.
func NewPendingApplyTasks(p PendingApplyPayload) ([]*asynq.Task, error) {
	chunks := slices.Collect(slices.Chunk(p.HostIDs, PendingApplyChunk))
	var tasks []*asynq.Task
	for i, chunk := range chunks {
		part := p
		part.HostIDs, part.Chunk, part.Chunks = chunk, i+1, len(chunks)
		t, err := NewPendingApplyTask(part)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, nil
}

// PendingApplyHandler runs pending apply tasks in the context each names.
type PendingApplyHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	rdb       *redis.Client
	redisFor  func(ctx context.Context, host string) (*redis.Client, error)
	apply     PendingApplyFunc
	log       *slog.Logger
	resolve   func(ctx context.Context, host string, defaultDB *database.DB, poolCache *hostctx.PoolCache) (context.Context, *database.DB, error)
}

// NewPendingApplyHandler creates the handler; a nil apply drops every task. Each task's Redis comes from
// redisCache for its context, falling back to rdb.
func NewPendingApplyHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, redisCache *hostctx.RedisCache, apply PendingApplyFunc, log *slog.Logger) *PendingApplyHandler {
	if log == nil {
		log = slog.Default()
	}
	h := &PendingApplyHandler{defaultDB: defaultDB, poolCache: poolCache, rdb: rdb, apply: apply, log: log, resolve: resolveDBForHost}
	if redisCache != nil {
		h.redisFor = redisCache.GetOrCreate
	}
	return h
}

// ProcessTask implements asynq.Handler.
func (h *PendingApplyHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.apply == nil {
		return nil
	}
	var p PendingApplyPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("pending apply payload: %v: %w", err, asynq.SkipRetry)
	}
	ctx, d, err := h.resolve(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		h.releaseMarksIfFinal(ctx, p, err)
		return err
	}
	if movedContext(ctx, p.ContextID) {
		h.log.Warn("pending apply: dropped, its hostname belongs to another context now", "job_id", p.JobID, "context_id", p.ContextID)
		h.releaseMarksIfFinal(ctx, p, asynq.SkipRetry)
		return nil
	}
	ctx = hostctx.WithDB(ctx, d)
	rdb := h.rdb
	if h.redisFor != nil && p.Host != "" {
		if c, err := h.redisFor(ctx, p.Host); err == nil && c != nil {
			rdb = c
		}
	}
	if rdb != nil {
		ctx = hostctx.WithRedis(ctx, rdb)
	}
	if err := h.apply(ctx, p); err != nil {
		h.releaseMarksIfFinal(ctx, p, err)
		return err
	}
	return nil
}

// releaseMarksIfFinal clears the chunk's queued marks when asynq will not run the task again.
func (h *PendingApplyHandler) releaseMarksIfFinal(ctx context.Context, p PendingApplyPayload, err error) {
	retried, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	if !errors.Is(err, asynq.SkipRetry) && retried < maxRetry {
		return
	}
	rdb := h.rdb
	if rdb == nil {
		rdb = hostctx.RedisFromContext(ctx)
	}
	if rdb == nil || len(p.HostIDs) == 0 {
		return
	}
	keys := make([]string, len(p.HostIDs))
	for i, id := range p.HostIDs {
		keys[i] = PendingApplyMarkKey(p.Host, id)
	}
	if derr := rdb.Del(context.WithoutCancel(ctx), keys...).Err(); derr != nil {
		h.log.Warn("pending apply: could not clear the marks of a failed task", "hosts", len(keys), "error", derr)
	}
}
