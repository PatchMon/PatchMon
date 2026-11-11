package queue

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/hibiken/asynq"
)

const (
	// TypeLicenseSweep is the periodic per-context licence maintenance task.
	TypeLicenseSweep = "license-sweep"
	// TypeLicenseRefresh renews one context's online licence.
	TypeLicenseRefresh = "license-refresh"
	// QueueLicense is the queue for licence tasks.
	QueueLicense = "license"

	licenseRefreshUnique = time.Hour
)

// LicenseSweepFunc runs licence maintenance for one context and reports whether an online refresh is due; ctx carries that context's database.
type LicenseSweepFunc func(ctx context.Context, host string) bool

// LicenseRefreshFunc renews one context's online licence if it is still due; ctx carries that context's database.
type LicenseRefreshFunc func(ctx context.Context)

type licenseRefreshPayload struct {
	Host string `json:"host"`
}

// LicenseSweepHandler runs the licence sweep across every context and enqueues one refresh task per context that is due.
type LicenseSweepHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	sweep     LicenseSweepFunc
	client    *asynq.Client
	log       *slog.Logger
}

// NewLicenseSweepHandler creates the licence sweep handler.
func NewLicenseSweepHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, sweep LicenseSweepFunc, client *asynq.Client, log *slog.Logger) *LicenseSweepHandler {
	return &LicenseSweepHandler{defaultDB: defaultDB, poolCache: poolCache, sweep: sweep, client: client, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *LicenseSweepHandler) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	if h.sweep == nil {
		return nil
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if !h.sweep(hostctx.WithDB(ctx, d), host) || h.client == nil {
			return
		}
		if err := enqueueLicenseRefresh(h.client, host); err != nil && h.log != nil {
			h.log.Warn("licence refresh not enqueued", "host", host, "error", err)
		}
	})
	return nil
}

func enqueueLicenseRefresh(client *asynq.Client, host string) error {
	payload, err := json.Marshal(licenseRefreshPayload{Host: host})
	if err != nil {
		return err
	}
	_, err = client.Enqueue(asynq.NewTask(TypeLicenseRefresh, payload),
		asynq.Queue(QueueLicense),
		asynq.TaskID("license-refresh:"+host),
		asynq.Unique(licenseRefreshUnique),
		asynq.MaxRetry(0),
		asynq.Timeout(time.Minute))
	if errors.Is(err, asynq.ErrTaskIDConflict) || errors.Is(err, asynq.ErrDuplicateTask) {
		return nil
	}
	return err
}

// LicenseRefreshHandler renews one context's online licence.
type LicenseRefreshHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	refresh   LicenseRefreshFunc
}

// NewLicenseRefreshHandler creates the licence refresh handler.
func NewLicenseRefreshHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, refresh LicenseRefreshFunc) *LicenseRefreshHandler {
	return &LicenseRefreshHandler{defaultDB: defaultDB, poolCache: poolCache, refresh: refresh}
}

// ProcessTask implements asynq.Handler.
func (h *LicenseRefreshHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.refresh == nil {
		return nil
	}
	var p licenseRefreshPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return asynq.SkipRetry
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.defaultDB, h.poolCache)
	if err != nil {
		return err
	}
	h.refresh(hostctx.WithDB(ctx, d))
	return nil
}
