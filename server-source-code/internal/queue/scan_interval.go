package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

// TypeScanIntervals tells one context's agents the compliance scan interval their policies give them, where it differs
// from the one they have. A pass tells a share of them and queues the next pass for a minute later.
const TypeScanIntervals = "compliance_scan_intervals"

// An agent's next scan comes one interval after it is told. Up to scanIntervalsPerMinute agents are told at once; more
// are spread so that about that many are told in a minute, or each within an hour when there are very many.
const (
	scanIntervalsPerMinute   = 10
	scanIntervalBatch        = 50
	scanIntervalSenders      = 8
	scanIntervalSendTimeout  = 2 * time.Second
	scanIntervalLease        = "compliance-scan-intervals"
	scanIntervalLeaseSeconds = 300
)

type scanIntervalsPayload struct {
	Host string `json:"host,omitempty"`
}

// EnqueueScanIntervals queues a pass for contextHost at the minute of at. A pass already waiting for that minute is
// enough; one that may be running has perhaps read the intervals already, so the next minute gets a pass as well.
func EnqueueScanIntervals(ctx context.Context, q TaskEnqueuer, contextHost string, at time.Time) error {
	payload, err := json.Marshal(scanIntervalsPayload{Host: contextHost})
	if err != nil {
		return err
	}
	for try := range 2 {
		when := at.Add(time.Duration(try) * time.Minute)
		_, err = q.EnqueueContext(ctx, asynq.NewTask(TypeScanIntervals, payload), asynq.Queue(QueueContextWork), asynq.MaxRetry(3),
			asynq.ProcessAt(when), asynq.TaskID(fmt.Sprintf("%s:%s:%d", TypeScanIntervals, contextHost, when.Unix()/60)))
		if !errors.Is(err, asynq.ErrTaskIDConflict) {
			return err
		}
	}
	return nil
}

// ScanIntervalsHandler processes TypeScanIntervals.
type ScanIntervalsHandler struct {
	registry  *agentregistry.Registry
	db        *database.DB
	poolCache *hostctx.PoolCache
	queue     TaskEnqueuer
}

// NewScanIntervalsHandler creates the handler; q queues the following passes.
func NewScanIntervalsHandler(registry *agentregistry.Registry, d *database.DB, poolCache *hostctx.PoolCache, q TaskEnqueuer) *ScanIntervalsHandler {
	return &ScanIntervalsHandler{registry: registry, db: d, poolCache: poolCache, queue: q}
}

// ProcessTask implements asynq.Handler.
func (h *ScanIntervalsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p scanIntervalsPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil || d == nil {
		return err
	}
	now := time.Now()
	left, err := ScanIntervalsPass(ctx, d, h.registry, p.Host, now)
	if err != nil {
		return err
	}
	if left && h.queue != nil {
		return EnqueueScanIntervals(ctx, h.queue, p.Host, now.Add(time.Minute))
	}
	return nil
}

// ScanIntervalsPass tells the agents whose turn it is and reports whether another pass is needed. Only one pass of a
// context runs at a time, on whichever server.
func ScanIntervalsPass(ctx context.Context, d *database.DB, reg *agentregistry.Registry, contextHost string, now time.Time) (bool, error) {
	holder := uuid.NewString()
	_, err := d.Queries.ClaimPolicySchedulerLease(ctx, db.ClaimPolicySchedulerLeaseParams{Name: scanIntervalLease, Holder: holder, TtlSeconds: scanIntervalLeaseSeconds})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	defer func() {
		_ = d.Queries.ReleasePolicySchedulerLease(context.WithoutCancel(ctx), db.ReleasePolicySchedulerLeaseParams{Name: scanIntervalLease, Holder: holder})
	}()
	rows, err := ScanIntervalsToSend(ctx, d, nil)
	if err != nil {
		return false, err
	}
	connected := rows[:0]
	for _, h := range rows {
		if agentInTaskScope(reg, h.ApiID, contextHost) {
			connected = append(connected, h)
		}
	}
	turn := scanIntervalTurn(connected, now)
	left := len(connected) - len(turn)
	for len(turn) > 0 {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		n := min(scanIntervalBatch, len(turn))
		if _, err := SendScanIntervals(ctx, d, reg, contextHost, turn[:n]); err != nil {
			return true, err
		}
		turn = turn[n:]
	}
	return left > 0, nil
}

// scanIntervalSpreads are the numbers of minutes agents are spread over. Each divides 60, so an agent is told at the
// latest in its own minute of the hour, also when the spread gets smaller on the way.
var scanIntervalSpreads = []int{2, 3, 4, 5, 6, 10, 12, 15, 20, 30, 60}

