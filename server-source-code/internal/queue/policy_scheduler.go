package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

// The minute tick (TypePolicyScheduler, empty payload) queues one TypePolicySchedulerContext task per
// context, each with its own timeout; they share the critical worker pool. TypePolicyHostCheck is the report hook.
const (
	TypePolicyScheduler        = "policy-scheduler"
	TypePolicySchedulerContext = "policy-scheduler-context"
	TypePolicyHostCheck        = "policy-host-check"
	QueuePolicyScheduler       = "policy-scheduler"
	QueuePolicyHostCheck       = "policy-host-check"

	policySweepTimeout     = 50 * time.Second
	policySweepUnique      = 55 * time.Second
	policyHostCheckTimeout = 30 * time.Second
)

// PolicySchedulerPayload names the context, and for TypePolicyHostCheck the host, to evaluate.
type PolicySchedulerPayload struct {
	Host   string `json:"host,omitempty"`
	HostID string `json:"host_id,omitempty"`
}

// PolicySweepFunc runs the policy scheduler for one context; ctx carries that context and d is its database.
type PolicySweepFunc func(ctx context.Context, d *database.DB, contextHost, onlyHost string) error

// TaskEnqueuer queues tasks; *asynq.Client satisfies it.
type TaskEnqueuer interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// NewPolicySchedulerContextTask sweeps one context; a second copy queued within the minute is dropped.
func NewPolicySchedulerContextTask(contextHost string) (*asynq.Task, error) {
	b, err := json.Marshal(PolicySchedulerPayload{Host: contextHost})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePolicySchedulerContext, b, asynq.Queue(QueuePolicyScheduler), asynq.MaxRetry(0),
		asynq.Unique(policySweepUnique), asynq.Timeout(policySweepTimeout), asynq.Retention(time.Hour)), nil
}

// NewPolicySchedulerHostTask checks one host's on-available trigger, coalescing reports a minute apart.
func NewPolicySchedulerHostTask(contextHost, hostID string) (*asynq.Task, error) {
	b, err := json.Marshal(PolicySchedulerPayload{Host: contextHost, HostID: hostID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePolicyHostCheck, b, asynq.Queue(QueuePolicyHostCheck), asynq.MaxRetry(1),
		asynq.Unique(time.Minute), asynq.Timeout(policyHostCheckTimeout), asynq.Retention(time.Hour)), nil
}

// PolicySchedulerHandler handles the three policy scheduler task types.
type PolicySchedulerHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	queue     TaskEnqueuer
	sweep     PolicySweepFunc
	log       *slog.Logger
}

// NewPolicySchedulerHandler creates the handler; a nil sweep makes every task a no-op.
func NewPolicySchedulerHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, q TaskEnqueuer, sweep PolicySweepFunc, log *slog.Logger) *PolicySchedulerHandler {
	if log == nil {
		log = slog.Default()
	}
	return &PolicySchedulerHandler{defaultDB: defaultDB, poolCache: poolCache, queue: q, sweep: sweep, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *PolicySchedulerHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.sweep == nil {
		return nil
	}
	if t.Type() == TypePolicyScheduler {
		return h.fanOut(ctx)
	}
	var p PolicySchedulerPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("policy scheduler payload: %v: %w", err, asynq.SkipRetry)
	}
	timeout := policySweepTimeout
	only := ""
	if t.Type() == TypePolicyHostCheck {
		if p.HostID == "" {
			return fmt.Errorf("policy host check without a host: %w", asynq.SkipRetry)
		}
		timeout, only = policyHostCheckTimeout, p.HostID
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	return h.sweep(hostctx.WithDB(ctx, d), d, p.Host, only)
}

func (h *PolicySchedulerHandler) fanOut(ctx context.Context) error {
	if h.queue == nil {
		return fmt.Errorf("policy scheduler has no queue to fan out to: %w", asynq.SkipRetry)
	}
	hosts := []string{""}
	if h.poolCache != nil {
		hosts = append(hosts, h.poolCache.ListHosts()...)
	}
	for _, host := range hosts {
		task, err := NewPolicySchedulerContextTask(host)
		if err != nil {
			return err
		}
		if _, err := h.queue.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
			h.log.Warn("policy scheduler: could not queue a context sweep", "context", host, "error", err)
		}
	}
	return nil
}
