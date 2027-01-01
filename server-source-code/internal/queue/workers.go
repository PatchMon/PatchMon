package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	TypeHostStatusMonitor        = "host-status-monitor"
	TypeAlertCleanup             = "alert-cleanup"
	hostStatusMonitorConcurrency = 20
)

// resolveDBFromPayload resolves the DB for the host named in an AutomationPayload.
func resolveDBFromPayload(ctx context.Context, payload []byte, defaultDB *database.DB, poolCache *hostctx.PoolCache) (context.Context, *database.DB, error) {
	if len(payload) == 0 || poolCache == nil {
		return ctx, defaultDB, nil
	}
	var p AutomationPayload
	if err := json.Unmarshal(payload, &p); err == nil {
		return resolveDBForHost(ctx, p.Host, defaultDB, poolCache)
	}
	return ctx, defaultDB, nil
}

// resolveDBForHost returns the database for a job's context. A named host must
// never fall back to defaultDB, or its writes land in another context's database.
func resolveDBForHost(ctx context.Context, host string, defaultDB *database.DB, poolCache *hostctx.PoolCache) (context.Context, *database.DB, error) {
	if ws := poolCache.Workspaces(); ws != nil {
		return ws.JobDB(ctx, host, defaultDB)
	}
	if poolCache == nil || strings.TrimSpace(host) == "" {
		return ctx, defaultDB, nil
	}
	entry := poolCache.Entry(host)
	resolved, err := poolCache.ForEntry(ctx, entry)
	if err != nil {
		return ctx, nil, fmt.Errorf("resolve database for %q: %w", host, err)
	}
	if resolved == nil {
		return ctx, nil, fmt.Errorf("no database registered for %q: %w", host, asynq.SkipRetry)
	}
	return hostctx.WithEntry(ctx, entry.JobEntry(host)), resolved, nil
}

// movedContext reports whether a job queued by the context with registry ID queuedBy is running in
// another one. Jobs queued before the ID was recorded have none and are accepted.
func movedContext(ctx context.Context, queuedBy string) bool {
	return queuedBy != "" && hostctx.ContextID(ctx) != queuedBy
}

// leasePools keeps the pools a task uses open until it ends.
func leasePools(next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		ctx, release := hostctx.LeasePools(ctx)
		defer release()
		return next.ProcessTask(ctx, t)
	})
}

// Handlers read the payload host directly, so a custom domain in it is rewritten before they run.
func canonicalPayloadHost(poolCache *hostctx.PoolCache) asynq.MiddlewareFunc {
	if ws := poolCache.Workspaces(); ws != nil {
		return ws.JobMiddleware
	}
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
			return next.ProcessTask(ctx, withCanonicalPayloadHost(t, poolCache))
		})
	}
}

func withCanonicalPayloadHost(t *asynq.Task, poolCache *hostctx.PoolCache) *asynq.Task {
	if poolCache == nil || len(t.Payload()) == 0 {
		return t
	}
	var p struct {
		Host string `json:"host"`
	}
	if json.Unmarshal(t.Payload(), &p) != nil || p.Host == "" {
		return t
	}
	canonical := poolCache.CanonicalHost(p.Host)
	if canonical == p.Host {
		return t
	}
	return WithPayloadHost(t, canonical)
}

// WithPayloadHost is t with name as the host in its payload, if it has one.
func WithPayloadHost(t *asynq.Task, name string) *asynq.Task {
	var fields map[string]json.RawMessage
	if json.Unmarshal(t.Payload(), &fields) != nil {
		return t
	}
	if _, ok := fields["host"]; !ok {
		return t
	}
	host, err := json.Marshal(name)
	if err != nil {
		return t
	}
	fields["host"] = host
	payload, err := json.Marshal(fields)
	if err != nil {
		return t
	}
	return asynq.NewTask(t.Type(), payload)
}

// workerTenantKey prefixes a Redis key with the context domain for multi-context isolation.
// Mirrors hostctx.TenantKey but works in worker context where only the host string
// (from payload) is available, not a full registry Entry in context.
func workerTenantKey(tenantHost, key string) string {
	if tenantHost != "" {
		return "t:" + tenantHost + ":" + key
	}
	return key
}

func tenantHostFromPayload(payload []byte) string {
	var p AutomationPayload
	if json.Unmarshal(payload, &p) == nil {
		return strings.TrimSpace(p.Host)
	}
	return ""
}

