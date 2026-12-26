package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// loggingHandler wraps an asynq.Handler with debug/error logging.
func loggingHandler(taskType string, h asynq.Handler, log *slog.Logger) asynq.Handler {
	if log == nil {
		return h
	}
	return &loggingHandlerImpl{taskType: taskType, inner: h, log: log}
}

type loggingHandlerImpl struct {
	taskType string
	inner    asynq.Handler
	log      *slog.Logger
}

func (h *loggingHandlerImpl) ProcessTask(ctx context.Context, t *asynq.Task) error {
	if h.log.Enabled(ctx, slog.LevelDebug) {
		h.log.Debug("async task started", "type", h.taskType, "payload", loggedPayload(t))
	}
	err := h.inner.ProcessTask(ctx, t)
	if errors.Is(err, hostctx.ErrUpgrading) {
		h.log.Debug("async task waits: its context is being upgraded", "type", h.taskType)
	} else if errors.Is(err, ErrRetryLater) {
		h.log.Info("async task will retry", "type", h.taskType, "reason", err)
	} else if err != nil {
		h.log.Error("async task failed", "type", h.taskType, "error", err, "payload", loggedPayload(t))
	} else {
		h.log.Debug("async task completed", "type", h.taskType)
	}
	return err
}

func loggedPayload(t *asynq.Task) string {
	payload := logref.Payload(t.Payload())
	if len(payload) > 200 {
		payload = payload[:200] + "..."
	}
	return payload
}

func retryDelay(n int, err error, t *asynq.Task) time.Duration {
	if errors.Is(err, hostctx.ErrUpgrading) {
		return upgradeRetryDelay
	}
	switch t.Type() {
	case TypeRunScan:
		return complianceScanRetryDelay
	case TypeInstallComplianceTools:
		return complianceInstallRetryDelay
	}
	return asynq.DefaultRetryDelayFunc(n, err, t)
}

// NewServer creates an Asynq server with registered handlers.
func NewServer(opts asynq.RedisClientOpt, registry *agentregistry.Registry, db *database.DB, log *slog.Logger) *asynq.Server {
	queues := map[string]int{
		QueueAgentCommands:               3,
		QueueHostStatus:                  3,
		QueueAlertCleanup:                1,
		QueueSessionCleanup:              1,
		QueueOrphanedRepoCleanup:         1,
		QueueOrphanedPkgCleanup:          1,
		QueueDockerInvCleanup:            1,
		QueueSystemStatistics:            1,
		QueueVersionUpdateCheck:          1,
		QueueComplianceScanCleanup:       1,
		QueuePatchRunCleanup:             1,
		QueueAgentReportsCleanup:         1,
		QueuePackageStatsRefresh:         1,
		QueueSSGUpdateCheck:              1,
		QueueUpdateThresholdMonitor:      1,
		QueueCompliance:                  2,
		QueuePatching:                    2,
		notifications.QueueNotifications: 2,
		QueueScheduledReports:            1,
		QueueMetricsSend:                 1,
		QueueLicense:                     1,
		QueueAccountLink:                 1,
		QueuePolicyScheduler:             1,
		QueuePolicyHostCheck:             1,
		QueueCalendar:                    1,
	}
	for _, t := range moduleTasks {
		if t.Queue != "" {
			queues[t.Queue] = max(t.Weight, 1)
		}
	}
	srv := asynq.NewServer(opts, asynq.Config{
		Concurrency:    10,
		RetryDelayFunc: retryDelay,
		IsFailure:      isFailure,
		Queues:         queues,
	})

	return srv
}

