package queue

import (
	"context"
	"encoding/json"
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
	JobID     string   `json:"job_id"`
	PolicyID  string   `json:"policy_id"`
	HostIDs   []string `json:"host_ids"`
	Chunk     int      `json:"chunk"`
	Chunks    int      `json:"chunks"`
	ActorID   string   `json:"actor_id,omitempty"`
	IPAddress string   `json:"ip_address,omitempty"`
	UserAgent string   `json:"user_agent,omitempty"`
	RequestID string   `json:"request_id,omitempty"`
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
		b, err := json.Marshal(part)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, asynq.NewTask(TypePendingApply, b, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(1)))
	}
	return tasks, nil
}

// PendingApplyHandler runs pending apply tasks in the context each names.
type PendingApplyHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	rdb       *redis.Client
	apply     PendingApplyFunc
	log       *slog.Logger
	resolve   func(ctx context.Context, host string, defaultDB *database.DB, poolCache *hostctx.PoolCache) (context.Context, *database.DB, error)
}

// NewPendingApplyHandler creates the handler; a nil apply drops every task.
func NewPendingApplyHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, apply PendingApplyFunc, log *slog.Logger) *PendingApplyHandler {
	if log == nil {
		log = slog.Default()
	}
	return &PendingApplyHandler{defaultDB: defaultDB, poolCache: poolCache, rdb: rdb, apply: apply, log: log, resolve: resolveDBForHost}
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
		return err
	}
	ctx = hostctx.WithDB(ctx, d)
	if h.rdb != nil {
		ctx = hostctx.WithRedis(ctx, h.rdb)
	}
	return h.apply(ctx, p)
}