// forEachDB calls fn for the defaultDB and then for every context DB in the poolCache.
// When there is no poolCache (single-context), only defaultDB is processed.
// The tenantHost passed to fn is the domain (Entry.Host), matching TenantKey's prefix.
func forEachDB(ctx context.Context, defaultDB *database.DB, poolCache *hostctx.PoolCache, fn func(context.Context, *database.DB, string)) {
	if poolCache == nil {
		fn(ctx, defaultDB, "")
		return
	}
	name, _ := asynq.GetQueueName(ctx)
	upgrading := 0
	for _, host := range append([]string{""}, poolCache.ListHosts()...) {
		guarded(name, host, slog.Default(), func() {
			hctx, d, err := resolveDBForHost(ctx, host, defaultDB, poolCache)
			if errors.Is(err, hostctx.ErrUpgrading) {
				upgrading++
			}
			if d != nil || host == "" {
				fn(hctx, d, host)
			}
		})
	}
	if upgrading > 0 {
		slog.Info("a background job left out contexts that are being upgraded; its next round includes them", "contexts", upgrading)
	}
}

// HostStatusMonitorHandler handles host-status-monitor jobs.
type HostStatusMonitorHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	// registry supplies live WebSocket state so the sweep can tell a genuinely
	// unreachable agent from one that is simply between hourly HTTP check-ins.
	// Without it every host looks stale on every sweep.
	registry *agentregistry.Registry
	emit     *notifications.Emitter
	log      *slog.Logger
}

// NewHostStatusMonitorHandler creates a host status monitor handler.
func NewHostStatusMonitorHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, registry *agentregistry.Registry, emit *notifications.Emitter, log *slog.Logger) *HostStatusMonitorHandler {
	return &HostStatusMonitorHandler{defaultDB: defaultDB, poolCache: poolCache, registry: registry, emit: emit, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *HostStatusMonitorHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	payload := t.Payload()

	// Payload has host: single-host or manual trigger with host
	if len(payload) > 0 {
		ctx, db, err := resolveDBFromPayload(ctx, payload, h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		alertsCreated, err := alerts.ProcessHostStatusMonitor(ctx, db, tenantHostFromPayload(payload), h.registry, h.emit, h.log)
		if err != nil {
			return err
		}
		h.log.Info("host status monitor completed", "alerts_created", alertsCreated)
		return nil
	}

	// Empty payload: single-host (PoolCache nil) or multi-host fan-out
	if h.poolCache == nil {
		alertsCreated, err := alerts.ProcessHostStatusMonitor(ctx, h.defaultDB, "", h.registry, h.emit, h.log)
		if err != nil {
			return err
		}
		h.log.Info("host status monitor completed", "alerts_created", alertsCreated)
		return nil
	}

	var totalCreated atomic.Int64
	processed := sweepContexts(ctx, TypeHostStatusMonitor, h.defaultDB, h.poolCache, h.log, func(ctx context.Context, d *database.DB, host string) {
		n, err := alerts.ProcessHostStatusMonitor(ctx, d, host, h.registry, h.emit, h.log)
		if err != nil {
			h.log.Warn("host status monitor: a context's check failed", "context", host, "error", err)
			return
		}
		totalCreated.Add(int64(n))
	})
	h.log.Info("host status monitor completed", "alerts_created", totalCreated.Load(), "hosts_processed", processed)
	return nil
}

// UpdateThresholdMonitorHandler handles update-threshold-monitor jobs.
type UpdateThresholdMonitorHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	emit      *notifications.Emitter
	log       *slog.Logger
}

// NewUpdateThresholdMonitorHandler creates an update threshold monitor handler.
func NewUpdateThresholdMonitorHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, emit *notifications.Emitter, log *slog.Logger) *UpdateThresholdMonitorHandler {
	return &UpdateThresholdMonitorHandler{defaultDB: defaultDB, poolCache: poolCache, emit: emit, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *UpdateThresholdMonitorHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	payload := t.Payload()

	// Payload has host: single-host or manual trigger with host
	if len(payload) > 0 {
		ctx, db, err := resolveDBFromPayload(ctx, payload, h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		alertsCreated, err := alerts.ProcessUpdateThresholdMonitor(ctx, db, tenantHostFromPayload(payload), h.emit, h.log)
		if err != nil {
			return err
		}
		h.logCompleted(int64(alertsCreated))
		return nil
	}

	// Empty payload: single-host (PoolCache nil) or multi-host fan-out
	if h.poolCache == nil {
		alertsCreated, err := alerts.ProcessUpdateThresholdMonitor(ctx, h.defaultDB, "", h.emit, h.log)
		if err != nil {
			return err
		}
		h.logCompleted(int64(alertsCreated))
		return nil
	}

	// Multi-host: process defaultDB first, then all registry hosts in parallel
	var totalCreated atomic.Int64
	if n, err := alerts.ProcessUpdateThresholdMonitor(ctx, h.defaultDB, "", h.emit, h.log); err == nil {
		totalCreated.Add(int64(n))
	}

	hosts := h.poolCache.ListHosts()
	if len(hosts) == 0 {
		h.logCompleted(totalCreated.Load(), "hosts_processed", 1)
		return nil
	}

	sem := make(chan struct{}, hostStatusMonitorConcurrency)
	var wg sync.WaitGroup
	for _, host := range hosts {
		host := host
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			guarded(TypeUpdateThresholdMonitor, host, h.log, func() {
				hctx, db, _ := resolveDBForHost(ctx, host, nil, h.poolCache)
				if db == nil {
					return
				}
				if n, err := alerts.ProcessUpdateThresholdMonitor(hctx, db, host, h.emit, h.log); err == nil {
					totalCreated.Add(int64(n))
				}
			})
		}()
	}
	wg.Wait()

	h.logCompleted(totalCreated.Load(), "hosts_processed", len(hosts)+1)
	return nil
}

func (h *UpdateThresholdMonitorHandler) logCompleted(alertsCreated int64, attrs ...any) {
	level := slog.LevelDebug
	if alertsCreated > 0 {
		level = slog.LevelInfo
	}
	h.log.Log(context.Background(), level, "update threshold monitor completed", append([]any{"alerts_created", alertsCreated}, attrs...)...)
}

// SessionCleanupHandler handles session-cleanup jobs.
type SessionCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewSessionCleanupHandler creates a session cleanup handler.
func NewSessionCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *SessionCleanupHandler {
	return &SessionCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *SessionCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return cleanUpSessions(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := cleanUpSessions(ctx, d); err != nil {
			h.log.Warn("session cleanup failed", "host", host, "error", err)
		}
	})
	h.log.Info("session cleanup completed")
	return nil
}

