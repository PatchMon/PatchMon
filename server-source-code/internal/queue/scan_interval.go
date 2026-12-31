package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/hibiken/asynq"
)

// TypeScanInterval tells one agent the compliance scan interval its policies give it.
const TypeScanInterval = "compliance_scan_interval"

// ScanIntervalPayload names the agent and its context.
type ScanIntervalPayload struct {
	ApiID string `json:"api_id"`
	Host  string `json:"host,omitempty"`
}

// NewScanIntervalTask sends after delay. While one waits for an agent, another is refused as a duplicate, since the
// task reads the interval only when it runs.
func NewScanIntervalTask(apiID, host string, delay time.Duration) (*asynq.Task, error) {
	payload, err := json.Marshal(ScanIntervalPayload{ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeScanInterval, payload, asynq.Queue(QueueContextWork), asynq.MaxRetry(2),
		asynq.Unique(delay+10*time.Minute), asynq.ProcessIn(delay)), nil
}

// ScanIntervalHandler processes TypeScanInterval.
type ScanIntervalHandler struct {
	registry  *agentregistry.Registry
	db        *database.DB
	poolCache *hostctx.PoolCache
}

// NewScanIntervalHandler creates the handler.
func NewScanIntervalHandler(registry *agentregistry.Registry, d *database.DB, poolCache *hostctx.PoolCache) *ScanIntervalHandler {
	return &ScanIntervalHandler{registry: registry, db: d, poolCache: poolCache}
}

// ProcessTask implements asynq.Handler.
func (h *ScanIntervalHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p ScanIntervalPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil || d == nil {
		return err
	}
	rows, err := ScanIntervalsToSend(ctx, d, &p.ApiID)
	if err != nil {
		return err
	}
	_, err = SendScanIntervals(ctx, d, h.registry, p.Host, rows)
	return err
}

// ScanIntervalsToSend lists the hosts whose agent has another interval than their policies give; apiID limits it to one.
func ScanIntervalsToSend(ctx context.Context, d *database.DB, apiID *string) ([]db.ListScanIntervalsToSendRow, error) {
	return d.Queries.ListScanIntervalsToSend(ctx, db.ListScanIntervalsToSendParams{ApiID: apiID, Fallback: policy.DefaultScanIntervalMinutes})
}

// SendScanIntervals tells the connected agents among rows and records which were told. An agent restarts its scan timer
// on every message, so rows must come from ScanIntervalsToSend.
func SendScanIntervals(ctx context.Context, d *database.DB, reg *agentregistry.Registry, contextHost string, rows []db.ListScanIntervalsToSendRow) (int, error) {
	var sent db.MarkScanIntervalsSentParams
	for _, h := range rows {
		err := sendJSONInTaskScope(reg, h.ApiID, contextHost, map[string]any{"type": "settings_update", "compliance_scan_interval": h.Minutes})
		if errors.Is(err, agentregistry.ErrNotConnected) {
			continue
		}
		if err != nil {
			slog.Warn("compliance: scan interval not sent", logref.AgentKey, logref.Agent(h.ApiID), "error", err)
			continue
		}
		sent.HostIds, sent.Minutes = append(sent.HostIds, h.ID), append(sent.Minutes, h.Minutes)
	}
	if len(sent.HostIds) == 0 {
		return 0, nil
	}
	return len(sent.HostIds), d.Queries.MarkScanIntervalsSent(context.WithoutCancel(ctx), sent)
}
