package handler

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/hibiken/asynq"
)

// An agent's next scan comes one interval after it is told, so many agents are told over a window, which keeps their
// scans apart. A few are told at once.
const (
	scanIntervalsAtOnce    = 10
	scanIntervalPerAgent   = 6 * time.Second
	scanIntervalMaxWindow  = time.Hour
	scanIntervalMaxSending = 10 * time.Second
)

// ScanIntervals tells agents that scan on a schedule the interval their policies give them, when it differs from the
// one they were last told.
type ScanIntervals struct {
	db       database.DBProvider
	registry *agentregistry.Registry
	queue    VulnScanEnqueuer
}

// NewScanIntervals creates the sender; a nil registry sends nothing.
func NewScanIntervals(d database.DBProvider, r *agentregistry.Registry) *ScanIntervals {
	return &ScanIntervals{db: d, registry: r}
}

// WithQueue spreads what is sent to many agents; without a queue everything is sent at once.
func (s *ScanIntervals) WithQueue(q VulnScanEnqueuer) *ScanIntervals {
	s.queue = q
	return s
}

func spreadDelay(apiID string, window time.Duration) time.Duration {
	h := fnv.New64a()
	_, _ = h.Write([]byte("scan-interval:" + apiID))
	return time.Duration(h.Sum64() % uint64(window))
}

// Send tells every connected agent of the request's context whose interval has changed.
func (s *ScanIntervals) Send(ctx context.Context) {
	if s == nil || s.registry == nil {
		return
	}
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return
	}
	rows, err := queue.ScanIntervalsToSend(ctx, d, nil)
	if err != nil {
		slog.Warn("compliance: scan intervals not read; agents keep theirs", "error", err)
		return
	}
	connected := rows[:0]
	for _, h := range rows {
		if s.registry.IsConnected(h.ApiID) {
			connected = append(connected, h)
		}
	}
	scope := hostctx.TenantHostKey(ctx)
	if s.queue == nil || len(connected) <= scanIntervalsAtOnce {
		if _, err := queue.SendScanIntervals(ctx, d, s.registry, scope, connected); err != nil {
			slog.Warn("compliance: sent scan intervals not recorded", "error", err)
		}
		return
	}
	window := min(time.Duration(len(connected))*scanIntervalPerAgent, scanIntervalMaxWindow)
	for _, h := range connected {
		if err := s.enqueue(ctx, h.ApiID, scope, spreadDelay(h.ApiID, window)); err != nil {
			slog.Warn("compliance: scan intervals not queued; the agents get them when they next connect", "error", err)
			return
		}
	}
}

// Reconnected tells one agent after it connects, if it needs telling. All agents reconnect together after a server
// restart, so each waits its own time.
func (s *ScanIntervals) Reconnected(ctx context.Context, apiID string) {
	if s == nil || s.registry == nil {
		return
	}
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return
	}
	rows, err := queue.ScanIntervalsToSend(ctx, d, &apiID)
	if err != nil || len(rows) == 0 {
		return
	}
	scope := hostctx.TenantHostKey(ctx)
	if s.queue != nil {
		if err := s.enqueue(ctx, apiID, scope, reconnectNudgeBaseDelay+spreadDelay(apiID, agentUpdateJitterWindow)); err == nil {
			return
		}
	}
	if _, err := queue.SendScanIntervals(ctx, d, s.registry, scope, rows); err != nil {
		slog.Warn("compliance: sent scan interval not recorded", "error", err)
	}
}

// Apply tells one host's agent now, also when it was only assumed to have the interval. It returns applySent,
// applyQueued when the agent is told as it next connects, or applyNothing.
func (s *ScanIntervals) Apply(ctx context.Context, hostID, apiID string) (string, error) {
	if s == nil || s.registry == nil {
		return applyNothing, nil
	}
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return applyNothing, nil
	}
	if err := d.Queries.ForgetUntoldScanInterval(ctx, hostID); err != nil {
		return applyNothing, err
	}
	rows, err := queue.ScanIntervalsToSend(ctx, d, &apiID)
	if err != nil || len(rows) == 0 {
		return applyNothing, err
	}
	n, err := queue.SendScanIntervals(ctx, d, s.registry, hostctx.TenantHostKey(ctx), rows)
	if err != nil || n > 0 {
		return applySent, err
	}
	return applyQueued, nil
}

func (s *ScanIntervals) detached(ctx context.Context) (context.Context, *database.DB, context.CancelFunc) {
	d := s.db.DB(ctx)
	ctx, cancel := context.WithTimeout(hostctx.WithDB(context.WithoutCancel(ctx), d), scanIntervalMaxSending)
	return ctx, d, cancel
}

func (s *ScanIntervals) enqueue(ctx context.Context, apiID, scope string, delay time.Duration) error {
	task, err := queue.NewScanIntervalTask(apiID, scope, delay)
	if err != nil {
		return err
	}
	if _, err := s.queue.EnqueueContext(ctx, task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		return err
	}
	return nil
}
