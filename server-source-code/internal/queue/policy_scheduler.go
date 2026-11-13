package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

// Policy scheduler task: an empty payload sweeps every context; Host runs one context; HostID checks
// only that host's on-available trigger (the report hook).
const (
	TypePolicyScheduler  = "policy-scheduler"
	QueuePolicyScheduler = "policy-scheduler"
)

// PolicySchedulerPayload names the context, and optionally one host, to evaluate.
type PolicySchedulerPayload struct {
	Host   string `json:"host,omitempty"`
	HostID string `json:"host_id,omitempty"`
}

// PolicySweepFunc runs the policy scheduler for one context; ctx carries that context and d is its database.
type PolicySweepFunc func(ctx context.Context, d *database.DB, contextHost, onlyHost string) error

// NewPolicySchedulerHostTask checks one host's on-available trigger, coalescing reports a minute apart.
func NewPolicySchedulerHostTask(contextHost, hostID string) (*asynq.Task, error) {
	b, err := json.Marshal(PolicySchedulerPayload{Host: contextHost, HostID: hostID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePolicyScheduler, b, asynq.Queue(QueuePolicyScheduler), asynq.MaxRetry(1),
		asynq.Unique(time.Minute), asynq.Retention(time.Hour)), nil
}

// PolicySchedulerHandler handles TypePolicyScheduler.
type PolicySchedulerHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	sweep     PolicySweepFunc
	log       *slog.Logger
}

// NewPolicySchedulerHandler creates the handler; a nil sweep makes every task a no-op.
func NewPolicySchedulerHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, sweep PolicySweepFunc, log *slog.Logger) *PolicySchedulerHandler {
	if log == nil {
		log = slog.Default()
	}
	return &PolicySchedulerHandler{defaultDB: defaultDB, poolCache: poolCache, sweep: sweep, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *PolicySchedulerHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.sweep == nil {
		return nil
	}
	if len(t.Payload()) > 0 {
		var p PolicySchedulerPayload
		if err := json.Unmarshal(t.Payload(), &p); err != nil {
			return fmt.Errorf("policy scheduler payload: %v: %w", err, asynq.SkipRetry)
		}
		ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.sweep(hostctx.WithDB(ctx, d), d, p.Host, p.HostID)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.sweep(hostctx.WithDB(ctx, d), d, host, ""); err != nil {
			h.log.Warn("policy scheduler sweep failed", "context", host, "error", err)
		}
	})
	return nil
}