// cleanUpSessions also hashes refresh tokens that a server of an older release stored after migration 000125.
func cleanUpSessions(ctx context.Context, d *database.DB) error {
	return errors.Join(d.Queries.DeleteExpiredSessions(ctx), d.Queries.HashStoredRefreshTokens(ctx))
}

// OrphanedRepoCleanupHandler handles orphaned-repo-cleanup jobs.
type OrphanedRepoCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewOrphanedRepoCleanupHandler creates an orphaned repo cleanup handler.
func NewOrphanedRepoCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *OrphanedRepoCleanupHandler {
	return &OrphanedRepoCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *OrphanedRepoCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		ctx = hostctx.WithDB(ctx, d)
		repos := store.NewRepositoriesStore(&hostctx.DBResolver{Default: d})
		_, count, err := repos.CleanupOrphaned(ctx)
		if err != nil {
			return err
		}
		h.log.Info("orphaned repo cleanup completed", "deleted", count)
		return nil
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		rCtx := hostctx.WithDB(ctx, d)
		repos := store.NewRepositoriesStore(&hostctx.DBResolver{Default: d})
		_, count, err := repos.CleanupOrphaned(rCtx)
		if err != nil {
			h.log.Warn("orphaned repo cleanup failed", "host", host, "error", err)
			return
		}
		if count > 0 {
			h.log.Info("orphaned repo cleanup", "host", host, "deleted", count)
		}
	})
	h.log.Info("orphaned repo cleanup completed")
	return nil
}

// OrphanedPkgCleanupHandler handles orphaned-package-cleanup jobs.
type OrphanedPkgCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewOrphanedPkgCleanupHandler creates an orphaned package cleanup handler.
func NewOrphanedPkgCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *OrphanedPkgCleanupHandler {
	return &OrphanedPkgCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *OrphanedPkgCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.cleanupDB(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.cleanupDB(ctx, d); err != nil {
			h.log.Warn("orphaned package cleanup failed", "host", host, "error", err)
		}
	})
	h.log.Info("orphaned package cleanup completed")
	return nil
}

func (h *OrphanedPkgCleanupHandler) cleanupDB(ctx context.Context, d *database.DB) error {
	orphaned, err := d.Queries.ListOrphanedPackages(ctx)
	if err != nil {
		return err
	}
	if len(orphaned) == 0 {
		return nil
	}
	return d.Queries.DeletePackagesByIDs(ctx, orphaned)
}

// DockerInvCleanupHandler handles docker-inventory-cleanup jobs.
type DockerInvCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewDockerInvCleanupHandler creates a docker inventory cleanup handler.
func NewDockerInvCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *DockerInvCleanupHandler {
	return &DockerInvCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *DockerInvCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.cleanupDB(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.cleanupDB(ctx, d); err != nil {
			h.log.Warn("docker inventory cleanup failed", "host", host, "error", err)
		}
	})
	h.log.Info("docker inventory cleanup completed")
	return nil
}

func (h *DockerInvCleanupHandler) cleanupDB(ctx context.Context, d *database.DB) error {
	containers, err := d.Queries.ListOrphanedContainers(ctx)
	if err != nil {
		return err
	}
	containerIDs := make([]string, len(containers))
	for i, c := range containers {
		containerIDs[i] = c.ID
	}
	if len(containerIDs) > 0 {
		if err := d.Queries.DeleteContainersByIDs(ctx, containerIDs); err != nil {
			return err
		}
		h.log.Info("deleted orphaned containers", "count", len(containerIDs))
	}

	images, err := d.Queries.ListOrphanedImages(ctx)
	if err != nil {
		return err
	}
	for _, img := range images {
		if err := d.Queries.DeleteImageByID(ctx, img.ID); err != nil {
			h.log.Warn("failed to delete orphaned image", "id", img.ID, "error", err)
			continue
		}
	}
	if len(images) > 0 {
		h.log.Info("deleted orphaned images", "count", len(images))
	}
	return nil
}