// MuxOpts configures the queue mux.
type MuxOpts struct {
	Registry      *agentregistry.Registry
	DB            *database.DB
	RDB           *redis.Client
	RedisCache    *hostctx.RedisCache // per-host Redis cache; nil in single-host mode
	PoolCache     *hostctx.PoolCache  // per-host DB pool; nil in single-host mode
	QueueClient   *asynq.Client
	ServerVersion string
	SSGContentDir string
	Log           *slog.Logger
	Emit          *notifications.Emitter
	Enc           *util.Encryption
	// GetPatchRunStallTimeoutMin returns the current effective stall timeout
	// (env -> DB -> default) at sweep time. Lets operators tune via Settings →
	// Environment without restarting. If nil, the worker falls back to 30.
	GetPatchRunStallTimeoutMin func() int
	// GetAgentReportsRetentionDays returns the current effective retention
	// window for update_history rows (env -> DB -> default) at sweep time.
	// Same restart-free pattern as GetPatchRunStallTimeoutMin. If nil, the
	// worker falls back to 30.
	GetAgentReportsRetentionDays func() int
	LicenseSweep                 LicenseSweepFunc
	LicenseRefresh               LicenseRefreshFunc
	PatchGuard                   PatchGuardFunc
	// AccountLink does the account link's background work; nil drops the tasks.
	AccountLink AccountLinkWorker
	// PolicySweep runs the host policy scheduler for one context; nil disables it.
	PolicySweep PolicySweepFunc
	// RebootsEnabled reads REBOOTS_ENABLED for the context in ctx; nil allows reboots.
	RebootsEnabled func(context.Context) (bool, error)
	// PendingApply applies a chunk of a policy's bulk Apply; nil drops the tasks.
	PendingApply PendingApplyFunc
	// CalendarRebuild rebuilds one context's pre-generated calendar; nil drops the tasks.
	CalendarRebuild CalendarRebuildFunc
}

