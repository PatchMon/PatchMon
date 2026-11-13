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

// CoordinationLoopsTaskID is one pending recompute per context.
func CoordinationLoopsTaskID(host string) string {
	return "coordination-loops:" + host
}

// NewCoordinationLoopsTask creates the debounced recompute for one context.
func NewCoordinationLoopsTask(p CoordinationLoopsPayload) (*asynq.Task, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeCoordinationLoops, b, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(3),
		asynq.TaskID(CoordinationLoopsTaskID(p.Host)), asynq.ProcessIn(CoordinationLoopsDebounce)), nil
}

// CoordinationLoopsHandler runs the recompute in the context each task names.
type CoordinationLoopsHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewCoordinationLoopsHandler creates the handler.
func NewCoordinationLoopsHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *CoordinationLoopsHandler {
	if log == nil {
		log = slog.Default()
	}
	return &CoordinationLoopsHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

const auditEventCoordinationLoopDetected = "coordination_loop_detected"

// ProcessTask implements asynq.Handler.
func (h *CoordinationLoopsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p CoordinationLoopsPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("coordination loops payload: %v: %w", err, asynq.SkipRetry)
	}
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