// SystemStatisticsHandler handles system-statistics jobs.
type SystemStatisticsHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewSystemStatisticsHandler creates a system statistics handler.
func NewSystemStatisticsHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *SystemStatisticsHandler {
	return &SystemStatisticsHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *SystemStatisticsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.collectStats(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.collectStats(ctx, d); err != nil {
			h.log.Warn("system statistics failed", "host", host, "error", err)
		}
	})
	h.log.Info("system statistics completed")
	return nil
}

func (h *SystemStatisticsHandler) collectStats(ctx context.Context, d *database.DB) error {
	stats, err := d.Queries.GetSystemStatsForInsert(ctx)
	if err != nil {
		return err
	}
	id := fmt.Sprintf("sys-%d", time.Now().UnixMilli())
	return d.Queries.InsertSystemStatistics(ctx, db.InsertSystemStatisticsParams{
		ID:                  id,
		UniquePackagesCount: stats.Column1,
		UniqueSecurityCount: stats.Column2,
		TotalPackages:       stats.Column3,
		TotalHosts:          stats.Column4,
		HostsNeedingUpdates: stats.Column5,
	})
}

// VersionUpdateCheckHandler handles version-update-check jobs.
type VersionUpdateCheckHandler struct {
	defaultDB     *database.DB
	poolCache     *hostctx.PoolCache
	serverVersion string
	emit          *notifications.Emitter
	log           *slog.Logger
}

// NewVersionUpdateCheckHandler creates a version update check handler.
func NewVersionUpdateCheckHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, serverVersion string, emit *notifications.Emitter, log *slog.Logger) *VersionUpdateCheckHandler {
	return &VersionUpdateCheckHandler{defaultDB: defaultDB, poolCache: poolCache, serverVersion: serverVersion, emit: emit, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *VersionUpdateCheckHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		th := tenantHostFromPayload(t.Payload())
		return h.checkVersions(ctx, d, th)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.checkVersions(ctx, d, host); err != nil {
			h.log.Warn("version update check failed", "host", host, "error", err)
		}
	})
	h.log.Info("version update check completed")
	return nil
}

func (h *VersionUpdateCheckHandler) checkVersions(ctx context.Context, d *database.DB, tenantHost string) error {
	if err := alerts.ProcessServerUpdate(ctx, d, h.serverVersion, tenantHost, h.emit, h.log); err != nil {
		return err
	}
	agentsDir := util.GetAgentsDir()
	return alerts.ProcessAgentUpdate(ctx, d, agentsDir, tenantHost, h.emit, h.log)
}

// ComplianceScanCleanupHandler handles compliance-scan-cleanup jobs.
type ComplianceScanCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewComplianceScanCleanupHandler creates a compliance scan cleanup handler.
func NewComplianceScanCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *ComplianceScanCleanupHandler {
	return &ComplianceScanCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *ComplianceScanCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.cleanupDB(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.cleanupDB(ctx, d); err != nil {
			h.log.Warn("compliance scan cleanup failed", "host", host, "error", err)
		}
	})
	h.log.Info("compliance scan cleanup completed")
	return nil
}

func (h *ComplianceScanCleanupHandler) cleanupDB(ctx context.Context, d *database.DB) error {
	pgThreshold := pgtime.From(time.Now().Add(-3 * time.Hour))
	msg := "Scan terminated automatically after running for more than 3 hours"
	scansErr := d.Queries.UpdateStalledComplianceScans(ctx, db.UpdateStalledComplianceScansParams{
		StartedAt:    pgThreshold,
		ErrorMessage: &msg,
	})
	notReported := InstallNotReported
	_, installsErr := d.Queries.FailUnansweredJobHistory(ctx, db.FailUnansweredJobHistoryParams{
		JobName:      TypeInstallComplianceTools,
		ErrorMessage: &notReported,
		AfterSeconds: InstallReportWindow.Seconds(),
	})
	return errors.Join(scansErr, installsErr)
}

const undispatchedPatchRunExpiry = 24 * time.Hour

// undispatchedBatchRunExpiry ends a batch run however busy its siblings are.
const undispatchedBatchRunExpiry = 72 * time.Hour

var undispatchedPatchRunExpiredMsg = "Marked as timed_out: the run was not dispatched to the agent in time (24 hours after becoming due, or 72 hours for a run waiting in a batch)"

