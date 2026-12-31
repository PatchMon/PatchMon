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
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

const scanIntervalSendTimeout = 2 * time.Second

// ScanIntervals tells agents that scan on a schedule the interval their policies give them. An agent restarts its
// scan timer on every message, so one is sent only when the interval differs from the one it was last sent.
type ScanIntervals struct {
	db       database.DBProvider
	registry *agentregistry.Registry
}

// NewScanIntervals creates the sender; a nil registry sends nothing.
func NewScanIntervals(d database.DBProvider, r *agentregistry.Registry) *ScanIntervals {
	return &ScanIntervals{db: d, registry: r}
}

// Send tells every connected agent of the request's context whose interval has changed.
func (s *ScanIntervals) Send(ctx context.Context) { s.send(ctx, nil) }

// Reconnected tells one agent, when it connects.
func (s *ScanIntervals) Reconnected(ctx context.Context, apiID string) { s.send(ctx, &apiID) }

func (s *ScanIntervals) send(ctx context.Context, apiID *string) {
	if s == nil || s.registry == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	d := s.db.DB(ctx)
	if d == nil {
		return
	}
	rows, err := d.Queries.ListScanIntervalsToSend(ctx, db.ListScanIntervalsToSendParams{ApiID: apiID, Fallback: policy.DefaultScanIntervalMinutes})
	if err != nil {
		slog.Warn("compliance: scan intervals not read; agents keep theirs", "error", err)
		return
	}
	scope := hostctx.TenantHostKey(ctx)
	var sent db.MarkScanIntervalsSentParams
	for _, h := range rows {
		err := s.registry.SendJSONScopedWithTimeout(h.ApiID, scope, map[string]any{"type": "settings_update", "compliance_scan_interval": h.Minutes}, scanIntervalSendTimeout)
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
		return
	}
	if err := d.Queries.MarkScanIntervalsSent(ctx, sent); err != nil {
		slog.Warn("compliance: sent scan intervals not recorded", "hosts", len(sent.HostIds), "error", err)
	}
}
