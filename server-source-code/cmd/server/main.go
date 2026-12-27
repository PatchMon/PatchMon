package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/PatchMon/PatchMon/server-source-code/ee"
	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/calendar"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logger"
	"github.com/PatchMon/PatchMon/server-source-code/internal/migrate"
	"github.com/PatchMon/PatchMon/server-source-code/internal/monitor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/redis"
	"github.com/PatchMon/PatchMon/server-source-code/internal/server"
	"github.com/PatchMon/PatchMon/server-source-code/internal/ssgcontent"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
)

// fatal writes to stderr as well because slog discards everything when ENABLE_LOGGING is false.
func fatal(log *slog.Logger, msg string, err error) {
	_, _ = fmt.Fprintf(os.Stderr, "[fatal] %s: %v\n", msg, err)
	log.Error(msg, "error", err)
	os.Exit(1)
}

func licenceDatabase(db *database.DB, ctxRegistry *hostctx.Registry, workspaces *hostctx.Workspaces) database.DBProvider {
	var licDB database.DBProvider = db
	if ctxRegistry != nil {
		licDB = &hostctx.DBResolver{Default: db}
	}
	if workspaces != nil {
		licDB = workspaces.NormalDB(db)
	}
	return licDB
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "account-link" {
		os.Exit(accountLinkCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "upgrade-contexts" {
		os.Exit(upgradeContextsCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && (os.Args[1] == "licences" || os.Args[1] == "licenses") {
		os.Exit(licencesCommand(frontendFS, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "agent-files" {
		os.Exit(util.AgentFilesCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	warnIgnoredArgument(os.Args[1:], os.Stderr)
	cfg, err := config.Load()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "[fatal] config: %v\n", err)
		os.Exit(1)
	}

	netguard.Configure(cfg.BlockPrivateOutbound, cfg.RegistryDatabaseURL != "")

	// Bootstrap logger (env-only) for migrations and pre-DB errors
	bootstrapLog := logger.New(logger.Config{
		Enabled:    cfg.EnableLogging,
		Level:      cfg.LogLevel,
		JSONFormat: cfg.Env == "production",
	})
	bootstrapSlog := bootstrapLog.With("version", cfg.Version, "port", cfg.Port)

	ctx := context.Background()

	startupWait := database.WaitOptions{
		Attempts:       cfg.DBConnMaxAttempts,
		Interval:       time.Duration(cfg.DBConnWaitInterval) * time.Second,
		AttemptTimeout: time.Duration(cfg.DBConnectTimeout) * time.Second,
		Log:            bootstrapSlog,
		Stderr:         os.Stderr,
	}
	dbWait := startupWait
	dbWait.Name = "database"
	if err := database.WaitForDatabase(ctx, migrate.EnsureSSLMode(cfg.DatabaseURL), dbWait); err != nil {
		fatal(bootstrapSlog, "startup", err)
	}

	if err := migrate.Run(cfg.DatabaseURL, bootstrapSlog); err != nil {
		fatal(bootstrapSlog, "migrations failed", err)
	}

	db, err := database.NewDB(ctx, cfg)
	if err != nil {
		fatal(bootstrapSlog, "database", err)
	}
	defer db.Close()

	// Resolve config (env -> DB -> default) and create real logger
	settingsStore := store.NewSettingsStore(db)
	settings, _ := settingsStore.GetFirst(ctx)
	resolved := config.ResolveConfig(ctx, cfg, settings)

	log := logger.New(logger.Config{
		Enabled:    resolved.EnableLogging,
		Level:      resolved.LogLevel,
		JSONFormat: cfg.Env == "production",
	})
	slog := log.With("version", cfg.Version, "port", cfg.Port)

	slog.Info("database connected")
	if cfg.BlockPrivateOutbound {
		slog.Info("outbound connections to private addresses are refused", "setting", "OUTBOUND_BLOCK_PRIVATE_ADDRESSES")
	}
	database.LogPolicyUpgradeNotes(ctx, db, slog)

	warnOidcSuperadminLockoutRisk(ctx, cfg, settingsStore, store.NewUsersStore(db), slog)
	warnDBPoolUndersized(ctx, cfg, store.NewHostsStore(db), slog)

	rdb := redis.NewClient()
	redisAddr := rdb.Options().Addr
	slog.Info("connecting to redis", "addr", redisAddr, "db", rdb.Options().DB)
	redisWait := startupWait
	redisWait.Name = "redis"
	if redisWait.AttemptTimeout <= 0 {
		redisWait.AttemptTimeout = database.DefaultAttemptTimeout
	}
	redisWait.Log = slog
	if err := database.WaitUntilReady(ctx, redisWait, func(ctx context.Context) error { return redis.Ping(ctx, rdb) }, redis.IsPermanentError); err != nil {
		fatal(slog, "redis "+redisAddr, err)
	}
	defer func() { _ = redis.Close(rdb) }()
	slog.Info("redis connected", "addr", redisAddr)

	var ctxRegistry *hostctx.Registry
	var poolCache *hostctx.PoolCache
	var redisCache *hostctx.RedisCache
	if cfg.RegistryDatabaseURL != "" {
		hostctx.EnableMultiContextChecks()

		// Poll interval is a failsafe - the primary path for registry updates is the
		// immediate reload webhook (POST /api/v1/internal/reload-registry-map) triggered
		// by the provisioner after every context create/update/delete.
		ctxRegistry, err = hostctx.NewRegistry(ctx, cfg.RegistryDatabaseURL, 60*time.Second, slog)
		if err != nil {
			fatal(slog, "context registry", err)
		}
		defer ctxRegistry.Close()
		poolCache = hostctx.NewPoolCache(ctxRegistry, cfg, cfg.HostCacheTTLMin, slog)
		redisCache = hostctx.NewRedisCache(ctxRegistry, rdb, cfg.HostCacheTTLMin, slog)
		slog.Info("multi-host mode enabled", "registry_poll_interval", "60s")
	}
	workspaces, err := hostctx.StartWorkspaces(ctx, cfg, hostctx.Main{DB: db, Origins: resolved.CORSOrigin}, ee.WorkspaceSource(db, cfg), slog)
	if err != nil {
		fatal(slog, "workspaces", err)
	}
	if workspaces != nil {
		poolCache = workspaces.Pools()
		redisCache = hostctx.NewRedisCache(nil, rdb, cfg.HostCacheTTLMin, slog)
		if !cfg.MSPWorkspacesEnabled {
			_, _ = fmt.Fprintf(os.Stderr, "[warn] %s\n", hostctx.WorkspacesStayOn)
		}
		slog.Info("this server has workspaces", "active", len(poolCache.ListHosts()))
	}

	enc, encErr := util.NewEncryption()
	if encErr != nil {
		fatal(slog, "encryption key (set AI_ENCRYPTION_KEY, SESSION_SECRET or DATABASE_URL)", encErr)
	}
	if w := util.WeakKeyWarning(); w != "" {
		const msg = "weak encryption key: secrets already stored with it stay readable, and changing it makes them unreadable until they are re-entered"
		_, _ = fmt.Fprintf(os.Stderr, "[warn] %s (%s)\n", msg, w)
		slog.Warn(msg, "reason", w)
	}

	licKeyring, licErr := license.CompiledKeyring()
	if licErr != nil {
		fatal(slog, "licence keyring", licErr)
	}
	licDB := licenceDatabase(db, ctxRegistry, workspaces)
	licSvc := license.NewService(store.NewLicenseStore(licDB), licKeyring, ctxRegistry, license.ConfigFromEnv(cfg.AdminMode, ctxRegistry != nil, cfg.Version), slog)
	licSvc.SetDeps(license.Deps{Enc: enc, Audit: store.NewAuditLogsStore(licDB)})
	licSvc.ServeWorkspaces(workspaces, ee.WorkspaceUsage(db, workspaces, slog))
	ee.Register(licSvc)
	if ctxRegistry == nil {
		go handler.CarryOverHostKeys(ctx, store.NewHostsStore(db), "", slog)
		go licSvc.LoadEnvFile(hostctx.WithDB(hostctx.WithMain(ctx, workspaces), db))
	}

	linkSvc := accountlink.NewService(accountlink.ConfigFrom(cfg, ctxRegistry), store.NewAccountLinkStore(licDB), licSvc, store.NewAuditLogsStore(licDB), enc,
		&hostctx.RedisResolver{Default: rdb}, slog)
	var linkWorker queue.AccountLinkWorker
	if linkSvc.Enabled() && ctxRegistry != nil {
		linkWorker = linkSvc
	}
	if cfg.AccountLinkURL != "" {
		slog.Warn("ACCOUNT_LINK_URL is set: the account link uses a portal meant for test servers", "url", cfg.AccountLinkURL)
	}

	registry := agentregistry.New()
	// Enable distributed registry if Redis is available. Use POD_ID env var or hostname.
	podID := os.Getenv("POD_ID")
	if podID == "" {
		if hn, err := os.Hostname(); err == nil && hn != "" {
			podID = hn
		} else {
			podID = "unknown-pod"
		}
	}
	if rdb != nil {
		if err := registry.EnableDistributed(ctx, rdb, podID); err != nil {
			slog.Error("enable distributed registry", "error", err)
		} else {
			slog.Info("distributed registry enabled", "pod_id", podID)
		}
	}
	queueOpts := queue.RedisOpts()
	queueClient := queue.NewClient(queueOpts)
	defer func() { _ = queueClient.Close() }()
	licSvc.SetHostsRemovedHook(queue.NewHypervisorMatchRequest(rdb, redisCache, queueClient, slog))

	queueInspector := asynq.NewInspector(queueOpts)
	defer func() { _ = queueInspector.Close() }()

	queueWorkers := queue.NewWorkers(queueOpts)
	notifyEmit := notifications.NewEmitter(queueClient, rdb, slog)
	// Re-resolve patch-run stall timeout per sweep so DB edits take effect on
	// the next 10-min cron tick without requiring a server restart. Falls
	// back to the env-loaded value if the DB read fails.
	getPatchRunStallTimeoutMin := func() int {
		s, err := settingsStore.GetFirst(context.Background())
		if err != nil {
			return cfg.PatchRunStallTimeoutMin
		}
		r := config.ResolveConfig(context.Background(), cfg, s)
		return r.PatchRunStallTimeoutMin
	}
	// Same closure shape for the Agent Activity retention sweep — operators
	// can edit AGENT_REPORTS_RETENTION_DAYS via Settings → Environment and
	// the next daily sweep picks up the change.
	getAgentReportsRetentionDays := func() int {
		s, err := settingsStore.GetFirst(context.Background())
		if err != nil {
			return cfg.AgentReportsRetentionDays
		}
		r := config.ResolveConfig(context.Background(), cfg, s)
		return r.AgentReportsRetentionDays
	}
	warnIfSSGContentUnusable(cfg.SSGContentDir, slog)

	schedDB := &hostctx.DBResolver{Default: db}
	schedPatching := handler.NewSchedulerPatchingHandler(schedDB, cfg, queueClient, queueInspector, notifyEmit, slog).WithReadiness(handler.NewGuestReadiness(schedDB, registry))
	rebootsCheck := handler.RebootsEnabledCheck(store.NewSettingsStore(schedDB))
	rebootsEnabled := handler.RebootsEnabledFunc(store.NewSettingsStore(schedDB))
	policySweep := func(ctx context.Context, d *database.DB, contextHost, onlyHost string) error {
		res, err := policysched.Sweep(ctx, d, contextHost, onlyHost, policysched.Deps{
			CreateRun: schedPatching.CreatePolicyRun, OrgTimezone: schedPatching.PolicySchedulerOrgTimezone, RebootsEnabled: rebootsEnabled, Log: slog,
			HostOnline: func(apiID, contextHost string) bool { return schedulerHostOnline(registry, apiID, contextHost) },
			HostConnectedAt: func(apiID, contextHost string) (time.Time, bool) {
				return schedulerHostConnectedAt(registry, apiID, contextHost)
			},
			HostCapability: func(apiID, contextHost, capability string) bool {
				return schedulerHostCapability(registry, apiID, contextHost, capability)
			},
			RolloutHalted: func(ctx context.Context, rolloutID, policyName, reason string) {
				queue.EmitRolloutHalted(ctx, notifyEmit, d, contextHost, rolloutID, policyName, reason)
			},
		})
		if res.Created > 0 || res.Failures > 0 {
			slog.Info("policy scheduler", "context", contextHost, "fired", res.Fired, "created", res.Created, "skipped", res.Skipped, "failures", res.Failures)
		}
		return err
	}
	applyHosts := handler.NewHostsHandler(store.NewHostsStore(schedDB), store.NewHostGroupsStore(schedDB), store.NewSettingsStore(schedDB), queueClient, registry,
		store.NewIntegrationStatusStore(&hostctx.RedisResolver{Default: rdb}), store.NewPendingConfigStore(schedDB), schedDB, notifyEmit).
		WithQueueInspector(queueInspector).WithPolicies(store.NewPoliciesStore(schedDB)).WithAudit(store.NewAuditLogsStore(schedDB)).WithDefaultRedis(rdb)
	if queueClient != nil {
		applyHosts.WithApplyQueue(queueClient)
	}
	calendarGen := calendar.NewGenerator(store.NewCalendarStore(schedDB), func(ctx context.Context, tz *string) string {
		return config.ResolveTimezone(tz, handler.ContextConfig(ctx, cfg))
	}, slog)
	calendarRebuild := func(ctx context.Context, _ *database.DB, full, ifMissing bool) error {
		rebuild := calendarGen.Rebuild
		if ifMissing {
			rebuild = func(ctx context.Context, _ bool) (calendar.RebuildStats, error) { return calendarGen.FirstBuild(ctx) }
		}
		stats, err := rebuild(ctx, full)
		if cool, ok := errors.AsType[*calendar.RebuildCooldownError](err); ok {
			return &queue.CalendarRebuildLater{After: cool.RetryAfter}
		}
		if errors.Is(err, store.ErrCalendarRebuildBusy) {
			return &queue.CalendarRebuildLater{After: 10 * time.Second}
		}
		if err == nil && !stats.Skipped {
			slog.Debug("calendar rebuild", "context", hostctx.TenantHostKey(ctx), "full", stats.Full, "sets_added", stats.Sets,
				"sets_updated", stats.SetsUpdated, "sets_deleted", stats.SetsDeleted, "cost_rows", stats.Cost, "windows", stats.Windows, "reports", stats.Reports)
		}
		return err
	}
	queueMux := queue.Mux(queue.MuxOpts{
		Registry:                     registry,
		DB:                           db,
		RDB:                          rdb,
		RedisCache:                   redisCache,
		PoolCache:                    poolCache,
		QueueClient:                  queueClient,
		ServerVersion:                cfg.Version,
		SSGContentDir:                cfg.SSGContentDir,
		Log:                          slog,
		Emit:                         notifyEmit,
		Enc:                          enc,
		GetPatchRunStallTimeoutMin:   getPatchRunStallTimeoutMin,
		GetAgentReportsRetentionDays: getAgentReportsRetentionDays,
		LicenseSweep:                 licSvc.Sweep,
		LicenseRefresh:               licSvc.RefreshIfDue,
		AccountLink:                  linkWorker,
		PolicySweep:                  policySweep,
		PendingApply:                 applyHosts.RunPendingApply,
		CalendarRebuild:              calendarRebuild,
		RebootsEnabled:               rebootsCheck,
		ClosedWindow:                 schedPatching.ClosedWindow,
		PatchGuard: func(ctx context.Context, hostID string) string {
			h, err := store.NewHostsStore(&hostctx.DBResolver{Default: db}).GetByID(ctx, hostID)
			if err != nil || h == nil {
				return ""
			}
			return handler.PatchLicenceRefusal(ctx, h)
		},
	})
	if err := queueWorkers.Start(queueMux); err != nil {
		slog.Error("queue workers", "error", err)
	} else {
		slog.Info("queue workers started")
	}

	scheduler, err := queue.NewScheduler(queueOpts, db, slog)
	if err != nil {
		slog.Error("scheduler init", "error", err)
	} else {
		if linkWorker != nil {
			if err := queue.ScheduleAccountLink(scheduler); err != nil {
				slog.Error("account link schedule", "error", err)
			}
		}
		go func() {
			if err := scheduler.Run(); err != nil {
				slog.Error("scheduler", "error", err)
			}
		}()
		slog.Info("scheduler started")
	}
	if task, err := queue.NewCalendarFirstBuildsTask(); err == nil {
		if _, err := queueClient.Enqueue(task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
			slog.Warn("calendar: could not queue first builds", "error", err)
		}
	}

	// Seed event-driven scheduled report chains so reports fire at their next_run_at.
	go queue.RehydrateScheduledReports(queueClient, db, poolCache, slog)
	go queue.WarnRefusedMailDestinations(ctx, db, poolCache, enc, slog)

	// Fire an SSG update check shortly after startup so agents are notified
	// of new SSG content immediately after a server deployment, rather than
	// waiting for the next daily 5 AM scheduled run.
	go func() {
		time.Sleep(30 * time.Second)
		ssgTask := asynq.NewTask(queue.TypeSSGUpdateCheck, nil)
		if _, err := queueClient.Enqueue(ssgTask, asynq.Queue(queue.QueueSSGUpdateCheck)); err != nil {
			slog.Debug("startup ssg-update-check enqueue skipped", "error", err)
		} else {
			slog.Info("startup ssg-update-check enqueued")
		}
	}()

	// Refresh the package stats matview shortly after startup so the
	// Packages page reflects up-to-date counters after every deploy
	// rather than waiting up to 2 minutes for the next scheduled run.
	go func() {
		time.Sleep(15 * time.Second)
		t := asynq.NewTask(queue.TypePackageStatsRefresh, nil)
		if _, err := queueClient.Enqueue(t, asynq.Queue(queue.QueuePackageStatsRefresh)); err != nil {
			slog.Debug("startup package-stats-refresh enqueue skipped", "error", err)
		} else {
			slog.Info("startup package-stats-refresh enqueued")
		}
	}()

	httpHandler, internalHandler := server.NewRouters(ctx, cfg, db, rdb, registry, queueClient, queueInspector, ctxRegistry, poolCache, redisCache, notifyEmit, slog, frontendFS, licSvc, linkSvc)

	var memstatsCancel context.CancelFunc
	if cfg.EnablePprof {
		memstatsCtx, cancel := context.WithCancel(context.Background())
		memstatsCancel = cancel
		go monitor.StartMemStats(memstatsCtx, slog, cfg.MemstatsIntervalSec)
		slog.Info("pprof enabled", "memstats_interval_sec", cfg.MemstatsIntervalSec)
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           httpHandler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// WriteTimeout is 0 (unlimited) intentionally: the chi Timeout middleware
		// (30s) handles request deadlines at the handler level. A non-zero
		// WriteTimeout would kill WebSocket, SSE, and long-poll connections before
		// the handler middleware can send a proper timeout response.
		WriteTimeout: 0,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		slog.Info("server listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			fatal(slog, "server", err)
		}
	}()

	var internalSrv *http.Server
	switch {
	case internalHandler != nil && cfg.InternalListenAddr != "":
		internalSrv = &http.Server{Addr: cfg.InternalListenAddr, Handler: internalHandler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
		go func() {
			slog.Info("internal listener", "addr", internalSrv.Addr)
			if err := internalSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				fatal(slog, "internal listener", err)
			}
		}()
	case internalHandler != nil:
		slog.Warn("LICENSE_DELIVERY_SECRET is set but INTERNAL_LISTEN_ADDR is not; platform licence delivery is off")
	case cfg.InternalListenAddr != "":
		slog.Warn("INTERNAL_LISTEN_ADDR is set but the internal listener is off; it needs a usable LICENSE_DELIVERY_SECRET (at least 32 characters, not REGISTRY_RELOAD_SECRET) and a context registry")
	}

	// Profiling listens on its own loopback-only port. See internal/server/pprof.go.
	var pprofSrv *http.Server
	if cfg.EnablePprof {
		pprofSrv = server.NewPprofServer(cfg.PprofPort)
		go func() {
			slog.Info("pprof listening", "addr", pprofSrv.Addr)
			if err := pprofSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				slog.Error("pprof server", "error", err)
			}
		}()
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("shutting down")

	upgradesStopped := make(chan struct{})
	go func() {
		defer close(upgradesStopped)
		stopCtx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
		defer cancel()
		if err := poolCache.StopUpgrades(stopCtx); err != nil {
			slog.Error("a context database upgrade is still running", "error", err)
		}
	}()

	// Stop accepting new jobs and wait for in-flight jobs to finish.
	// Shutdown before HTTP server so agents can still report results during drain.
	if scheduler != nil {
		scheduler.Shutdown()
		slog.Info("scheduler stopped")
	}
	queueWorkers.Shutdown()
	slog.Info("queue workers stopped")

	if memstatsCancel != nil {
		memstatsCancel()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var internalDone chan struct{}
	if internalSrv != nil {
		internalDone = make(chan struct{})
		go func() {
			defer close(internalDone)
			if err := internalSrv.Shutdown(shutdownCtx); err != nil {
				slog.Error("internal listener shutdown", "error", err)
			}
		}()
	}
	if pprofSrv != nil {
		if err := pprofSrv.Shutdown(shutdownCtx); err != nil {
			slog.Error("pprof shutdown", "error", err)
		}
	}

	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("shutdown", "error", err)
	}
	if internalDone != nil {
		<-internalDone
	}
	<-upgradesStopped
	slog.Info("server stopped")
}

// warnIfSSGContentUnusable surfaces an SSG content directory the server cannot
// serve from, at startup. Agents have no source for this content other than the
// server, so a directory that is empty, unreadable, or holds datastreams whose
// release cannot be determined silently disables compliance content updates
// fleet-wide. Better to say so in the logs than to let operators find out from
// stale SSG versions weeks later.
func warnIfSSGContentUnusable(dir string, log *slog.Logger) {
	if dir == "" {
		log.Warn("SSG content directory is not configured; compliance content updates are unavailable", "env", "SSG_CONTENT_DIR")
		return
	}

	// Load-bearing despite the discarded result: Files reports nil for an
	// unreadable directory and for an empty one alike, and those want different
	// warnings.
	if _, err := os.ReadDir(dir); err != nil {
		log.Warn("SSG content directory is unreadable; compliance content updates are unavailable", "dir", dir, "error", err)
		return
	}

	// Deliberately the same view of the directory the serving code takes, so this
	// check cannot pass on content the handlers would not recognise.
	if len(ssgcontent.Files(dir)) == 0 {
		log.Warn("SSG content directory contains no datastream files; compliance content updates are unavailable", "dir", dir)
		return
	}

	// Datastreams alone are not enough: everything downstream keys off the
	// release they belong to, so content whose version cannot be resolved is
	// content agents will never be offered.
	if ssgcontent.Version(dir) == "" {
		log.Warn("SSG content version could not be determined; compliance content updates are unavailable", "dir", dir)
	}
}