// PatchRunCleanupHandler handles patch-run-cleanup jobs.
type PatchRunCleanupHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
	// getStallTimeoutMin is invoked once per sweep so DB-edited values take
	// effect on the next cron tick without a restart.
	getStallTimeoutMin func() int
	emit               *notifications.Emitter
}

// WithEmitter sends host_reboot_failed for reboots the sweep times out.
func (h *PatchRunCleanupHandler) WithEmitter(emit *notifications.Emitter) *PatchRunCleanupHandler {
	h.emit = emit
	return h
}

// NewPatchRunCleanupHandler creates a patch run cleanup handler.
// getStallTimeoutMin is called on each sweep to read the current effective
// timeout (env -> DB -> default). Passing a callback (rather than baking the
// value at construction) lets operators tweak the timeout via Settings →
// Environment without restarting the server.
func NewPatchRunCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger, getStallTimeoutMin func() int) *PatchRunCleanupHandler {
	return &PatchRunCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log, getStallTimeoutMin: getStallTimeoutMin}
}

// ProcessTask implements asynq.Handler.
func (h *PatchRunCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	// Resolve once per sweep: the timeout is a global tunable, so reading
	// fresh per-host would just add N redundant DB hits.
	stallMin := h.resolveStallTimeoutMin()
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		if err := h.cleanupDB(ctx, d, stallMin, ""); err != nil {
			return err
		}
		return nil
	}
	sweepContexts(ctx, TypePatchRunCleanup, h.defaultDB, h.poolCache, h.log, func(ctx context.Context, d *database.DB, host string) {
		if err := h.cleanupDB(ctx, d, stallMin, host); err != nil {
			h.log.Warn("patch run cleanup failed", "context", host, "error", err)
		}
	})
	h.log.Info("patch run cleanup completed", "stall_min", stallMin)
	return nil
}

func (h *PatchRunCleanupHandler) resolveStallTimeoutMin() int {
	if h.getStallTimeoutMin == nil {
		// Defensive: keep cleanup operational even if the constructor
		// was passed a nil callback (e.g. test fixtures).
		return 30
	}
	v := h.getStallTimeoutMin()
	if v < 5 {
		return 5
	}
	return v
}

func (h *PatchRunCleanupHandler) cleanupDB(ctx context.Context, d *database.DB, stallMin int, contextHost string) error {
	// Inactivity window, not total runtime: the query matches on updated_at,
	// which every streamed progress chunk bumps. A run that is still producing
	// output is never swept, however long it takes.
	pgThreshold := pgtime.From(time.Now().Add(-time.Duration(stallMin) * time.Minute))
	msg := fmt.Sprintf("Marked as timed_out after %d minutes with no progress from the agent", stallMin)
	stalled, err := d.Queries.MarkPatchRunsTimedOut(ctx, db.MarkPatchRunsTimedOutParams{
		StaleBefore:  pgThreshold,
		ErrorMessage: &msg,
	})
	if err != nil {
		return err
	}
	for _, r := range stalled {
		h.logTimedOut(contextHost, "stalled", r.ID, r.HostID, r.HostName, stallMin)
	}
	undispatched, err := d.Queries.MarkUndispatchedPatchRunsTimedOut(ctx, db.MarkUndispatchedPatchRunsTimedOutParams{
		DueBefore:      pgtime.From(time.Now().Add(-undispatchedPatchRunExpiry)),
		BatchDueBefore: pgtime.From(time.Now().Add(-undispatchedBatchRunExpiry)),
		ErrorMessage:   &undispatchedPatchRunExpiredMsg,
	})
	if err != nil {
		return err
	}
	for _, r := range undispatched {
		h.logTimedOut(contextHost, "never_dispatched", r.ID, r.HostID, r.HostName, stallMin)
	}
	closedMsg := store.WindowClosedMessage
	closed, err := d.Queries.CloseWindowForPatchRuns(ctx, &closedMsg)
	if err != nil {
		return err
	}
	for _, r := range closed {
		h.logTimedOut(contextHost, "window_closed", r.ID, r.HostID, r.HostName, stallMin)
		EmitPatchRunWindowClosed(ctx, h.emit, d, contextHost, r.ID, r.HostID, r.HostName, r.PolicyName)
	}
	expired, err := d.Queries.ExpirePatchRunPendingReboots(ctx)
	if err != nil {
		attrs := []any{"error", err}
		if contextHost != "" {
			attrs = append(attrs, "context", contextHost)
		}
		h.log.Warn("patch run cleanup: failed to expire pending reboot verdicts", attrs...)
	}
	for _, r := range expired {
		attrs := []any{"patch_run_id", r.ID, "host_id", r.HostID}
		if contextHost != "" {
			attrs = append(attrs, "context", contextHost)
		}
		h.log.Warn("patch run cleanup: no post-patch report within 10 minutes, recorded reboot_required=false", attrs...)
	}
	if n, err := store.BackfillFailureCauses(ctx, d.Queries, failureCauseBackfillRows, failureCauseBackfillBytes); err != nil {
		h.log.Warn("patch run cleanup: failed to store failure causes", "context", contextHost, "error", err)
	} else if n > 0 {
		h.log.Info("patch run cleanup: stored failure causes for earlier failed runs", "context", contextHost, "runs", n)
	}
	if n, err := d.Queries.ExpirePatchRunAgentEnds(ctx); err != nil {
		h.log.Warn("patch run cleanup: failed to stop waiting for agents to report the end of a run", "context", contextHost, "error", err)
	} else if n > 0 {
		h.log.Info("patch run cleanup: stopped waiting for agents to report the end of a run", "context", contextHost, "runs", n)
	}
	return h.cleanupReboots(ctx, d, contextHost)
}

