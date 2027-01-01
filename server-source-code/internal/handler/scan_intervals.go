package handler

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

const scanIntervalLimit = 10 * time.Second

// An interval sent this shortly before a connection ended may not have been read, so the agent is told once more. A new
// connection looks further back, because a server that stops cannot note how its connections ended.
const (
	scanIntervalUnreadAtEnd   = 2 * time.Minute
	scanIntervalUnreadAtStart = 5 * time.Minute
)

// ScanIntervals has agents that scan on a schedule told the interval their policies give them, in the background and
// when it differs from the one they were last told.
type ScanIntervals struct {
	db       database.DBProvider
	registry *agentregistry.Registry
	queue    queue.TaskEnqueuer
}

// NewScanIntervals creates the sender; a nil registry sends nothing.
func NewScanIntervals(d database.DBProvider, r *agentregistry.Registry) *ScanIntervals {
	return &ScanIntervals{db: d, registry: r}
}

// WithQueue sets where the background passes go. Without one nothing is sent but by Apply.
func (s *ScanIntervals) WithQueue(q queue.TaskEnqueuer) *ScanIntervals {
	s.queue = q
	return s
}

// Changed queues a pass over the request's context after a change of policies, assignments, overrides or groups.
func (s *ScanIntervals) Changed(ctx context.Context) {
	s.enqueue(context.WithoutCancel(ctx), time.Now())
}

// Connected queues a pass for an agent that needs telling, once it has finished its startup work.
func (s *ScanIntervals) Connected(ctx context.Context, apiID string) {
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return
	}
	s.forgetUnread(ctx, d, apiID, scanIntervalUnreadAtStart)
	if rows, err := queue.ScanIntervalsToSend(ctx, d, &apiID); err == nil && len(rows) > 0 {
		s.enqueue(ctx, time.Now().Add(reconnectNudgeBaseDelay))
	}
}

// Disconnected notes that the agent may not have read what was just sent.
func (s *ScanIntervals) Disconnected(ctx context.Context, apiID string) {
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d != nil {
		s.forgetUnread(ctx, d, apiID, scanIntervalUnreadAtEnd)
	}
}

// Reinstalled holds the host's interval back until its agent starts with its new config, and then has it told.
func (s *ScanIntervals) Reinstalled(ctx context.Context, hostID string) {
	s.note(ctx, hostID, (*db.Queries).RecheckScanInterval)
}

// Started is called when an agent process starts.
func (s *ScanIntervals) Started(ctx context.Context, hostID string) {
	s.note(ctx, hostID, (*db.Queries).ScanIntervalAgentStarted)
}

func (s *ScanIntervals) note(ctx context.Context, hostID string, write func(*db.Queries, context.Context, string) error) {
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return
	}
	if err := write(d.Queries, ctx, hostID); err != nil {
		slog.Warn("compliance: the record of the agent's scan interval was not updated", "host_id", hostID, "error", err)
	}
}

// Apply tells one host's agent now, unless it was already told this interval; with resend it is told all the same. It returns
// applySent, applySending when another sender is telling it, applyQueued when it is offline, applyFailed, or applyNothing.
func (s *ScanIntervals) Apply(ctx context.Context, hostID, apiID string, resend bool) (string, error) {
	ctx, d, cancel := s.detached(ctx)
	defer cancel()
	if d == nil {
		return applyNothing, nil
	}
	if err := d.Queries.ForgetScanInterval(ctx, db.ForgetScanIntervalParams{HostID: hostID, Resend: resend}); err != nil {
		return applyFailed, err
	}
	rows, err := queue.ScanIntervalOfHost(ctx, d, apiID, resend)
	if err != nil {
		return applyFailed, err
	}
	if len(rows) == 0 {
		return applyNothing, nil
	}
	sent, err := queue.SendScanIntervals(ctx, d, s.registry, hostctx.TenantHostKey(ctx), rows)
	switch {
	case err != nil || sent.Failed > 0:
		return applyFailed, err
	case sent.Told > 0:
		return applySent, nil
	case sent.Busy > 0:
		s.enqueue(ctx, time.Now().Add(time.Minute))
		return applySending, nil
	}
	return applyQueued, nil
}

func (s *ScanIntervals) forgetUnread(ctx context.Context, d *database.DB, apiID string, within time.Duration) {
	err := errors.Join(d.Queries.StopScanIntervalSend(ctx, apiID),
		d.Queries.ForgetUnreadScanInterval(ctx, db.ForgetUnreadScanIntervalParams{ApiID: apiID, Seconds: within.Seconds()}))
	if err != nil {
		slog.Warn("compliance: the record of the agent's scan interval was not updated", "error", err)
	}
}

func (s *ScanIntervals) detached(ctx context.Context) (context.Context, *database.DB, context.CancelFunc) {
	if s == nil || s.registry == nil {
		return ctx, nil, func() {}
	}
	d := s.db.DB(ctx)
	ctx, cancel := context.WithTimeout(hostctx.WithDB(context.WithoutCancel(ctx), d), scanIntervalLimit)
	return ctx, d, cancel
}

func (s *ScanIntervals) enqueue(ctx context.Context, at time.Time) {
	if s == nil || s.queue == nil {
		return
	}
	if err := queue.EnqueueScanIntervals(ctx, s.queue, hostctx.TenantHostKey(ctx), at); err != nil {
		slog.Warn("compliance: scan intervals not queued; agents keep theirs until the next change or connect", "error", err)
	}
}
