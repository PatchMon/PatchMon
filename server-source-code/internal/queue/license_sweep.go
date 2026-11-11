package queue

import (
	"context"
	"log/slog"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const (
	// TypeLicenseSweep is the periodic per-context licence maintenance task.
	TypeLicenseSweep = "license-sweep"
	// QueueLicense is the queue for licence tasks.
	QueueLicense = "license"
)

// LicenseSweepFunc runs licence maintenance for one context; ctx carries that context's database.
type LicenseSweepFunc func(ctx context.Context, host string)

// LicenseSweepHandler runs the licence sweep across every context.
type LicenseSweepHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	sweep     LicenseSweepFunc
	log       *slog.Logger
}

// NewLicenseSweepHandler creates the licence sweep handler.
func NewLicenseSweepHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, sweep LicenseSweepFunc, log *slog.Logger) *LicenseSweepHandler {
	return &LicenseSweepHandler{defaultDB: defaultDB, poolCache: poolCache, sweep: sweep, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *LicenseSweepHandler) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	if h.sweep == nil {
		return nil
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		h.sweep(hostctx.WithDB(ctx, d), host)
	})
	return nil
}