const (
	failureCauseBackfillRows  = 500
	failureCauseBackfillBytes = 64 << 20
)

// EmitRolloutHalted sends rollout_halted when a policy rollout stops between rings.
func EmitRolloutHalted(ctx context.Context, emit *notifications.Emitter, d *database.DB, contextHost, rolloutID, policyName, reason string) {
	if emit == nil || d == nil {
		return
	}
	emit.EmitEvent(ctx, d, contextHost, notifications.Event{
		Type:          "rollout_halted",
		Severity:      alerts.ResolveSeverity(ctx, d, "rollout_halted", "error"),
		Title:         "Rollout Halted - " + policyName,
		Message:       fmt.Sprintf("The rollout of policy %s stopped: %s", policyName, reason),
		ReferenceType: "rollout",
		ReferenceID:   rolloutID,
		Metadata:      map[string]interface{}{"rollout_id": rolloutID, "policy_name": policyName, "reason": reason},
	})
}

// EmitPatchRunWindowClosed sends patch_run_failed for a run timed out because its maintenance window closed.
func EmitPatchRunWindowClosed(ctx context.Context, emit *notifications.Emitter, d *database.DB, contextHost, runID, hostID, hostName, policyName string) {
	EmitPatchRunFailed(ctx, emit, d, contextHost, runID, hostID, hostName, policyName, "timed_out", store.WindowClosedMessage)
}

// EmitPatchRunFailed sends patch_run_failed for a run the server ended before it reached the agent.
func EmitPatchRunFailed(ctx context.Context, emit *notifications.Emitter, d *database.DB, contextHost, runID, hostID, hostName, policyName, stage, reason string) {
	if emit == nil || d == nil {
		return
	}
	msg := fmt.Sprintf("Patch run failed on host %s.\nError: %s", hostName, reason)
	meta := map[string]interface{}{"host_id": hostID, "host_name": hostName, "stage": stage, "error_message": reason}
	if policyName != "" {
		msg += "\nPolicy: " + policyName
		meta["policy_name"] = policyName
	}
	emit.EmitEvent(ctx, d, contextHost, notifications.Event{
		Type:          "patch_run_failed",
		Severity:      alerts.ResolveSeverity(ctx, d, "patch_run_failed", "error"),
		Title:         "Patch Run Failed - " + hostName,
		Message:       msg,
		ReferenceType: "patch_run",
		ReferenceID:   runID,
		Metadata:      meta,
	})
}

func (h *PatchRunCleanupHandler) logTimedOut(contextHost, reason, runID, hostID, hostName string, stallMin int) {
	attrs := []any{"patch_run_id", runID, "host_id", hostID, "host_name", hostName, "reason", reason, "stall_min", stallMin}
	if contextHost != "" {
		attrs = append(attrs, "context", contextHost)
	}
	h.log.Info("patch run cleanup: marked timed_out", attrs...)
}

// AgentReportsCleanupHandler sweeps update_history (the Agent Activity feed
// table) on a daily schedule, deleting rows older than the configured
// retention window. Mirrors PatchRunCleanupHandler exactly: a getRetentionDays
// closure is invoked once per sweep so DB-edited values take effect on the
// next cron tick without a server restart.
type AgentReportsCleanupHandler struct {
	defaultDB        *database.DB
	poolCache        *hostctx.PoolCache
	log              *slog.Logger
	getRetentionDays func() int
}

// NewAgentReportsCleanupHandler creates an agent-reports-cleanup handler.
// getRetentionDays is invoked once per sweep to read the current effective
// retention (env -> DB -> default). Pass nil only in test fixtures; the
// worker falls back to 30 days when the callback is missing.
func NewAgentReportsCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger, getRetentionDays func() int) *AgentReportsCleanupHandler {
	return &AgentReportsCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, log: log, getRetentionDays: getRetentionDays}
}