// scanIntervalTurn picks the agents to tell in the minute of now.
func scanIntervalTurn(rows []db.ListScanIntervalsToSendRow, now time.Time) []db.ListScanIntervalsToSendRow {
	if len(rows) <= scanIntervalsPerMinute {
		return append([]db.ListScanIntervalsToSendRow(nil), rows...)
	}
	spread := uint64(60)
	for _, m := range scanIntervalSpreads {
		if m*scanIntervalsPerMinute >= len(rows) {
			spread = uint64(m)
			break
		}
	}
	var turn []db.ListScanIntervalsToSendRow
	for _, r := range rows {
		f := fnv.New64a()
		_, _ = f.Write([]byte(r.ApiID))
		if f.Sum64()%60%spread == uint64(now.Unix()/60)%spread {
			turn = append(turn, r)
		}
	}
	return turn
}

// ScanIntervalsToSend lists the hosts whose agent has another interval than their policies give; apiID limits it to one.
func ScanIntervalsToSend(ctx context.Context, d *database.DB, apiID *string) ([]db.ListScanIntervalsToSendRow, error) {
	return d.Queries.ListScanIntervalsToSend(ctx, db.ListScanIntervalsToSendParams{ApiID: apiID, Fallback: policy.DefaultScanIntervalMinutes})
}

// ScanIntervalOfHost is ScanIntervalsToSend for one host; held includes an interval held back until the agent starts.
func ScanIntervalOfHost(ctx context.Context, d *database.DB, apiID string, held bool) ([]db.ListScanIntervalsToSendRow, error) {
	return d.Queries.ListScanIntervalsToSend(ctx, db.ListScanIntervalsToSendParams{ApiID: &apiID, Fallback: policy.DefaultScanIntervalMinutes, Held: held})
}

// ScanIntervalsSent counts what SendScanIntervals did. Busy are the agents another sender is telling; agents that are not
// connected are not counted.
type ScanIntervalsSent struct{ Told, Failed, Busy int }

// SendScanIntervals tells the agents of rows. An agent restarts its scan timer on every message, so each host is marked
// as being told first, and counts as told only once its message has gone.
func SendScanIntervals(ctx context.Context, d *database.DB, reg *agentregistry.Registry, contextHost string, rows []db.ListScanIntervalsToSendRow) (ScanIntervalsSent, error) {
	var out ScanIntervalsSent
	if len(rows) == 0 {
		return out, nil
	}
	var take db.TakeScanIntervalsParams
	byID := make(map[string]db.ListScanIntervalsToSendRow, len(rows))
	for _, h := range rows {
		take.HostIds, take.Minutes = append(take.HostIds, h.ID), append(take.Minutes, h.Minutes)
		byID[h.ID] = h
	}
	taken, err := d.Queries.TakeScanIntervals(ctx, take)
	if err != nil {
		return out, err
	}
	out.Busy = len(rows) - len(taken)
	var mu sync.Mutex
	var told db.ConfirmScanIntervalsParams
	var release []string
	var g errgroup.Group
	g.SetLimit(scanIntervalSenders)
	for _, id := range taken {
		g.Go(func() error {
			h := byID[id]
			err := sendConfirmedInTaskScope(ctx, reg, h.ApiID, contextHost, map[string]any{"type": "settings_update", "compliance_scan_interval": h.Minutes}, scanIntervalSendTimeout)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				told.HostIds, told.Minutes = append(told.HostIds, id), append(told.Minutes, h.Minutes)
				return nil
			case !errors.Is(err, agentregistry.ErrNotConnected):
				slog.Warn("compliance: scan interval not sent", logref.AgentKey, logref.Agent(h.ApiID), "error", err)
				out.Failed++
			}
			release = append(release, id)
			return nil
		})
	}
	_ = g.Wait()
	ctx = context.WithoutCancel(ctx)
	if len(told.HostIds) > 0 {
		if err := d.Queries.ConfirmScanIntervals(ctx, told); err != nil {
			return out, err
		}
		out.Told = len(told.HostIds)
	}
	if len(release) > 0 {
		return out, d.Queries.ReleaseScanIntervals(ctx, release)
	}
	return out, nil
}

func sendConfirmedInTaskScope(ctx context.Context, reg *agentregistry.Registry, apiID, contextHost string, v any, timeout time.Duration) error {
	scope, enforce, ok := taskAgentScope(reg, apiID, contextHost)
	if !ok {
		return agentregistry.ErrNotConnected
	}
	if !enforce {
		scope = reg.Get(apiID).Scope
	}
	return reg.SendJSONConfirmed(ctx, apiID, scope, v, timeout)
}