// Mux returns a ServeMux with all handlers registered.
// When log is set and LOG_LEVEL=debug, task start/complete/error are logged.
func Mux(opts MuxOpts) *asynq.ServeMux {
	mux := asynq.NewServeMux()
	var upgradeQueue taskQueue
	if opts.QueueClient != nil {
		upgradeQueue = opts.QueueClient
	}
	mux.Use(canonicalPayloadHost(opts.PoolCache), waitForUpgrade(upgradeQueue), leasePools)
	registry, db, log := opts.Registry, opts.DB, opts.Log
	wrap := func(typ string, h asynq.Handler) asynq.Handler { return loggingHandler(typ, h, log) }
	mux.Handle(TypeReportNow, wrap(TypeReportNow, NewReportNowHandler(registry, db, opts.PoolCache, log)))
	var schedQueue TaskEnqueuer
	if opts.QueueClient != nil {
		schedQueue = opts.QueueClient
	}
	policyScheduler := NewPolicySchedulerHandler(db, opts.PoolCache, schedQueue, opts.PolicySweep, log)
	for _, typ := range []string{TypePolicyScheduler, TypePolicySchedulerContext, TypePolicyHostCheck} {
		mux.Handle(typ, wrap(typ, policyScheduler))
	}
	calendarRebuild := NewCalendarRebuildHandler(db, opts.PoolCache, schedQueue, opts.CalendarRebuild, log)
	for _, typ := range []string{TypeCalendarRebuild, TypeCalendarMaintain} {
		mux.Handle(typ, wrap(typ, calendarRebuild))
	}
	mux.Handle(TypeCoordinationLoops, wrap(TypeCoordinationLoops, NewCoordinationLoopsHandler(db, opts.PoolCache, opts.RDB, opts.RedisCache, log)))
	mux.Handle(TypeHypervisorMatch, wrap(TypeHypervisorMatch, NewHypervisorMatchHandler(db, opts.PoolCache, opts.RDB, opts.RedisCache, opts.QueueClient, log)))
	mux.Handle(TypePendingApply, wrap(TypePendingApply, NewPendingApplyHandler(db, opts.PoolCache, opts.RDB, opts.RedisCache, opts.PendingApply, log)))
	mux.Handle(TypeRefreshIntegrationStatus, wrap(TypeRefreshIntegrationStatus, NewRefreshIntegrationStatusHandler(registry, db, opts.PoolCache, log)))
	mux.Handle(TypeDockerInventoryRefresh, wrap(TypeDockerInventoryRefresh, NewDockerInventoryRefreshHandler(registry, db, opts.PoolCache, log)))
	mux.Handle(TypeUpdateAgent, wrap(TypeUpdateAgent, NewUpdateAgentHandler(registry, db, opts.PoolCache, log)))
	dbResolver := &hostctx.DBResolver{Default: db}
	mux.Handle(TypeHostStatusMonitor, wrap(TypeHostStatusMonitor, NewHostStatusMonitorHandler(db, opts.PoolCache, registry, opts.Emit, log)))
	mux.Handle(TypeUpdateThresholdMonitor, wrap(TypeUpdateThresholdMonitor, NewUpdateThresholdMonitorHandler(db, opts.PoolCache, opts.Emit, log)))
	mux.Handle(notifications.TypeNotificationDeliver, wrap(notifications.TypeNotificationDeliver, NewNotificationDeliverHandler(db, opts.PoolCache, opts.Enc, opts.RDB, log)))
	mux.Handle(TypeScheduledReportsDispatch, wrap(TypeScheduledReportsDispatch, NewScheduledReportsDispatchHandler(db, opts.PoolCache, opts.QueueClient, log)))
	mux.Handle(TypeScheduledReportRun, wrap(TypeScheduledReportRun, NewScheduledReportRunHandler(db, opts.PoolCache, opts.QueueClient, opts.Enc, log)))
	mux.Handle(TypeAlertCleanup, wrap(TypeAlertCleanup, NewAlertCleanupHandler(db, opts.PoolCache, store.NewAlertConfigStore(dbResolver), log)))
	mux.Handle(TypeSessionCleanup, wrap(TypeSessionCleanup, NewSessionCleanupHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeOrphanedRepoCleanup, wrap(TypeOrphanedRepoCleanup, NewOrphanedRepoCleanupHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeOrphanedPkgCleanup, wrap(TypeOrphanedPkgCleanup, NewOrphanedPkgCleanupHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeDockerInvCleanup, wrap(TypeDockerInvCleanup, NewDockerInvCleanupHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeSystemStatistics, wrap(TypeSystemStatistics, NewSystemStatisticsHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeVersionUpdateCheck, wrap(TypeVersionUpdateCheck, NewVersionUpdateCheckHandler(db, opts.PoolCache, opts.ServerVersion, opts.Emit, log)))
	mux.Handle(TypeComplianceScanCleanup, wrap(TypeComplianceScanCleanup, NewComplianceScanCleanupHandler(db, opts.PoolCache, log)))
	mux.Handle(TypePatchRunCleanup, wrap(TypePatchRunCleanup, NewPatchRunCleanupHandler(db, opts.PoolCache, log, opts.GetPatchRunStallTimeoutMin).WithEmitter(opts.Emit)))
	mux.Handle(TypeAgentReportsCleanup, wrap(TypeAgentReportsCleanup, NewAgentReportsCleanupHandler(db, opts.PoolCache, log, opts.GetAgentReportsRetentionDays)))
	mux.Handle(TypePackageStatsRefresh, wrap(TypePackageStatsRefresh, NewPackageStatsRefreshHandler(db, opts.PoolCache, log)))
	mux.Handle(TypeSSGUpdateCheck, wrap(TypeSSGUpdateCheck, NewSSGUpdateCheckHandler(registry, db, opts.PoolCache, opts.QueueClient, opts.SSGContentDir, log)))
	mux.Handle(TypeSSGUpgrade, wrap(TypeSSGUpgrade, NewSSGUpgradeHandler(registry, db, opts.PoolCache, log)))
	complianceStore := store.NewComplianceStore(&hostctx.DBResolver{Default: db})
	var integrationStatusStore *store.IntegrationStatusStore
	if opts.RDB != nil {
		integrationStatusStore = store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: opts.RDB})
	}
	mux.Handle(TypeRunScan, wrap(TypeRunScan, NewRunScanHandler(registry, db, opts.PoolCache, complianceStore, integrationStatusStore, log)))
	mux.Handle(TypeInstallComplianceTools, wrap(TypeInstallComplianceTools, NewInstallComplianceToolsHandler(registry, db, opts.PoolCache, opts.RDB, opts.RedisCache, log)))
	patchRunsStore := store.NewPatchRunsStore(&hostctx.DBResolver{Default: db})
	runPatch := NewRunPatchHandler(registry, patchRunsStore, opts.PoolCache, opts.QueueClient, log).WithGuard(opts.PatchGuard).WithEmitter(opts.Emit).WithDefaultDB(db)
	mux.Handle(TypeRunPatch, wrap(TypeRunPatch, runPatch))
	mux.Handle(TypeAdvanceRunSteps, wrap(TypeAdvanceRunSteps, NewRunStepsHandler(db, opts.PoolCache, registry, runPatch, opts.Emit, log)))
	rebootHost := NewRebootHostHandler(registry, db, opts.PoolCache, opts.QueueClient, opts.Emit, log)
	rebootHost.enabled = opts.RebootsEnabled
	mux.Handle(TypeRebootHost, wrap(TypeRebootHost, rebootHost))
	mux.Handle(TypeLicenseSweep, wrap(TypeLicenseSweep, NewLicenseSweepHandler(db, opts.PoolCache, opts.LicenseSweep, opts.QueueClient, log)))
	mux.Handle(TypeLicenseRefresh, wrap(TypeLicenseRefresh, NewLicenseRefreshHandler(db, opts.PoolCache, opts.LicenseRefresh)))
	accountLink := NewAccountLinkHandler(db, opts.PoolCache, opts.AccountLink, schedQueue, log)
	for _, typ := range []string{TypeAccountLinkSweep, TypeAccountLinkOutbox, TypeAccountLinkContext} {
		mux.Handle(typ, wrap(typ, accountLink))
	}
	mux.Handle(TypeMetricsSend, wrap(TypeMetricsSend, NewMetricsSendHandler(db, opts.PoolCache, opts.ServerVersion, log)))
	for _, t := range moduleTasks {
		mux.Handle(t.Type, wrap(t.Type, t.Handler(opts)))
	}
	return mux
}

// packageStatsRefreshUniqueWindow is the asynq uniqueness TTL for the
// scheduled mv_package_stats refresh.
//
// It must be LONGER than the 2-minute cron interval, not shorter. asynq
// releases the uniqueness lock as soon as the task finishes, so a healthy
// refresh (sub-second to a couple of seconds) never suppresses the next tick
// regardless of TTL. The TTL only matters in the case it exists to bound: a
// refresh still running when the next tick fires. With a TTL under the cron
// interval the lock would already have expired by then and the tick would
// enqueue anyway, which is precisely the pile-up this is meant to prevent.
// 3 minutes gives a comfortable margin over the 2-minute schedule.
const packageStatsRefreshUniqueWindow = 3 * time.Minute

const (
	updateThresholdUniqueWindow = 2 * time.Minute
	updateThresholdRetention    = 24 * time.Hour
)

// minutesToCron converts an interval in minutes to a cron expression.
// For intervals that divide evenly into 60, it uses */N syntax.
// For other intervals, it falls back to the most frequent safe schedule.
func minutesToCron(minutes int) string {
	if minutes <= 0 {
		minutes = 1
	}
	if minutes >= 60 {
		hours := minutes / 60
		if hours >= 24 {
			return fmt.Sprintf("0 */%d * * *", 24)
		}
		return fmt.Sprintf("0 */%d * * *", hours)
	}
	if 60%minutes == 0 {
		return fmt.Sprintf("*/%d * * * *", minutes)
	}
	// For non-divisor intervals, use the nearest lower divisor
	for _, d := range []int{30, 20, 15, 10, 5, 3, 2, 1} {
		if d <= minutes {
			return fmt.Sprintf("*/%d * * * *", d)
		}
	}
	return "* * * * *"
}

// NewScheduler creates a scheduler with periodic tasks registered.
// If db is non-nil, the host_down check interval is read from alert_config at startup.
// The update threshold monitor ticks every minute and applies each context's own intervals.
func NewScheduler(opts asynq.RedisClientOpt, db *database.DB, log *slog.Logger) (*asynq.Scheduler, error) {
	scheduler := asynq.NewScheduler(opts, nil)

	// Resolve configurable intervals from alert_config, falling back to defaults.
	ctx := context.Background()
	hostDownInterval := 5 // default: every 5 minutes
	if db != nil {
		hostDownInterval = alerts.CheckIntervalMinutes(ctx, db, "host_down", hostDownInterval)
	}

	hostStatusTask := asynq.NewTask(TypeHostStatusMonitor, nil)
	if _, err := scheduler.Register(minutesToCron(hostDownInterval), hostStatusTask, asynq.Queue(QueueHostStatus), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	alertCleanupTask := asynq.NewTask(TypeAlertCleanup, nil)
	if _, err := scheduler.Register("0 3 * * *", alertCleanupTask, asynq.Queue(QueueAlertCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	sessionCleanupTask := asynq.NewTask(TypeSessionCleanup, nil)
	if _, err := scheduler.Register("0 * * * *", sessionCleanupTask, asynq.Queue(QueueSessionCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	orphanedRepoTask := asynq.NewTask(TypeOrphanedRepoCleanup, nil)
	if _, err := scheduler.Register("0 2 * * *", orphanedRepoTask, asynq.Queue(QueueOrphanedRepoCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	orphanedPkgTask := asynq.NewTask(TypeOrphanedPkgCleanup, nil)
	if _, err := scheduler.Register("0 3 * * *", orphanedPkgTask, asynq.Queue(QueueOrphanedPkgCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	dockerInvTask := asynq.NewTask(TypeDockerInvCleanup, nil)
	if _, err := scheduler.Register("0 4 * * *", dockerInvTask, asynq.Queue(QueueDockerInvCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	systemStatsTask := asynq.NewTask(TypeSystemStatistics, nil)
	if _, err := scheduler.Register("*/30 * * * *", systemStatsTask, asynq.Queue(QueueSystemStatistics), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	versionUpdateTask := asynq.NewTask(TypeVersionUpdateCheck, nil)
	if _, err := scheduler.Register("0 0 * * *", versionUpdateTask, asynq.Queue(QueueVersionUpdateCheck), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	// Hourly, not daily: the handler ends scans running over three hours, and a
	// daily sweep left them holding the host's Run Scan button for most of a day.
	complianceScanTask := asynq.NewTask(TypeComplianceScanCleanup, nil)
	if _, err := scheduler.Register("0 * * * *", complianceScanTask, asynq.Queue(QueueComplianceScanCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	policySchedulerTask := asynq.NewTask(TypePolicyScheduler, nil)
	if _, err := scheduler.Register("* * * * *", policySchedulerTask, asynq.Queue(QueuePolicyScheduler), asynq.MaxRetry(0), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	runStepsTask := asynq.NewTask(TypeAdvanceRunSteps, nil)
	if _, err := scheduler.Register("* * * * *", runStepsTask, asynq.Queue(QueuePatching), asynq.MaxRetry(0), asynq.Unique(runStepsUniqueWindow)); err != nil {
		return nil, err
	}

	hypervisorTask := asynq.NewTask(TypeHypervisorMatch, nil)
	if _, err := scheduler.Register("23 * * * *", hypervisorTask, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(1)); err != nil {
		return nil, err
	}

	patchRunCleanupTask := asynq.NewTask(TypePatchRunCleanup, nil)
	if _, err := scheduler.Register("*/10 * * * *", patchRunCleanupTask, asynq.Queue(QueuePatchRunCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	// Agent Activity (update_history) retention sweep. Daily at 02:00 — co-located
	// with orphan-repo cleanup so all the "delete old rows" sweeps fire in one
	// quiet window.
	agentReportsCleanupTask := asynq.NewTask(TypeAgentReportsCleanup, nil)
	if _, err := scheduler.Register("0 2 * * *", agentReportsCleanupTask, asynq.Queue(QueueAgentReportsCleanup), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	// Package stats matview refresh. Every 2 minutes — drives the
	// Packages list page's per-package counters. Worst-case staleness
	// on screen = this interval. REFRESH CONCURRENTLY produces brief
	// row-level locks rather than a full table lock so this does not
	// block readers.
	//
	// asynq.Unique bounds the queue: on a large install a refresh can take
	// longer than the 2-minute cron interval, and without a uniqueness window
	// every tick would enqueue another one behind the running job until the
	// queue (and the DB) is saturated with redundant refreshes. See
	// packageStatsRefreshUniqueWindow for why the window deliberately exceeds
	// the cron interval rather than sitting under it.
	packageStatsRefreshTask := asynq.NewTask(TypePackageStatsRefresh, nil)
	if _, err := scheduler.Register("*/2 * * * *", packageStatsRefreshTask,
		asynq.Queue(QueuePackageStatsRefresh),
		asynq.Unique(packageStatsRefreshUniqueWindow),
		asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	ssgUpdateTask := asynq.NewTask(TypeSSGUpdateCheck, nil)
	if _, err := scheduler.Register("0 5 * * *", ssgUpdateTask, asynq.Queue(QueueSSGUpdateCheck), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	updateThresholdTask := asynq.NewTask(TypeUpdateThresholdMonitor, nil)
	if _, err := scheduler.Register("* * * * *", updateThresholdTask,
		asynq.Queue(QueueUpdateThresholdMonitor),
		asynq.Unique(updateThresholdUniqueWindow),
		asynq.MaxRetry(0),
		asynq.Retention(updateThresholdRetention)); err != nil {
		return nil, err
	}

	metricsSendTask := asynq.NewTask(TypeMetricsSend, nil)
	calendarMaintainTask := asynq.NewTask(TypeCalendarMaintain, nil)
	if _, err := scheduler.Register("30 1 * * *", calendarMaintainTask, asynq.Queue(QueueCalendar), asynq.MaxRetry(0), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}
	licenseSweepTask := asynq.NewTask(TypeLicenseSweep, nil)
	if _, err := scheduler.Register("*/15 * * * *", licenseSweepTask, asynq.Queue(QueueLicense), asynq.Unique(14*time.Minute), asynq.MaxRetry(0), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}
	if _, err := scheduler.Register("0 6 * * *", metricsSendTask, asynq.Queue(QueueMetricsSend), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}
	if err := registerModuleSchedules(scheduler); err != nil {
		return nil, err
	}

	// Scheduled reports use event-driven enqueue (self-chaining after each run).
	// This hourly fallback catches any reports missed during restarts or edge cases.
	dispatchReports := asynq.NewTask(TypeScheduledReportsDispatch, nil)
	if _, err := scheduler.Register("0 * * * *", dispatchReports, asynq.Queue(QueueScheduledReports), asynq.Retention(AutomationRetention)); err != nil {
		return nil, err
	}

	log.Info("scheduler: registered all automation tasks",
		"host_down_interval_min", hostDownInterval,
	)
	return scheduler, nil
}

// RehydrateScheduledReports enqueues delayed tasks for all enabled scheduled reports.
// Call this at startup so that event-driven report chains are seeded after a restart.
func RehydrateScheduledReports(qc *asynq.Client, defaultDB *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) {
	if qc == nil || defaultDB == nil {
		return
	}
	ctx := context.Background()
	rehydrateDB := func(d *database.DB, host string) {
		now := time.Now()
		// Use a far-future cutoff to get ALL enabled reports with a next_run_at.
		rows, err := d.Queries.ListScheduledReportsDue(ctx, pgtime.From(now.Add(365*24*time.Hour)))
		if err != nil {
			if log != nil {
				log.Error("rehydrate scheduled reports: list failed", "error", err)
			}
			return
		}
		for _, r := range rows {
			runAt := r.NextRunAt.Time
			if !r.NextRunAt.Valid || runAt.Before(now) {
				// Compute actual next cron time instead of running immediately,
				// to avoid spurious duplicate runs on every restart.
				tz := r.Timezone
				if tz == "" {
					tz = "UTC"
				}
				if next, nerr := notifications.NextCronRun(r.CronExpr, tz, now); nerr == nil {
					runAt = next
				} else {
					runAt = now
				}
			}
			if err := EnqueueScheduledReportAt(qc, r.ID, host, runAt); err != nil {
				if log != nil {
					log.Error("rehydrate scheduled reports: enqueue failed", "report_id", r.ID, "error", err)
				}
			}
		}
		if log != nil && len(rows) > 0 {
			log.Info("rehydrate scheduled reports", "host", host, "count", len(rows))
		}
	}
	rehydrateDB(defaultDB, "")
	onceForEachContext(ctx, poolCache, func(_ context.Context, d *database.DB, host string) { rehydrateDB(d, host) })
}