// ProcessTask implements asynq.Handler.
func (h *AgentReportsCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	retentionDays := h.resolveRetentionDays()
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		count, err := h.cleanupDB(ctx, d, retentionDays)
		if err != nil {
			return err
		}
		if count > 0 {
			h.log.Info("agent reports cleanup: deleted", "count", count, "retention_days", retentionDays)
		}
		return nil
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		count, err := h.cleanupDB(ctx, d, retentionDays)
		if err != nil {
			h.log.Warn("agent reports cleanup failed", "host", host, "error", err)
			return
		}
		if count > 0 {
			h.log.Info("agent reports cleanup: deleted", "host", host, "count", count, "retention_days", retentionDays)
		}
	})
	h.log.Info("agent reports cleanup completed", "retention_days", retentionDays)
	return nil
}

func (h *AgentReportsCleanupHandler) resolveRetentionDays() int {
	if h.getRetentionDays == nil {
		return 30
	}
	v := h.getRetentionDays()
	// Mirror the env-loader bounds; defensive against a stale callback that
	// might temporarily return an out-of-range value during a config swap.
	if v < 7 {
		return 7
	}
	if v > 365 {
		return 365
	}
	return v
}

// agentReportsDeleteBatchSize bounds one DELETE statement in the retention
// sweep. Steady state is well under this, but the first sweep after upgrading
// an existing install has to clear the whole pre-2.0.3 update_history backlog
// (never pruned before), which can be millions of rows on a multi-year deploy.
// Batching keeps each transaction short instead of holding one open for the
// entire backlog.
const agentReportsDeleteBatchSize = 10000

// agentReportsMaxBatches caps a single sweep so a pathologically large backlog
// cannot pin the worker indefinitely. Anything left over is picked up by the
// next nightly run; at 10k rows per batch this still clears 10M rows per sweep.
const agentReportsMaxBatches = 1000

func (h *AgentReportsCleanupHandler) cleanupDB(ctx context.Context, d *database.DB, retentionDays int) (int64, error) {
	var total int64
	for i := 0; i < agentReportsMaxBatches; i++ {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		n, err := d.Queries.DeleteOldUpdateHistoryBatch(ctx, db.DeleteOldUpdateHistoryBatchParams{
			RetentionDays: int32(retentionDays),
			BatchLimit:    agentReportsDeleteBatchSize,
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < agentReportsDeleteBatchSize {
			// Fewer rows than the batch size means the backlog is drained.
			return total, nil
		}
	}
	h.log.Warn("agent reports cleanup: batch cap reached, remaining backlog deferred to next sweep",
		"deleted", total, "retention_days", retentionDays)
	return total, nil
}

// PackageStatsRefreshHandler refreshes mv_package_stats so the Packages
// list page can render its per-package counters via an indexed hash join
// against the matview instead of aggregating host_packages on every
// request. Runs CONCURRENTLY (briefly row-locks the matview rather than
// blocking readers), tolerates the rare lock-conflict case by surfacing
// the error to asynq's retry machinery rather than swallowing it.
type PackageStatsRefreshHandler struct {
	defaultDB *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewPackageStatsRefreshHandler creates a package-stats-refresh handler.
func NewPackageStatsRefreshHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *PackageStatsRefreshHandler {
	return &PackageStatsRefreshHandler{defaultDB: defaultDB, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *PackageStatsRefreshHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		return h.refresh(ctx, d, "")
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.refresh(ctx, d, host); err != nil {
			h.log.Warn("package stats refresh failed", "host", host, "error", err)
		}
	})
	h.log.Debug("package stats refresh completed")
	return nil
}

// refresh is a thin wrapper so the per-host loop and the explicit-payload
// path share a single execution path. The CONCURRENTLY variant requires
// the unique index defined in migration 000041 (mv_package_stats_pkey).
//
// CONCURRENTLY also requires the matview to be POPULATED. A schema-only or
// partial pg_restore leaves it unpopulated, and every refresh then fails with
// SQLSTATE 55000 forever: the Packages page 500s, this worker errors every two
// minutes, and nothing ever self-heals. On exactly that error we fall back to a
// plain (blocking) REFRESH, which is the only statement that can populate the
// view. Subsequent runs go back to CONCURRENTLY.
func (h *PackageStatsRefreshHandler) refresh(ctx context.Context, d *database.DB, host string) error {
	start := time.Now()
	_, err := d.Exec(ctx, "REFRESH MATERIALIZED VIEW CONCURRENTLY mv_package_stats")
	if err != nil {
		if !isMatviewNotPopulated(err) {
			return err
		}
		h.log.Warn("package stats refresh: matview unpopulated, falling back to non-concurrent refresh", "host", host, "error", err)
		if _, fallbackErr := d.Exec(ctx, "REFRESH MATERIALIZED VIEW mv_package_stats"); fallbackErr != nil {
			return fallbackErr
		}
		h.log.Info("package stats refresh: matview repopulated", "host", host, "duration_ms", time.Since(start).Milliseconds())
		return nil
	}
	h.log.Debug("package stats refreshed", "host", host, "duration_ms", time.Since(start).Milliseconds())
	return nil
}

// isMatviewNotPopulated reports whether err is Postgres' "CONCURRENTLY cannot
// be used when the materialized view is not populated" refusal
// (object_not_in_prerequisite_state, SQLSTATE 55000).
func isMatviewNotPopulated(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "55000"
	}
	return false
}

// AlertCleanupHandler handles alert-cleanup jobs.
type AlertCleanupHandler struct {
	defaultDB   *database.DB
	poolCache   *hostctx.PoolCache
	alertConfig *store.AlertConfigStore
	log         *slog.Logger
}

// NewAlertCleanupHandler creates an alert cleanup handler.
func NewAlertCleanupHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, alertConfig *store.AlertConfigStore, log *slog.Logger) *AlertCleanupHandler {
	return &AlertCleanupHandler{defaultDB: defaultDB, poolCache: poolCache, alertConfig: alertConfig, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *AlertCleanupHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if len(t.Payload()) > 0 {
		ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.defaultDB, h.poolCache)
		if err != nil {
			return err
		}
		ctx = hostctx.WithDB(ctx, d)
		return h.cleanupDB(ctx, d)
	}
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		dbCtx := hostctx.WithDB(ctx, d)
		if err := h.cleanupDB(dbCtx, d); err != nil {
			h.log.Warn("alert cleanup failed", "host", host, "error", err)
		}
	})
	h.log.Info("alert cleanup completed")
	return nil
}

func (h *AlertCleanupHandler) cleanupDB(ctx context.Context, d *database.DB) error {
	settings, err := d.Queries.GetFirstSettings(ctx)
	if err != nil {
		return err
	}
	if !settings.AlertsEnabled {
		return nil
	}
	deleted, err := h.alertConfig.CleanupOldAlerts(ctx)
	if err != nil {
		return err
	}
	autoResolved, err := h.alertConfig.AutoResolveOldAlerts(ctx)
	if err != nil {
		h.log.Warn("alert cleanup: auto-resolve failed", "error", err)
	}
	if deleted > 0 || autoResolved > 0 {
		h.log.Info("alert cleanup", "deleted", deleted, "auto_resolved", autoResolved)
	}
	return nil
}

const defaultMetricsAPIURL = "https://metrics.patchmon.cloud"

// MetricsSendHandler handles metrics-send jobs (automatic anonymous telemetry).
type MetricsSendHandler struct {
	defaultDB     *database.DB
	poolCache     *hostctx.PoolCache
	serverVersion string
	log           *slog.Logger
}

// NewMetricsSendHandler creates a metrics send handler.
func NewMetricsSendHandler(defaultDB *database.DB, poolCache *hostctx.PoolCache, serverVersion string, log *slog.Logger) *MetricsSendHandler {
	return &MetricsSendHandler{defaultDB: defaultDB, poolCache: poolCache, serverVersion: serverVersion, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *MetricsSendHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	forEachDB(ctx, h.defaultDB, h.poolCache, func(ctx context.Context, d *database.DB, host string) {
		if err := h.sendMetrics(ctx, d, host); err != nil {
			h.log.Warn("metrics send failed", "host", host, "error", err)
		}
	})
	h.log.Info("metrics send completed")
	return nil
}

func (h *MetricsSendHandler) sendMetrics(ctx context.Context, d *database.DB, tenantHost string) error {
	dbResolver := &hostctx.DBResolver{Default: d}
	settingsStore := store.NewSettingsStore(dbResolver)
	hostsStore := store.NewHostsStore(dbResolver)

	// Use WithDB so the store resolves to the correct context DB.
	ctx = hostctx.WithDB(ctx, d)

	s, err := settingsStore.GetFirst(ctx)
	if err != nil {
		return fmt.Errorf("load settings: %w", err)
	}
	if !s.MetricsEnabled {
		return nil
	}
	if s.MetricsAnonymousID == nil || *s.MetricsAnonymousID == "" {
		return nil
	}

	hostCount, err := hostsStore.Count(ctx)
	if err != nil {
		return fmt.Errorf("count hosts: %w", err)
	}

	version := h.serverVersion
	if version == "" {
		version = "unknown"
	}

	metricsData := map[string]any{
		"anonymous_id": *s.MetricsAnonymousID,
		"host_count":   hostCount,
		"version":      version,
	}
	body, _ := json.Marshal(metricsData)

	apiURL := os.Getenv("METRICS_API_URL")
	if apiURL == "" {
		apiURL = defaultMetricsAPIURL
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/metrics/submit", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("prepare request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("metrics API returned status %d", resp.StatusCode)
	}

	_ = settingsStore.RecordMetricsSent(ctx, s.ID, time.Now())

	h.log.Info("metrics sent", "host", tenantHost, "host_count", hostCount)
	return nil
}
