package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"time"

	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/ai"
	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientip"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/mcpserver"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	redisconn "github.com/PatchMon/PatchMon/server-source-code/internal/redis"
	"github.com/PatchMon/PatchMon/server-source-code/internal/sshproxy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/swagger"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	redisclient "github.com/redis/go-redis/v9"
	httpSwagger "github.com/swaggo/http-swagger"
)

// apiTimeout is a var so a test can shorten it.
var apiTimeout = 30 * time.Second

// NewRouter creates the HTTP router with all routes and middleware.
// frontendFS is the embedded frontend static files (static/frontend/dist); pass nil to disable SPA serving.
func NewRouter(ctx context.Context, cfg *config.Config, db *database.DB, rdb *redisclient.Client, registry *agentregistry.Registry, queueClient *asynq.Client, queueInspector *asynq.Inspector, ctxRegistry *hostctx.Registry, poolCache *hostctx.PoolCache, redisCache *hostctx.RedisCache, notifyEmit *notifications.Emitter, log *slog.Logger, frontendFS fs.FS, lic *license.Service) http.Handler {
	public, _ := NewRouters(ctx, cfg, db, rdb, registry, queueClient, queueInspector, ctxRegistry, poolCache, redisCache, notifyEmit, log, frontendFS, lic, nil)
	return public
}

// NewRouters builds the public router and, with a context registry and LICENSE_DELIVERY_SECRET, the platform-only internal router (nil otherwise).
func NewRouters(ctx context.Context, cfg *config.Config, db *database.DB, rdb *redisclient.Client, registry *agentregistry.Registry, queueClient *asynq.Client, queueInspector *asynq.Inspector, ctxRegistry *hostctx.Registry, poolCache *hostctx.PoolCache, redisCache *hostctx.RedisCache, notifyEmit *notifications.Emitter, log *slog.Logger, frontendFS fs.FS, lic *license.Service, links *accountlink.Service) (http.Handler, http.Handler) {
	r := chi.NewRouter()

	var dbProvider database.DBProvider = &hostctx.DBResolver{Default: db}
	// Licence checks and cached settings are shared by every user, so they never read a client user's connection.
	normalDB := dbProvider
	if poolCache == nil {
		normalDB = db
	}
	workspaces := poolCache.Workspaces()
	if workspaces != nil {
		normalDB = hostctx.NormalDB(db)
		ctx = hostctx.WithMain(ctx, workspaces)
	}

	// Build a RedisResolver so stores always call .RDB(ctx) for per-context isolation.
	redisResolver := &hostctx.RedisResolver{Default: rdb}
	settingsStore := store.NewSettingsStore(dbProvider)
	settings, _ := settingsStore.GetFirst(ctx)
	resolved := config.ResolveConfig(ctx, cfg, settings)
	if err := middleware.ValidateOrigins(resolved.CORSOrigin); err != nil && log != nil {
		log.Warn("CORS_ORIGIN contains an entry that is not an origin", "error", err)
	}

	r.Use(middleware.RequestID())
	r.Use(middleware.Recovery(log))
	if workspaces != nil {
		r.Use(workspaces.Middleware(db, rdb))
	} else if poolCache != nil {
		r.Use(hostctx.Middleware(ctxRegistry, poolCache, redisCache, db, rdb, cfg.RegistryReloadSecret))
	} else {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := hostctx.WithDB(r.Context(), db)
				ctx = hostctx.WithRedis(ctx, rdb)
				next.ServeHTTP(w, r.WithContext(ctx))
			})
		})
	}
	originResolver := corsOriginResolver(ctxRegistry)
	if workspaces != nil {
		originResolver = workspaceOrigin
	}
	r.Use(middleware.CORS(resolved.CORSOrigin, originResolver))
	if resolved.TrustProxy {
		// Resolve the client IP from X-Forwarded-For before anything that keys
		// on it (rate limiting, API auth, login lockout, audit logging). Must
		// not use chi's RealIP: it takes the leftmost entry, which is whatever
		// the client sent, so callers could pick their own rate-limit bucket.
		trustedProxies, invalid := clientip.ParseTrustedProxies(resolved.TrustedProxyRanges)
		if len(invalid) > 0 && log != nil {
			// slog quotes string values, so a malformed entry cannot break the
			// log line. These come from the operator's env, not from requests.
			log.Warn("ignoring invalid TRUSTED_PROXY_RANGES entries",
				"entries", strings.Join(invalid, ", "))
		}
		r.Use(middleware.RealIP(trustedProxies, log))
	}
	// Note: chi's Timeout middleware is NOT applied globally because it conflicts with
	// WebSocket/SSE routes (hijacked connections). It writes a 503 to a
	// hijacked ResponseWriter causing "WriteHeader on hijacked connection".
	// Instead, timeout is applied per-group below, skipping WS routes.

	usersStore := store.NewUsersStore(dbProvider)
	permissionsStore := store.NewPermissionsStore(dbProvider)

	dashboardPrefsStore := store.NewDashboardPreferencesStore(dbProvider)

	enc, encErr := util.NewEncryption()
	if encErr != nil && log != nil {
		log.Error("encryption unavailable: secret settings cannot be saved", "error", encErr)
	}
	signInPolicy := handler.SignInPolicy(cfg, enc)
	usersStore.WithSignInPolicy(signInPolicy).WithFirstUserRule(handler.FirstUserRule(cfg, ctxRegistry != nil || cfg.RegistryDatabaseURL != ""))
	settingsStore.WithSignInPolicy(signInPolicy)
	if lic == nil {
		kr, _ := license.CompiledKeyring()
		lic = license.NewService(store.NewLicenseStore(normalDB), kr, ctxRegistry, license.ConfigFromEnv(cfg.AdminMode, ctxRegistry != nil, cfg.Version), log)
		lic.SetDeps(license.Deps{Enc: enc, Audit: store.NewAuditLogsStore(normalDB)})
	}
	// For a service whose caller left this out: each workspace would use a licence of its own.
	lic.ServeWorkspaces(workspaces)

	// `resolved` above is read once from the default database; this resolves
	// each context's own settings per request.
	cfgResolver := hostctx.NewConfigResolver(cfg, resolved, store.NewSettingsStore(normalDB).GetFirst)

	var tfaLockout *store.TfaLockoutStore
	var loginLockout *store.LoginLockoutStore
	if rdb != nil {
		tfaLockout = store.NewTfaLockoutStore(redisResolver, cfgResolver, resolved.MaxTfaAttempts, resolved.TfaLockoutDurationMin)
	}
	if rdb != nil {
		loginLockout = store.NewLoginLockoutStore(redisResolver, cfgResolver, resolved.MaxLoginAttempts, resolved.LockoutDurationMin)
	}
	releaseNotesAcceptanceStore := store.NewReleaseNotesAcceptanceStore(dbProvider)
	trustedDevicesStore := store.NewTrustedDevicesStore(dbProvider)
	tfaReplay := store.NewTfaReplayStore(redisResolver)
	auditLogsStore := store.NewAuditLogsStore(dbProvider)
	authHandler := handler.NewAuthHandler(cfg, resolved, usersStore, store.NewSessionsStore(dbProvider), trustedDevicesStore, settingsStore, tfaLockout, loginLockout, store.NewPendingLoginStore(redisResolver), releaseNotesAcceptanceStore, dbProvider, notifyEmit, log).WithPermissions(permissionsStore).WithConfigResolver(cfgResolver).WithTfaReplay(tfaReplay).WithAudit(auditLogsStore)
	var oidcHandler *handler.OidcHandler
	if rdb != nil {
		oidcResolved, _ := config.ResolveOidcConfig(ctx, cfg, settingsStore.GetFirst)
		clientSecret, ok := handler.OidcClientSecret(oidcResolved, enc)
		if !ok && log != nil {
			log.Warn(handler.OidcSecretUnreadableWarning)
		}
		valid := oidcResolved.Enabled && oidcResolved.IssuerURL != "" && oidcResolved.ClientID != "" && clientSecret != "" && oidcResolved.RedirectURI != ""
		if oidcResolved.ConfiguredViaEnv && !valid && (oidcResolved.IssuerURL != "" || oidcResolved.ClientID != "" || clientSecret != "" || oidcResolved.RedirectURI != "") {
			if log != nil {
				log.Warn("OIDC is partially configured via env vars but SSO is disabled; set all of OIDC_ISSUER_URL, OIDC_CLIENT_ID, OIDC_CLIENT_SECRET, OIDC_REDIRECT_URI (or OIDC_ENABLED=true) to enable SSO")
			}
		}
		var oidcClient *oidc.Client
		var resolvedPtr *config.ResolvedOidcConfig
		if valid {
			resolvedPtr = &oidcResolved
			c, _ := oidc.NewClient(ctx, oidc.Config{
				IssuerURL:    oidcResolved.IssuerURL,
				ClientID:     oidcResolved.ClientID,
				ClientSecret: clientSecret,
				RedirectURI:  oidcResolved.RedirectURI,
				Scopes:       oidcResolved.Scopes,
			})
			oidcClient = c
			if log != nil {
				source := "database settings"
				if oidcResolved.ConfiguredViaEnv {
					source = "environment variables"
				}
				log.Info("OIDC SSO enabled; provider discovery is deferred to the first login attempt",
					"issuer", oidcResolved.IssuerURL,
					"client_id", oidcResolved.ClientID,
					"source", source)
			}
		}
		oidcHandler = handler.NewOidcHandler(cfg, resolvedPtr, resolved, oidcClient, valid, store.NewOidcSessionStore(redisResolver), usersStore, authHandler, settingsStore, enc, log).WithLicense(lic)
		authHandler.WithLocalAuthPolicy(oidcHandler)
	}
	var portalHandler *handler.PortalHandoffHandler
	if rdb != nil {
		portalHandler = handler.NewPortalHandoffHandler(cfg, resolved, store.NewPortalHandoffStore(redisResolver), store.NewOidcSessionStore(redisResolver), usersStore, settingsStore, authHandler, log)
		oidcHandler.WithPortalHandoff(portalHandler)
	}
	var accountLinkHandler *handler.AccountLinkHandler
	if portalHandler != nil && links != nil {
		accountLinkHandler = handler.NewAccountLinkHandler(links, portalHandler, store.NewPortalHandoffStore(redisResolver), usersStore,
			store.NewSessionsStore(dbProvider), permissionsStore, auditLogsStore, ctxRegistry != nil, log)
		portalHandler.WithAccountLink(accountLinkHandler)
	}
	logPortalHandoffConfig(cfg, ctxRegistry != nil, log)
	var discordHandler *handler.DiscordHandler
	if rdb != nil {
		discordHandler = handler.NewDiscordHandler(cfg, resolved, settingsStore, usersStore, store.NewDiscordSessionStore(redisResolver), dashboardPrefsStore, authHandler, enc, log)
	}
	tfaHandler := handler.NewTfaHandler(usersStore, store.NewSessionsStore(dbProvider), trustedDevicesStore, dbProvider, notifyEmit, log).WithPasswordChecks(authHandler)
	trustedDevicesHandler := handler.NewTrustedDevicesHandler(trustedDevicesStore, log)
	userPrefsHandler := handler.NewUserPreferencesHandler(usersStore)
	settingsHandler := handler.NewSettingsHandlerWithConfig(settingsStore, usersStore, enc, registry, cfg.AssetsDir, cfg, resolved).WithEvictors(cfgResolver, oidcHandler).
		WithAudit(store.NewAuditLogsStore(dbProvider))
	// Registered here so every per-context cache exists and can be evicted.
	if poolCache != nil && workspaces == nil && cfg.RegistryReloadSecret != "" {
		r.Post("/internal/reload-tenant", hostctx.ReloadHandler(poolCache, redisCache, cfg.RegistryReloadSecret, cfgResolver, oidcHandler, lic))
	}

	permissionsHandler := handler.NewPermissionsHandler(permissionsStore).WithAudit(auditLogsStore)
	licenseHandler := handler.NewLicenseHandler(lic, settingsStore, permissionsStore, log).WithUsers(usersStore).WithConfig(cfg)
	usersHandler := handler.NewUsersHandler(usersStore, store.NewSessionsStore(dbProvider), trustedDevicesStore, permissionsStore, settingsStore, resolved, cfg, dbProvider, notifyEmit, log).WithConfigResolver(cfgResolver).WithTfaReset(tfaLockout, auditLogsStore, tfaReplay).WithPasswordChecks(authHandler)
	hostsStore := store.NewHostsStore(dbProvider).WithSeatPolicy(lic)
	agentRefusals := store.NewAgentRefusalStore(redisResolver)
	agentGate := handler.NewAgentGate(agentRefusals).Middleware
	lic.SetReadOnlyHooks(agentRefusals, handler.DisconnectReadOnlyAgents(registry))
	workingHost := handler.RefuseReadOnlyHost(hostsStore)
	billingHandler := handler.NewBillingHandler(cfg, log)
	metricsHandler := handler.NewMetricsHandler(settingsStore, hostsStore, cfg)
	hostGroupsStore := store.NewHostGroupsStore(dbProvider)
	var integrationStatusStore *store.IntegrationStatusStore
	if rdb != nil {
		integrationStatusStore = store.NewIntegrationStatusStore(redisResolver)
	}
	pendingConfigStore := store.NewPendingConfigStore(dbProvider)
	policyResolver := policy.NewResolver(store.NewPoliciesStore(dbProvider))
	vulnFlips := handler.NewVulnScanFlips(policyResolver)
	policyGuard := handler.NewPolicyGuard(permissionsStore).WithAudit(store.NewAuditLogsStore(dbProvider))
	if queueClient != nil && queue.HasModuleTask(queue.TypePolicyVulnScan) {
		vulnFlips.SetQueue(queueClient)
	}
	vulnFlips.UseStore(store.NewPoliciesStore(dbProvider))
	vulnFlips.UseRegistry(registry)
	scanIntervals := handler.NewScanIntervals(dbProvider, registry)
	if queueClient != nil {
		scanIntervals.WithQueue(queueClient)
	}
	vulnFlips.UseScanIntervals(scanIntervals)
	settingsHandler.WithPolicies(store.NewPoliciesStore(dbProvider), permissionsStore, store.NewAuditLogsStore(dbProvider), vulnFlips)
	hostsHandler := handler.NewHostsHandler(hostsStore, hostGroupsStore, settingsStore, queueClient, registry, integrationStatusStore, pendingConfigStore, dbProvider, notifyEmit).WithQueueInspector(queueInspector).WithVulnScanFlips(vulnFlips).WithPolicyGuard(policyGuard).WithPolicies(store.NewPoliciesStore(dbProvider)).WithAudit(store.NewAuditLogsStore(dbProvider))
	hostsHandler.WithDefaultRedis(rdb)
	hostsHandler.WithScanIntervals(scanIntervals)
	if queueClient != nil {
		hostsHandler.WithApplyQueue(queueClient)
	}
	packagesHandler := handler.NewPackagesHandler(store.NewPackagesStore(dbProvider))
	repositoriesHandler := handler.NewRepositoriesHandler(store.NewRepositoriesStore(dbProvider))
	dockerStore := store.NewDockerStore(dbProvider)
	dashboardStore := store.NewDashboardStore(dbProvider)
	agentActivityStore := store.NewAgentActivityStore(dbProvider)
	dashboardHandler := handler.NewDashboardHandler(
		dashboardStore,
		hostsStore,
		store.NewPackagesStore(dbProvider),
		usersStore,
		dockerStore,
		agentActivityStore,
		queueInspector,
	).WithConnectedAgents(registry).WithPolicies(dbProvider)
	rebootAvail := handler.NewRebootAvailability(permissionsStore, handler.RebootsEnabledFunc(settingsStore), nil)
	if registry != nil {
		rebootAvail = handler.NewRebootAvailability(permissionsStore, handler.RebootsEnabledFunc(settingsStore), registry)
	}
	dashboardHandler.WithRebootAvailability(rebootAvail)
	attentionHandler := handler.NewAttentionHandler(store.NewAttentionStore(dbProvider), permissionsStore, settingsStore, log).WithPolicies(policyResolver)
	if registry != nil {
		attentionHandler.WithConnectedAgents(registry)
	}
	hostsHandler.WithRebootAvailability(rebootAvail)
	var loopQueue handler.PendingApplyEnqueuer
	if queueClient != nil {
		loopQueue = queueClient
	}
	loopNotes := handler.NewCoordinationLoopNotifier(store.NewCoordinationStore(dbProvider), loopQueue)
	hostsHandler.WithCoordinationLoops(loopNotes)
	hostGroupsHandler := handler.NewHostGroupsHandler(hostGroupsStore, hostsStore).WithVulnScanFlips(vulnFlips).WithPolicyGuard(policyGuard).
		WithCoordinationLoops(loopNotes)
	dashboardPrefsHandler := handler.NewDashboardPreferencesHandler(dashboardPrefsStore)
	dockerHandler := handler.NewDockerHandler(dockerStore, registry)
	reportStore := store.NewReportStore(dbProvider)
	integrationsHandler := handler.NewIntegrationsHandler(hostsStore, store.NewDockerStore(dbProvider), integrationStatusStore, dbProvider, notifyEmit, reportStore, store.NewJobHistoryStore(dbProvider)).WithScannerAutoInstall(queueClient, queueInspector).WithScanIntervals(scanIntervals)
	complianceStore := store.NewComplianceStore(dbProvider)
	complianceHandler := handler.NewComplianceHandler(complianceStore, hostsStore, registry, queueClient, queueInspector, integrationStatusStore, cfg.SSGContentDir, notifyEmit, reportStore).WithJobHistory(store.NewJobHistoryStore(dbProvider))
	autoEnrollmentStore := store.NewAutoEnrollmentStore(dbProvider)
	securityEvents := handler.NewSecurityEvents(dbProvider, notifyEmit, log)
	autoEnrollmentHandler := handler.NewAutoEnrollmentHandler(autoEnrollmentStore, hostGroupsStore, hostsStore, settingsStore, registry, log, cfg).WithPolicyGuard(policyGuard).
		WithCoordinationLoops(loopNotes).WithPermissions(permissionsStore).WithAudit(auditLogsStore).WithModules(apiModuleReason(lic)).WithSecurityEvents(securityEvents)

	var bootstrapStore *store.BootstrapStore
	var sshTicketStore *store.SshTicketStore
	if rdb != nil && enc != nil {
		bootstrapStore = store.NewBootstrapStore(redisResolver, enc)
	}
	if rdb != nil {
		sshTicketStore = store.NewSshTicketStore(redisResolver)
	}
	guestReadiness := handler.NewGuestReadiness(dbProvider, registry)
	policiesHandler := handler.NewPoliciesHandler(store.NewPoliciesStore(dbProvider), policyResolver, store.NewAuditLogsStore(dbProvider)).WithVulnScanFlips(vulnFlips).WithPermissions(permissionsStore).WithReadiness(guestReadiness)
	hostRebootsHandler := handler.NewHostRebootsHandler(store.NewHostRebootsStore(dbProvider), hostsStore, queueClient, notifyEmit, log).WithAgents(registry).
		WithRebootsEnabled(handler.RebootsEnabledFunc(settingsStore)).WithRebootEndHook(hostsHandler.DeliverOnCheckin)
	if queueInspector != nil {
		hostRebootsHandler.WithTaskInspector(queueInspector)
	}
	installHandler := handler.NewInstallHandler(hostsStore, settingsStore, bootstrapStore, reportStore, log).WithLicense(lic).WithReboots(hostRebootsHandler).WithAudit(store.NewAuditLogsStore(dbProvider)).WithVulnScanFlips(vulnFlips).WithCheckinHook(hostsHandler.DeliverOnCheckin).WithNotifier(notifyEmit, dbProvider).WithScanIntervals(scanIntervals)
	hypervisorsStore := store.NewHypervisorsStore(dbProvider)
	hypervisorMatcher := handler.NewHypervisorMatcher(hypervisorsStore, queueClient, redisResolver)
	installHandler.WithHypervisorLinks(hypervisorsStore, hypervisorMatcher)
	hypervisorsHandler := handler.NewHypervisorsHandler(hypervisorsStore, hostsStore, permissionsStore, registry).WithMatcher(hypervisorMatcher).WithGuestJobs(store.NewGuestSnapshotsStore(dbProvider), queueClient)
	if queueClient != nil {
		installHandler.WithPolicyScheduler(queueClient)
	}
	sshProxySessions := sshproxy.NewSessions()
	terminalConns := handler.NewTerminalConns()
	outputStreams := handler.NewTerminalConns()
	usersHandler.WithTerminalConns(terminalConns).WithOutputStreams(outputStreams)
	authHandler.WithTerminalConns(terminalConns)
	permissionsHandler.WithTerminalConns(terminalConns, log)
	if poolCache != nil {
		poolCache.OnReplaced(func(old *hostctx.Entry) {
			if registry != nil {
				registry.CloseScope(old.Host)
			}
			terminalConns.CloseContext(old, handler.TerminalCloseSessionEnded)
		})
	}
	if workspaces != nil {
		workspaces.OnStop(func(old *hostctx.Entry) {
			for _, e := range []hostctx.HostEvictor{cfgResolver, oidcHandler, lic} {
				e.EvictHost(old.Host)
			}
			if registry != nil {
				registry.CloseScope(old.Host)
			}
			terminalConns.CloseContext(old, handler.TerminalCloseSessionEnded)
			outputStreams.CloseContext(old, handler.TerminalCloseSessionEnded)
		})
	}
	alertsStore := store.NewAlertsStore(dbProvider)
	alertConfigStore := store.NewAlertConfigStore(dbProvider)
	var sshTerminalWSHandler *handler.SshTerminalWSHandler
	// Patch run store is needed by the agent-disconnect handler (to mark
	// in-flight runs as agent_disconnected) so it must be constructed before
	// the AgentWSHandler is wired up.
	patchRunsStore := store.NewPatchRunsStore(dbProvider)
	var agentWsHandler *handler.AgentWSHandler
	agentOpts := []handler.AgentWSHandlerOption{
		handler.WithCurrentContext(poolCache.Current),
		handler.WithLostScans(complianceStore),
		handler.WithOnAgentDisconnect(handler.ChainOnAgentDisconnect(scanIntervals.Disconnected, handler.NewAgentDisconnectHandler(dbProvider, hostsStore, patchRunsStore, registry, notifyEmit, log))),
		handler.WithOnAgentConnect(handler.ChainOnAgentConnect(handler.NewAgentConnectHandler(dbProvider, queueClient, queueInspector, integrationStatusStore, notifyEmit, log), vulnFlips.Reconnected, scanIntervals.Connected, hostsHandler.DeliverOnReconnect, hostRebootsHandler.DeliverOnReconnect)),
	}
	if sshTicketStore != nil {
		sshTerminalWSHandler = handler.NewSshTerminalWSHandler(
			sshTicketStore, hostsStore, usersStore, store.NewSessionsStore(dbProvider), permissionsStore,
			registry, sshProxySessions, log,
		).WithTerminalConns(terminalConns).WithCurrentContext(poolCache.Current)
		agentWsHandler = handler.NewAgentWSHandler(
			hostsStore, registry, sshTerminalWSHandler.HandleAgentMessage,
			agentOpts...,
		)
	} else {
		agentWsHandler = handler.NewAgentWSHandler(
			hostsStore, registry, nil,
			agentOpts...,
		)
	}
	wsStatusHandler := handler.NewWSStatusHandler(registry, hostsStore)
	var sshTicketHandler *handler.SshTicketHandler
	if sshTicketStore != nil {
		sshTicketHandler = handler.NewSshTicketHandler(sshTicketStore, hostsStore, dbProvider, notifyEmit)
	}

	// Alerts/reporting
	alertsHandler := handler.NewAlertsHandler(alertsStore, alertConfigStore, dbProvider)
	agentVersionHandler := handler.NewAgentVersionHandler(log)
	alertConfigHandler := handler.NewAlertConfigHandler(alertConfigStore)
	notificationsHandler := handler.NewNotificationsHandler(dbProvider, enc, notifyEmit, resolved, cfg, settingsStore, queueClient)
	automationHandler := handler.NewAutomationHandler(queueInspector, queueClient, registry, settingsStore, alertConfigStore).WithConfig(cfg)
	apiHostsHandler := handler.NewApiHostsHandler(hostsStore, hostGroupsStore, dbProvider, dashboardStore, queueInspector)

	patchPoliciesStore := store.NewPatchPoliciesStore(dbProvider)
	patchAssignmentsStore := store.NewPatchPolicyAssignmentsStore(dbProvider)
	patchExclusionsStore := store.NewPatchPolicyExclusionsStore(dbProvider)
	patchingHandler := handler.NewPatchingHandler(patchRunsStore, patchPoliciesStore, patchAssignmentsStore, patchExclusionsStore, hostsStore, settingsStore, cfg, queueClient, queueInspector, notifyEmit, log).WithReboots(hostRebootsHandler).WithPermissions(permissionsStore).WithAudit(store.NewAuditLogsStore(dbProvider)).WithPolicies(policyResolver).WithReadiness(guestReadiness).WithRunEndHook(hostsHandler.DeliverOnCheckin)
	// Wire up the live patch-run stream hub and the agent WebSocket registry
	// for the stop-run endpoint. Kept as optional dependencies so unrelated
	// call-sites don't need to thread them.
	hostRebootsHandler.WithClientWindow(patchingHandler)
	dashboardHandler.WithClientWindow(patchingHandler)
	patchingHandler.SetStreamDependencies(patchstream.NewHub(), registry)
	patchingHandler.WithOutputStreams(outputStreams, store.NewSessionsStore(dbProvider))
	installHandler.WithPostPatch(patchingHandler)
	windowsUpdatesHandler := handler.NewWindowsUpdatesHandler(hostsStore, dbProvider)

	aiSvc := ai.NewService(enc)
	aiHandler := handler.NewAIHandler(settingsStore, aiSvc, enc, redisResolver)
	releaseNotesHandler := handler.NewReleaseNotesHandler()
	releaseNotesAcceptanceHandler := handler.NewReleaseNotesAcceptanceHandler(releaseNotesAcceptanceStore, log)
	marketingHandler := handler.NewMarketingHandler()
	searchStore := store.NewSearchStore(dbProvider)
	searchHandler := handler.NewSearchHandler(searchStore, permissionsStore)
	communityHandler := handler.NewCommunityHandler(cfg)
	calendarStore := store.NewCalendarStore(dbProvider)
	var calendarRebuild *handler.CalendarRebuildNotifier
	if queueClient != nil {
		calendarRebuild = handler.NewCalendarRebuildNotifier(queueClient, log)
	}
	calendarHandler := handler.NewCalendarHandler(calendarStore, usersStore, permissionsStore, settingsStore, auditLogsStore, lic, cfg, log).WithRebuild(calendarRebuild)

	r.Get("/health", healthHandler(db, rdb))
	serverStatusHandler := handler.NewServerStatusHandler(cfg, db, rdb, settingsStore)

	var mcp *mcpserver.Server
	if cfg.MCPEnabled {
		mc, err := mcpserver.ParseConfig(cfg.MCPIssuerURL, cfg.MCPSecret, cfg.MCPClients, cfg.MCPCIMDTrustedPrefixes)
		if err != nil {
			log.Error("MCP configuration invalid; endpoints disabled", "error", err)
		} else if mcp, err = mcpserver.New(mc, dbProvider, log); err != nil {
			log.Error("MCP initialization failed", "error", err)
			mcp = nil
		}
	}
	if mcp != nil {
		mcp.SetPatchExecutor(patchingHandler)
		mcp.SetEvents(securityEvents)
		mcp.SetPatchExplainer(handler.NewPatchExplainer(dbProvider, patchingHandler))
		mcp.SetPolicies(policyResolver)
		if registry != nil {
			mcp.SetConnectedAgents(registry)
		}
		mcp.SetLicence(func(ctx context.Context) bool { return lic.Has(ctx, mcpserver.ModuleKey) == license.ModuleActive })
		mcp.SetMultiContext(poolCache != nil)
		browserAuth := chi.Chain(middleware.AuthWithSessionCheck(cfg, store.NewSessionsStore(dbProvider), cfgResolver, log), middleware.ClientScope(clientscope.Installed(), normalDB)).Handler
		r.Group(func(r chi.Router) {
			r.Use(middleware.HSTS(resolved.EnableHSTS))
			r.Use(middleware.Timeout(30 * time.Second))
			r.Get("/.well-known/openid-configuration", mcpserver.NotFound)
			r.Get("/.well-known/openid-configuration/*", mcpserver.NotFound)
			r.Get("/.well-known/oauth-authorization-server/*", mcpserver.NotFound)
			r.Get("/.well-known/oauth-protected-resource/*", mcpserver.NotFound)
			r.HandleFunc("/oauth/register", mcpserver.NotFound)
			r.HandleFunc("/register", mcpserver.NotFound)
			r.HandleFunc("/oauth/*", mcpserver.NotFound)
			r.Group(func(r chi.Router) {
				r.Use(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral))
				r.Use(mcp.Gate)
				r.Get("/.well-known/oauth-authorization-server", mcp.Metadata)
				r.Get("/.well-known/oauth-protected-resource/mcp", mcp.ResourceMetadata)
				r.Get("/.well-known/oauth-protected-resource", mcp.ResourceMetadata)
			})
			r.Group(func(r chi.Router) {
				r.Use(middleware.RateLimitFixed(redisResolver, "oauth", cfg.MCPOAuthRateLimitMax, time.Duration(cfg.MCPOAuthRateLimitWindowMs)*time.Millisecond))
				r.Use(mcp.Gate)
				r.Use(mcpserver.BoundOAuthInput)
				r.Method(http.MethodGet, "/oauth/authorize", mcp.AuthorizationEntry(browserAuth))
				r.Method(http.MethodPost, "/oauth/authorize", mcp.AuthorizationEntry(browserAuth))
				r.Post("/oauth/token", mcp.Token)
				r.Post("/oauth/revoke", mcp.Revoke)
			})
			r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral), mcp.Gate).Handle("/mcp", http.HandlerFunc(mcp.MCP))
		})
	}
	if accountLinkHandler != nil {
		mountSupportTransfers(r, accountLinkHandler, redisResolver, permissionsStore,
			middleware.HSTS(resolved.EnableHSTS),
			middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral),
			middleware.AuthWithSessionCheck(cfg, store.NewSessionsStore(dbProvider), cfgResolver, log),
			middleware.ClientScope(clientscope.Installed(), normalDB))
	}
	// Outside /api/v1 and its time limit, which a reasoning model can miss. Nothing is inherited here.
	r.Group(func(r chi.Router) {
		r.Use(middleware.HSTS(resolved.EnableHSTS))
		r.Use(middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return min(rc.JSONBodyLimitBytes, 256<<10) }))
		r.Use(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral))
		r.Use(middleware.AuthWithSessionCheck(cfg, store.NewSessionsStore(dbProvider), cfgResolver, log))
		r.Use(middleware.ClientScope(clientscope.Installed(), normalDB))
		r.Use(calendarRebuild.AfterWrite)
		r.Use(jsonlimit.Answer)
		r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/api/v1/ai/test", aiHandler.TestConnection)
		r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Post("/api/v1/ai/assist", aiHandler.Assist)
		r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Post("/api/v1/ai/complete", aiHandler.Complete)
	})
	r.Route("/api/v1", func(r chi.Router) {
		r.Use(middleware.HSTS(resolved.EnableHSTS))
		r.Use(middleware.ShortAgentID)
		r.Use(middleware.Timeout(apiTimeout))
		r.Use(middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.JSONBodyLimitBytes }))
		small := middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return min(rc.JSONBodyLimitBytes, 64<<10) })
		notInternal := func(w http.ResponseWriter, _ *http.Request) {
			handler.JSON(w, http.StatusNotFound, map[string]string{"error": "Not found", "code": "not_found"})
		}
		r.Post("/internal/license/key", notInternal)
		r.Post("/internal/license/refresh", notInternal)
		// Internal: registry reload (provisioner calls after creating context)
		if ctxRegistry != nil && cfg.RegistryReloadSecret != "" {
			r.Post("/internal/reload-registry-map", hostctx.RegistryReloadHandler(ctxRegistry, cfg.RegistryReloadSecret))
		}
		// Note: /api/v1/internal/migrate-tenant is intentionally registered
		// at the router root (above) rather than inside this /api/v1 group,
		// because the group's 30s Timeout middleware would defeat the handler's
		// 10-minute migration bound.
		// OpenAPI spec (public, for Swagger UI and tooling)
		r.Get("/openapi.json", swagger.ServeSpec)

		// Agent install endpoints (API key auth via headers, no session)
		r.Get("/hosts/install", installHandler.ServeInstall)
		r.Get("/hosts/remove", installHandler.ServeRemove)
		r.Get("/hosts/agent/version", installHandler.ServeAgentVersion)
		r.Get("/hosts/agent/download", installHandler.ServeAgentDownload)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.AgentPingBodyLimitBytes })).Post("/hosts/ping", installHandler.ServePing)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.AgentUpdateBodyLimitBytes })).Post("/hosts/update", installHandler.ServeUpdate)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(*config.ResolvedConfig) int64 { return hypervisor.MaxInventoryBytes })).Post("/hosts/guests", hypervisorsHandler.ReceiveInventory)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(*config.ResolvedConfig) int64 { return handler.MaxGuestJobResult })).Post("/hosts/guest-jobs/{jobId}/result", hypervisorsHandler.JobResult)
		r.With(small).Post("/hosts/bootstrap/exchange", installHandler.BootstrapExchange)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.AgentPingBodyLimitBytes })).Post("/hosts/reenrolment-notice", hostsHandler.ReenrolmentNotice)
		r.With(agentGate).Get("/hosts/integrations", integrationsHandler.AgentGetIntegrationStatus)
		// Per host, not per address: many hosts behind one address may send at the same time.
		r.With(middleware.RateLimitByKey(redisResolver, "docker-data-ip", 3000, time.Minute, middleware.ClientIPKey), middleware.RateLimitByKey(redisResolver, "docker-data", 30, time.Minute, agentHostRateKey), agentGate).Post("/integrations/docker", integrationsHandler.ReceiveDockerData)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.AgentUpdateBodyLimitBytes })).Post("/integrations/docker/image-checks", integrationsHandler.ReceiveDockerImageChecks)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate).Post("/hosts/integration-status", integrationsHandler.ReceiveIntegrationStatus)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate, middleware.BodyLimitFor(cfgResolver, func(rc *config.ResolvedConfig) int64 { return rc.ComplianceBodyLimitBytes })).Post("/compliance/scans", complianceHandler.ReceiveScans)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate).Get("/compliance/ssg-version", complianceHandler.AgentSSGVersion)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate).Get("/compliance/ssg-content/{filename}", complianceHandler.SSGContent)
		modDeps := ModuleDeps{DB: dbProvider, Permissions: permissionsStore, Hosts: hostsStore, License: lic, Registry: registry, Queue: queueClient, AgentLimit: chi.Chain(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), agentGate).Handler, Log: log, Redis: redisResolver, MultiContext: ctxRegistry != nil, Workspaces: workspaces, VulnScanGate: policyResolver}
		modDeps.Users = usersHandler
		for _, m := range moduleRoutes {
			if m.Agent != nil {
				m.Agent(r, modDeps)
			}
		}
		// Patching agent output (API key auth)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent)).Post("/patching/runs/{id}/output", patchingHandler.ServePatchOutput)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent)).Post("/patching/runs/{id}/items", patchingHandler.ServePatchItems)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), small).Post("/hosts/reboots/{rebootId}/status", hostRebootsHandler.AgentStatus)
		// Auto-enrollment (public, token in headers for enroll, query params for script)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent), calendarRebuild.AfterWrite, small).Post("/auto-enrollment/enroll", autoEnrollmentHandler.Enroll)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAgent)).Get("/auto-enrollment/script", autoEnrollmentHandler.ServeScript)
		// Feed secret in the path: inside context resolution, outside session auth. Do not move under the auth group.
		r.With(
			middleware.RateLimitByKey(redisResolver, "calendar-feed-ip", 600, time.Hour, middleware.ClientIPKey),
			middleware.RateLimitByKey(redisResolver, "calendar-feed", 120, time.Hour, calendarFeedRateKey),
		).Get("/calendar-feed/{feedId}/{secret}.ics", calendarHandler.ServeFeed)
		// Agent WebSocket (GET with Upgrade: websocket)
		r.With(agentGate).Get("/agents/ws", agentWsHandler.ServeWS)
		// SSH terminal WebSocket (ticket auth via query param).
		if sshTerminalWSHandler != nil {
			r.Get("/ssh-terminal/{hostId}", sshTerminalWSHandler.ServeWS)
		}

		r.Get("/auth/signup-enabled", authHandler.SignupEnabled)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth), small).Post("/auth/login", authHandler.Login)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth), small).Post("/auth/verify-tfa", authHandler.VerifyTfa)
		// Unauthenticated by design: it authenticates itself with the refresh_token
		// cookie, and the caller reaches it precisely because its access token has
		// expired.
		r.With(middleware.RequireSameOrigin, middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth)).Post("/auth/refresh", authHandler.Refresh)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth), small, jsonlimit.Answer).Post("/auth/setup-admin", authHandler.SetupAdmin)
		// Reachable with an expired access token: Logout falls back to the refresh_token cookie.
		r.With(middleware.RequireSameOrigin, middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral), middleware.OptionalAuth(cfg)).Post("/auth/logout", authHandler.Logout)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth), small, jsonlimit.Answer).Post("/auth/signup", authHandler.Signup)
		if oidcHandler != nil {
			r.Get("/auth/oidc/config", oidcHandler.Config)
			r.Get("/auth/oidc/login", oidcHandler.Login)
			r.Get("/auth/oidc/callback", oidcHandler.Callback)
			r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth)).Get("/auth/oidc/link", oidcHandler.PendingLink)
			r.With(middleware.RequireSameOrigin, middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth), small).Post("/auth/oidc/link", oidcHandler.ConfirmPendingLink)
			r.With(middleware.OptionalAuth(cfg)).Get("/auth/oidc/logout", oidcHandler.Logout)
		} else {
			// Redis unavailable: still serve the config endpoint so the frontend
			// can show the SSO button based on env/DB configuration.
			r.Get("/auth/oidc/config", oidcConfigWithoutRedis(cfg, settingsStore, enc))
		}
		// Public by design: each refuses with 404 unless the request carries a registry entry and the hand-off keys are set.
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral)).Get("/auth/portal/config", portalHandler.Config)
		r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth)).Get("/auth/portal/login", portalHandler.Login)
		r.With(middleware.RequireSameOrigin, middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitAuth)).Post("/auth/portal/callback", portalHandler.Callback)
		if discordHandler != nil {
			r.Get("/auth/discord/config", discordHandler.Config)
			r.Get("/auth/discord/login", discordHandler.Login)
			r.Get("/auth/discord/callback", discordHandler.Callback)
		}
		r.Get("/settings/server-url", settingsHandler.GetServerURL)
		r.Get("/settings/current-url", settingsHandler.GetCurrentURL)
		r.Get("/settings/login-settings", settingsHandler.GetLoginSettings)
		r.With(small).Post("/marketing/subscribe", marketingHandler.Subscribe)
		r.Get("/community/links", communityHandler.GetLinks)
		r.Get("/settings/logos/{type}", settingsHandler.GetLogo)
		r.Get("/settings/update-interval", installHandler.ServeUpdateInterval)

		// Scoped API (Basic Auth with auto_enrollment_tokens, integration_type "api")
		r.Route("/api", func(r chi.Router) {
			r.Use(middleware.ApiAuth(autoEnrollmentStore, redisResolver, log))
			r.Use(calendarRebuild.AfterWrite)
			r.Use(jsonlimit.Answer)
			r.Use(small)
			api := middleware.NewApiRoutes(r, dbProvider, redisResolver, usersStore, permissionsStore, auditLogsStore, clientscope.Installed())
			reads := handler.NewAPIReadsHandler(dbProvider)
			mountAPIRoutes(api, apiHandlers{
				hosts: apiHostsHandler.WithScopeCheck(api.Refused), reads: reads, workingHost: workingHost,
				writes:   handler.NewAPIWritesHandler(reads, hostsHandler, hostGroupsHandler, complianceHandler, alertsHandler, dockerHandler, patchingHandler, hostRebootsHandler, usersStore, api.May),
				policies: policiesHandler,
			})
			for _, m := range moduleRoutes {
				if m.API == nil {
					continue
				}
				gated := api
				if lic != nil {
					gated = api.Behind(lic.RequireModule(m.APIModule))
				}
				m.API(gated, modDeps)
			}
		})

		// GetHomepage widget API (Basic Auth with auto_enrollment_tokens, integration_type "gethomepage")
		gethomepageHandler := handler.NewGetHomepageHandler(dashboardStore)
		r.Route("/gethomepage", func(r chi.Router) {
			r.Use(middleware.ApiAuthForIntegration(autoEnrollmentStore, store.IntegrationTypeGetHomepage, log))
			r.Get("/stats", gethomepageHandler.Stats)
			r.Get("/health", gethomepageHandler.Health)
		})

		r.Group(func(r chi.Router) {
			r.Use(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitGeneral))
			r.Use(middleware.AuthWithSessionCheck(cfg, store.NewSessionsStore(dbProvider), cfgResolver, log))
			r.Use(middleware.ClientScope(clientscope.Installed(), normalDB))
			r.Use(calendarRebuild.AfterWrite)
			r.Use(jsonlimit.Answer)
			// Swagger UI - JWT protected, documents integration API endpoints only
			r.Get("/api-docs", func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
			})
			r.Get("/api-docs/*", httpSwagger.Handler(
				httpSwagger.URL("/api/v1/openapi.json"),
			))
			r.Get("/release-notes/{version}", releaseNotesHandler.GetByVersion)
			r.Post("/release-notes-acceptance/accept", releaseNotesAcceptanceHandler.Accept)
			r.Get("/auth/profile", authHandler.Profile)
			r.Put("/auth/profile", authHandler.UpdateProfile)
			r.Post("/auth/subscribe-newsletter", authHandler.SubscribeNewsletter)
			// Multi-context info: returns user + tenant (modules) for frontend feature flagging.
			r.Get("/me/context", authHandler.MeContext)
			r.Get("/license/entitlements", licenseHandler.Entitlements)
			r.With(middleware.RequirePermission("can_use_support", permissionsStore)).Get("/license/support", licenseHandler.Support)
			r.Route("/license", func(r chi.Router) {
				r.Use(middleware.RequirePermission("can_manage_license", permissionsStore))
				r.Get("/status", licenseHandler.Status)
				r.Get("/request-file", licenseHandler.RequestFile)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-reach", 120, time.Hour)).Get("/reach", licenseHandler.Reach)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-activate", 10, time.Hour)).Post("/activate", licenseHandler.Activate)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-claim", 10, time.Hour)).Post("/claim", licenseHandler.RedeemClaim)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-claim-inspect", 20, time.Hour)).Post("/claim/inspect", licenseHandler.InspectClaim)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-upload", 20, time.Hour)).Post("/upload", licenseHandler.Upload)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-refresh", 6, time.Hour)).Post("/refresh", licenseHandler.Refresh)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-release", 10, time.Hour)).Post("/release", licenseHandler.Release)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-trial", 5, time.Hour)).Post("/trial", licenseHandler.StartTrial)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-trial-verify", 10, time.Hour)).Post("/trial/verify", licenseHandler.VerifyTrial)
				r.With(middleware.RateLimitPerContext(redisResolver, "license-trial-cancel", 10, time.Hour)).Post("/trial/cancel", licenseHandler.CancelTrial)
			})
			if accountLinkHandler != nil {
				mountAccountLink(r, accountLinkHandler, redisResolver, permissionsStore)
				mountEmailConfirmation(r, accountLinkHandler, usersHandler, permissionsStore)
			}
			// Cloud only (AdminMode + can_manage_billing, else 404): opens the Stripe customer portal for payment details.
			r.Post("/me/billing/portal", billingHandler.GetMyBillingPortal(permissionsStore))
			r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitPassword)).Put("/auth/change-password", authHandler.ChangePassword)
			r.Post("/auth/heartbeat", authHandler.Heartbeat)
			r.Get("/auth/sessions", authHandler.GetSessions)
			r.Delete("/auth/sessions", authHandler.RevokeAllSessions)
			r.Delete("/auth/sessions/{sessionId}", authHandler.RevokeSession)
			r.Get("/auth/trusted-devices", trustedDevicesHandler.List)
			r.Delete("/auth/trusted-devices", trustedDevicesHandler.RevokeAll)
			r.Delete("/auth/trusted-devices/{id}", trustedDevicesHandler.Revoke)
			if discordHandler != nil {
				r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitPassword)).Post("/auth/discord/link", discordHandler.Link)
				r.Post("/auth/discord/unlink", discordHandler.Unlink)
				r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auth/discord/settings", discordHandler.GetSettings)
				r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/auth/discord/settings", discordHandler.UpdateSettings)
			}
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auth/portal/settings", portalHandler.GetSettings)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/auth/portal/settings", portalHandler.UpdateSettings)
			if oidcHandler != nil {
				r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auth/oidc/settings", oidcHandler.GetSettings)
				r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/auth/oidc/settings", oidcHandler.UpdateSettings)
				r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/auth/oidc/settings/import-from-env", oidcHandler.ImportFromEnv)
			}
			r.Get("/tfa/setup", tfaHandler.Setup)
			r.Post("/tfa/verify-setup", tfaHandler.VerifySetup)
			r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitPassword)).Post("/tfa/disable", tfaHandler.Disable)
			r.Get("/tfa/status", tfaHandler.Status)
			r.With(middleware.RateLimit(redisResolver, cfgResolver, middleware.RateLimitPassword)).Post("/tfa/regenerate-backup-codes", tfaHandler.RegenerateBackupCodes)
			if sshTicketHandler != nil {
				r.With(middleware.RequirePermission("can_use_remote_access", permissionsStore)).Post("/auth/ssh-ticket", sshTicketHandler.ServeCreate)
			}
			r.Route("/mcp", func(r chi.Router) {
				if mcp == nil {
					r.HandleFunc("/*", mcpserver.NotFound)
					return
				}
				mcp.APIRoutes(r, middleware.RequirePermission("can_manage_settings", permissionsStore), middleware.RequirePermission("can_manage_users", permissionsStore), handler.MCPTargetGuard(usersStore, permissionsStore))
			})
			r.Get("/user/preferences", userPrefsHandler.Get)
			r.Patch("/user/preferences", userPrefsHandler.Update)
			r.Get("/permissions/user-permissions", permissionsHandler.UserPermissions)
			// Listing roles stays open (used for role dropdowns in Users tab).
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Get("/permissions/roles", permissionsHandler.GetRoles)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/permissions/roles/{role}", permissionsHandler.GetRole)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/permissions/roles/{role}/calendar-feeds", calendarHandler.RoleFeedCount)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/permissions/roles/{role}", permissionsHandler.UpdateRole)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Delete("/permissions/roles/{role}", permissionsHandler.DeleteRole)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/settings", settingsHandler.Get)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/settings/env-config", settingsHandler.GetEnvConfig)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/settings/environment", settingsHandler.GetEnvironmentConfig)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Patch("/settings/environment/{key}", settingsHandler.UpdateEnvironmentConfig)
			r.Get("/settings/public", settingsHandler.GetPublic)
			r.With(middleware.RequireAnyPermission(permissionsStore, "can_manage_hosts", "can_manage_settings")).Get("/settings/server-url/cors-check", settingsHandler.ServerURLCORSCheck)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/metrics", metricsHandler.Get)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/metrics", metricsHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/metrics/regenerate-id", metricsHandler.RegenerateID)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/metrics/send-now", metricsHandler.SendNow)
			r.Get("/version/current", settingsHandler.VersionCurrent(cfg.Version))
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/version/check-updates", settingsHandler.VersionCheckUpdates(cfg.Version))
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/server/status", serverStatusHandler.Get)
			r.Get("/ai/status", settingsHandler.AIStatus)
			r.Get("/ai/providers", aiHandler.GetProviders)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/ai/settings", aiHandler.GetSettings)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/ai/settings", aiHandler.UpdateSettings)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/ai/debug", aiHandler.GetDebug)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/search", searchHandler.HandleGlobalSearch)
			r.Get("/dashboard-preferences/defaults", dashboardPrefsHandler.GetDefaults)
			r.Get("/dashboard-preferences/layout", dashboardPrefsHandler.GetLayout)
			r.Put("/dashboard-preferences/layout", dashboardPrefsHandler.UpdateLayout)
			r.Get("/dashboard-preferences", dashboardPrefsHandler.Get)
			r.Put("/dashboard-preferences", dashboardPrefsHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Patch("/settings", settingsHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/settings", settingsHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/settings/logos/upload", settingsHandler.UploadLogo)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/settings/logos/reset", settingsHandler.ResetLogo)
			r.Get("/agent/version", agentVersionHandler.GetVersionInfo)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/agent/download", agentVersionHandler.ServeAgentDownload)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Get("/agent/macos-pkg", agentVersionHandler.ServeMacOSPkg)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/agent/version/check", agentVersionHandler.CheckForUpdates)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/agent/version/refresh", agentVersionHandler.RefreshCurrentVersion)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/ws/status/summary", wsStatusHandler.ServeSummary)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/ws/status", wsStatusHandler.ServeStatusBulk)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/ws/status/{apiId}", wsStatusHandler.ServeStatusSingle)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts", hostsHandler.List)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/options", hostsHandler.Options)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Get("/hosts/admin/list", hostsHandler.AdminList)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/integrations", hostsHandler.GetIntegrations)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/integrations/{integrationName}/status", hostsHandler.GetIntegrationStatus)
			// Compliance host-integration configuration is part of the compliance feature (Max).
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/integrations/compliance/request-status", hostsHandler.RequestComplianceStatus)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/integrations/compliance/mode", hostsHandler.SetComplianceMode)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/integrations/compliance/scanners", hostsHandler.SetComplianceScanners)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/integrations/compliance/default-profile", hostsHandler.SetComplianceDefaultProfile)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/integrations/apply-pending-config", hostsHandler.ApplyPendingConfig)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/apply-pending", hostsHandler.BulkApplyPending)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/policies/{policyId}/apply-pending", hostsHandler.PolicyApplyPending)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/integrations/{integrationName}/toggle", hostsHandler.ToggleIntegration)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/read-only-summary", handler.ReadOnlyHostsSummary(lic))
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}", hostsHandler.GetByID)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/hypervisor-link", hypervisorsHandler.GetLink)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Put("/hosts/{hostId}/hypervisor-link", hypervisorsHandler.PutLink)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/hosts/{hostId}/hypervisor-link", hypervisorsHandler.DeleteLink)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/hypervisor-link/detect", hypervisorsHandler.DetectLink)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/guests", hypervisorsHandler.ListGuests)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Get("/hypervisor-guests", hypervisorsHandler.PickerGuests)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/hypervisor-link/verify", hypervisorsHandler.VerifyLink)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/hypervisor-link/confirm", hypervisorsHandler.ConfirmLink)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/guests/verify-all", hypervisorsHandler.VerifyAll)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/guest-snapshots", hypervisorsHandler.ListSnapshots)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Delete("/guest-snapshots/{snapshotId}", hypervisorsHandler.DeleteSnapshot)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/guest-snapshots/{snapshotId}/confirm-thawed", hypervisorsHandler.ConfirmThawed)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/create", hostsHandler.Create)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Put("/hosts/{hostId}/groups", hostsHandler.UpdateGroups)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Put("/hosts/bulk/groups", hostsHandler.BulkUpdateGroups)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/bulk/groups/add", hostsHandler.BulkAddGroups)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/friendly-name", hostsHandler.UpdateFriendlyName)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/notes", hostsHandler.UpdateNotes)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/connection", hostsHandler.UpdateConnection)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/primary-interface", hostsHandler.SetPrimaryInterface)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/auto-update", hostsHandler.UpdateAutoUpdate)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/hosts/{hostId}/host-down-alerts", hostsHandler.UpdateHostDownAlerts)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/regenerate-credentials", hostsHandler.RegenerateCredentials)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/enrollment-code", installHandler.EnrollmentCode)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/{hostId}/identity-conflict/dismiss", hostsHandler.DismissIdentityConflict)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/hosts/bulk/fetch-report", hostsHandler.FetchReportBulk)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/fetch-report", hostsHandler.FetchReport)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/refresh-integration-status", hostsHandler.RefreshIntegrationStatus)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/refresh-docker", hostsHandler.RefreshDocker)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), middleware.RateLimitPerContext(redisResolver, "docker-image-check", 6, time.Minute), workingHost).Post("/hosts/{hostId}/docker-image-check", hostsHandler.DockerImageCheck)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/force-agent-update", hostsHandler.ForceAgentUpdate)
			r.With(middleware.RequirePermission("can_reboot_hosts", permissionsStore), workingHost).Post("/hosts/{hostId}/reboot", hostRebootsHandler.Reboot)
			r.With(middleware.RequirePermission("can_reboot_hosts", permissionsStore)).Post("/hosts/bulk/reboot", hostRebootsHandler.BulkReboot)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/hosts/{hostId}/reboots", hostRebootsHandler.List)
			r.With(middleware.RequirePermission("can_reboot_hosts", permissionsStore)).Post("/hosts/reboots/{rebootId}/cancel", hostRebootsHandler.Cancel)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/hosts/{hostId}", hostsHandler.Delete)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/hosts/bulk", hostsHandler.BulkDelete)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/packages/categories/list", packagesHandler.GetCategories)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/packages", packagesHandler.List)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/packages/{packageId}", packagesHandler.GetByID)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/packages/{packageId}/activity", packagesHandler.GetActivity)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/packages/{packageId}/hosts", packagesHandler.GetHosts)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/repositories", repositoriesHandler.List)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/repositories/stats/summary", repositoriesHandler.GetStats)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/repositories/host/{hostId}", repositoriesHandler.GetByHost)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Patch("/repositories/host/{hostId}/repository/{repositoryId}", repositoriesHandler.ToggleHostRepository)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/repositories/cleanup/orphaned", repositoriesHandler.CleanupOrphaned)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/repositories/{repositoryId}", repositoriesHandler.GetByID)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Put("/repositories/{repositoryId}", repositoriesHandler.Update)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/repositories/{repositoryId}", repositoriesHandler.Delete)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/dashboard/stats", dashboardHandler.Stats)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/dashboard/navigation-stats", dashboardHandler.NavigationStats)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/dashboard/attention", attentionHandler.Get)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/host-filter-options", dashboardHandler.HostFilterOptions)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/hosts", dashboardHandler.Hosts)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/hosts/facets", dashboardHandler.HostFacets)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/host-counts", dashboardHandler.HostCounts)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/hosts/{hostId}", dashboardHandler.HostDetail)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/hosts/{hostId}/queue", dashboardHandler.HostQueue)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/hosts/{hostId}/activity", dashboardHandler.HostActivity)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/dashboard/packages", dashboardHandler.Packages)
			r.With(middleware.RequirePermission("can_view_packages", permissionsStore)).Get("/dashboard/package-trends", dashboardHandler.PackageTrends)
			r.With(middleware.RequirePermission("can_view_users", permissionsStore)).Get("/dashboard/recent-users", dashboardHandler.RecentUsers)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/dashboard/recent-collection", dashboardHandler.RecentCollection)

			viewCalendar := middleware.RequirePermission("can_view_calendar", permissionsStore)
			r.With(viewCalendar, middleware.RateLimitPerUser(redisResolver, "calendar-events", 120, time.Minute)).Get("/calendar/events", calendarHandler.Events)
			r.Get("/calendar/feeds", calendarHandler.ListFeeds)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Get("/calendar/feeds/all", calendarHandler.ListAllFeeds)
			r.With(middleware.RateLimitPerUser(redisResolver, "calendar-feed-create", 30, time.Hour)).Post("/calendar/feeds", calendarHandler.CreateFeed)
			r.Patch("/calendar/feeds/{id}", calendarHandler.UpdateFeed)
			r.With(middleware.RateLimitPerUser(redisResolver, "calendar-feed-regenerate", 30, time.Hour)).Post("/calendar/feeds/{id}/regenerate", calendarHandler.RegenerateFeed)
			r.Delete("/calendar/feeds/{id}", calendarHandler.DeleteFeed)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/automation/overview", automationHandler.Overview)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/automation/stats", automationHandler.Stats)
			r.With(middleware.RequirePermission("can_view_dashboard", permissionsStore)).Get("/automation/jobs/{queueName}", automationHandler.Jobs)
			r.With(middleware.RequirePermission("can_manage_automation", permissionsStore)).Post("/automation/trigger/{jobType}", automationHandler.Trigger)
			for _, m := range moduleRoutes {
				if m.User != nil {
					m.User(r, modDeps)
				}
			}
			// Compliance (OpenSCAP + CIS + Docker Bench) is a Max-only feature; all routes
			// in this feature area are gated by the compliance module.
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/profiles", complianceHandler.ListProfiles)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/dashboard", complianceHandler.GetDashboard)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/active", complianceHandler.GetActiveScans)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/history", complianceHandler.GetScanHistory)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/stalled", complianceHandler.GetStalledScans)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/{hostId}", complianceHandler.GetHostScans)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/{hostId}/latest", complianceHandler.GetLatestScan)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/scans/{hostId}/latest-by-type", complianceHandler.GetLatestScansByType)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/results/{scanId}", complianceHandler.GetScanResults)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/rules", complianceHandler.GetRules)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/rules/{ruleId}", complianceHandler.GetRuleDetail)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/trends/{hostId}", complianceHandler.GetTrends)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore), workingHost).Post("/compliance/trigger/{hostId}", complianceHandler.TriggerScan)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore)).Post("/compliance/trigger/bulk", complianceHandler.TriggerBulkScan)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore)).Post("/compliance/cancel/{hostId}", complianceHandler.CancelScan)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore), workingHost).Post("/compliance/install-scanner/{hostId}", complianceHandler.InstallScanner)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore)).Post("/compliance/install-scanner/{hostId}/cancel", complianceHandler.CancelInstall)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/install-job/{hostId}", complianceHandler.GetInstallJobStatus)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore), workingHost).Post("/compliance/upgrade-ssg/{hostId}", complianceHandler.UpgradeSSG)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/ssg-upgrade-job/{hostId}", complianceHandler.GetSSGUpgradeJobStatus)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/compliance/ssg-info", complianceHandler.SSGVersion)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore), workingHost).Post("/compliance/remediate/{hostId}", complianceHandler.RemediateRule)
			r.With(middleware.RequirePermission("can_manage_compliance", permissionsStore)).Post("/compliance/scans/cleanup", automationHandler.ComplianceScanCleanup)

			// Patching (can_view_hosts for read, can_manage_patching for write).
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/dashboard", patchingHandler.Dashboard)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/preview-run", patchingHandler.PreviewRun)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/preflight", patchingHandler.Preflight)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/runs/active", patchingHandler.ActiveRuns)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/runs/needs-you", patchingHandler.RunsNeedingYou)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/runs", patchingHandler.ListRuns)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/runs/{id}", patchingHandler.GetRun)
			// Live patch-run output stream (WebSocket, JWT cookie/bearer auth via outer group).
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/runs/{id}/stream", patchingHandler.ServeRunStream)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/runs/{id}/approve", patchingHandler.ApproveRun)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/runs/{id}/retry-validation", patchingHandler.RetryValidation)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/runs/{id}/decline", patchingHandler.DeclineRun)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/runs/{id}/retry", patchingHandler.RetryRun)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/runs/{id}/stop", patchingHandler.StopRun)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Delete("/patching/runs/{id}", patchingHandler.DeleteRun)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/trigger", patchingHandler.Trigger)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/trigger/bulk", patchingHandler.TriggerBulk)
			// Policies + approval workflow: patching_policies module.
			viewPolicies := middleware.RequirePermission("can_view_hosts", permissionsStore)
			managePolicies := middleware.RequirePermission("can_manage_policies", permissionsStore)
			coordinationHandler := handler.NewCoordinationHandler(store.NewCoordinationStore(dbProvider), store.NewAuditLogsStore(dbProvider), permissionsStore).WithLoops(loopNotes)
			r.With(viewPolicies).Get("/coordination-rules", coordinationHandler.List)
			r.With(managePolicies).Post("/coordination-rules", coordinationHandler.Create)
			r.With(viewPolicies).Get("/coordination-rules/{ruleId}", coordinationHandler.Get)
			r.With(managePolicies).Put("/coordination-rules/{ruleId}", coordinationHandler.Update)
			r.With(managePolicies).Delete("/coordination-rules/{ruleId}", coordinationHandler.Delete)
			r.With(viewPolicies).Get("/policies", policiesHandler.List)
			r.With(managePolicies).Post("/policies", policiesHandler.Create)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Post("/policies/readiness", policiesHandler.Readiness)
			r.With(managePolicies).Post("/policies/reorder", policiesHandler.Reorder)
			r.With(viewPolicies).Get("/policies/upgrade-notes", policiesHandler.ListUpgradeNotes)
			r.With(viewPolicies).Get("/policies/upgrade-notes/groups", policiesHandler.ListUpgradeNoteGroups)
			r.With(viewPolicies).Get("/policies/upgrade-notes/hosts", policiesHandler.ListUpgradeNoteHosts)
			r.With(viewPolicies).Get("/policies/upgrade-notes.csv", policiesHandler.ExportUpgradeNotes)
			r.With(viewPolicies).Get("/policies/new-host", policiesHandler.NewHost)
			r.With(managePolicies).Post("/policies/upgrade-notes/acknowledge", policiesHandler.AcknowledgeUpgradeNotes)
			r.With(viewPolicies).Get("/policies/{policyId}", policiesHandler.Get)
			r.With(managePolicies).Put("/policies/{policyId}", policiesHandler.Update)
			r.With(managePolicies).Delete("/policies/{policyId}", policiesHandler.Delete)
			r.With(viewPolicies).Get("/policies/{policyId}/assignments", policiesHandler.ListAssignments)
			r.With(viewPolicies).Get("/policies/{policyId}/hosts", policiesHandler.Hosts)
			r.With(viewPolicies).Get("/policy-overrides", policiesHandler.Overrides)
			r.With(managePolicies).Post("/policies/{policyId}/assignments", policiesHandler.AddAssignment)
			r.With(managePolicies).Delete("/policies/{policyId}/assignments/{assignmentId}", policiesHandler.RemoveAssignment)
			r.With(viewPolicies).Get("/policies/{policyId}/rings", policiesHandler.ListRings)
			r.With(managePolicies).Put("/policies/{policyId}/rings", policiesHandler.PutRings)
			r.With(viewPolicies).Get("/policies/{policyId}/rollouts", policiesHandler.ListRollouts)
			r.With(viewPolicies).Get("/rollouts/{rolloutId}", policiesHandler.GetRollout)
			r.With(managePolicies).Post("/rollouts/{rolloutId}/resume", policiesHandler.ResumeRollout)
			r.With(managePolicies).Post("/rollouts/{rolloutId}/skip-host", policiesHandler.SkipRolloutHost)
			r.With(managePolicies).Post("/rollouts/{rolloutId}/override", policiesHandler.OverrideRollout)
			r.With(managePolicies).Post("/rollouts/{rolloutId}/cancel", policiesHandler.CancelRollout)
			r.With(viewPolicies).Get("/hosts/{hostId}/policy-override", policiesHandler.GetOverride)
			r.With(managePolicies).Put("/hosts/{hostId}/policy-override", policiesHandler.PutOverride)
			r.With(managePolicies).Delete("/hosts/{hostId}/policy-override", policiesHandler.DeleteOverride)
			r.With(viewPolicies).Get("/hosts/{hostId}/effective-policy", policiesHandler.EffectivePolicy)
			r.With(viewPolicies).Get("/hosts/{hostId}/next-activity", handler.NewNextActivityHandler(dbProvider, patchingHandler).Get)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/policies", patchingHandler.ListPolicies)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/policies", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/policies/{id}", patchingHandler.GetPolicy)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Put("/patching/policies/{id}", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Delete("/patching/policies/{id}", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/policies/{id}/assignments", patchingHandler.ListPolicyAssignments)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/policies/{id}/assignments", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Delete("/patching/policies/{id}/assignments/{assignmentId}", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Post("/patching/policies/{id}/exclusions", handler.LegacyPatchPoliciesReadOnly)
			r.With(middleware.RequirePermission("can_manage_patching", permissionsStore)).Delete("/patching/policies/{id}/exclusions/{hostId}", handler.LegacyPatchPoliciesReadOnly)
			// Windows Update metadata for a host (UI-facing). Part of the patching feature set.
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/patching/windows-updates/{hostId}", windowsUpdatesHandler.ListForHost)

			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/host-groups", hostGroupsHandler.List)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/host-groups/{id}", hostGroupsHandler.GetByID)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/host-groups/{id}/hosts", hostGroupsHandler.GetHosts)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Post("/host-groups", hostGroupsHandler.Create)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Put("/host-groups/{id}", hostGroupsHandler.Update)
			r.With(middleware.RequirePermission("can_manage_hosts", permissionsStore)).Delete("/host-groups/{id}", hostGroupsHandler.Delete)

			// Alerts / Reporting (static paths before {id} to avoid conflicts)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts", alertsHandler.List)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/stats", alertsHandler.GetStats)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/overview", alertsHandler.Overview)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/actions", alertsHandler.GetAvailableActions)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/types", alertsHandler.ListTypes)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Post("/alerts/bulk-delete", alertsHandler.BulkDelete)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Post("/alerts/bulk-action", alertsHandler.BulkAction)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/alerts/config", alertConfigHandler.GetAll)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/config/{alertType}", alertConfigHandler.GetByType)
			r.With(viewPolicies).Get("/alerts/config/host_down/enabled", alertConfigHandler.HostDownEnabled)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Put("/alerts/config/{alertType}", alertConfigHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/alerts/config/bulk-update", alertConfigHandler.BulkUpdate)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/alerts/cleanup/preview", alertConfigHandler.PreviewCleanup)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/alerts/cleanup", alertConfigHandler.TriggerCleanup)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/{id}", alertsHandler.GetByID)
			r.With(middleware.RequirePermission("can_view_reports", permissionsStore)).Get("/alerts/{id}/history", alertsHandler.GetHistory)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Post("/alerts/{id}/action", alertsHandler.PerformAction)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Post("/alerts/{id}/assign", alertsHandler.Assign)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Post("/alerts/{id}/unassign", alertsHandler.Unassign)
			r.With(middleware.RequirePermission("can_manage_alerts", permissionsStore)).Delete("/alerts/{id}", alertsHandler.Delete)

			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Get("/notifications/destinations", notificationsHandler.ListDestinations)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/destinations", notificationsHandler.CreateDestination)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Get("/notifications/destinations/{id}/config", notificationsHandler.GetDestinationConfig)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/destinations/{id}/test-smtp", notificationsHandler.TestSMTP)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Put("/notifications/destinations/{id}", notificationsHandler.UpdateDestination)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Delete("/notifications/destinations/{id}", notificationsHandler.DeleteDestination)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Get("/notifications/routes", notificationsHandler.ListRoutes)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/routes", notificationsHandler.CreateRoute)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Put("/notifications/routes/{id}", notificationsHandler.UpdateRoute)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Delete("/notifications/routes/{id}", notificationsHandler.DeleteRoute)
			r.With(middleware.RequirePermission("can_view_notification_logs", permissionsStore)).Get("/notifications/delivery-log", notificationsHandler.ListDeliveryLog)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/test", notificationsHandler.TestDestination)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Get("/notifications/scheduled-reports", notificationsHandler.ListScheduledReports)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/scheduled-reports", notificationsHandler.CreateScheduledReport)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Post("/notifications/scheduled-reports/{id}/run-now", notificationsHandler.RunScheduledReportNow)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Put("/notifications/scheduled-reports/{id}", notificationsHandler.UpdateScheduledReport)
			r.With(middleware.RequirePermission("can_manage_notifications", permissionsStore)).Delete("/notifications/scheduled-reports/{id}", notificationsHandler.DeleteScheduledReport)

			r.With(middleware.RequirePermission("can_view_users", permissionsStore)).Get("/auth/users/for-assignment", usersHandler.ListForAssignment)
			r.With(middleware.RequirePermission("can_view_users", permissionsStore)).Get("/auth/admin/users", usersHandler.List)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users", usersHandler.Create)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Put("/auth/admin/users/{userId}", usersHandler.Update)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Get("/auth/admin/users/{userId}/calendar-feeds", calendarHandler.UserFeedCount)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Delete("/auth/admin/users/{userId}", usersHandler.Delete)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users/{userId}/reset-password", usersHandler.ResetPassword)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users/{userId}/unlink-oidc", usersHandler.UnlinkOidc)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users/{userId}/unlink-discord", usersHandler.UnlinkDiscord)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users/{userId}/unlink-portal", usersHandler.UnlinkPortal)
			r.With(middleware.RequirePermission("can_manage_users", permissionsStore)).Get("/auth/admin/users/{userId}/api-tokens", usersHandler.CreatedTokens)
			r.With(middleware.RateLimitPerUser(redisResolver, "reset-tfa", 10, 15*time.Minute), middleware.RequirePermission("can_manage_users", permissionsStore)).Post("/auth/admin/users/{userId}/reset-tfa", usersHandler.ResetTfa)

			// Docker inventory (can_view_hosts for read, can_manage_docker for delete).
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/dashboard", dockerHandler.Dashboard)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/containers", dockerHandler.ListContainers)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/containers/{id}", dockerHandler.GetContainer)
			r.With(middleware.RequirePermission("can_manage_docker", permissionsStore)).Delete("/docker/containers/{id}", dockerHandler.DeleteContainer)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/images", dockerHandler.ListImages)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/images/{id}", dockerHandler.GetImage)
			r.With(middleware.RequirePermission("can_manage_docker", permissionsStore)).Delete("/docker/images/{id}", dockerHandler.DeleteImage)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/hosts", dockerHandler.ListHosts)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/hosts/{id}", dockerHandler.GetHostDockerDetail)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/volumes", dockerHandler.ListVolumes)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/volumes/{id}", dockerHandler.GetVolume)
			r.With(middleware.RequirePermission("can_manage_docker", permissionsStore)).Delete("/docker/volumes/{id}", dockerHandler.DeleteVolume)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/networks", dockerHandler.ListNetworks)
			r.With(middleware.RequirePermission("can_view_hosts", permissionsStore)).Get("/docker/networks/{id}", dockerHandler.GetNetwork)
			r.With(middleware.RequirePermission("can_manage_docker", permissionsStore)).Delete("/docker/networks/{id}", dockerHandler.DeleteNetwork)
			r.With(middleware.RequirePermission("can_manage_docker", permissionsStore), middleware.RateLimitPerContext(redisResolver, "docker-image-checks-run", 6, time.Minute)).Post("/docker/image-checks/run", dockerHandler.RunImageChecks)

			// Auto-enrollment tokens
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auto-enrollment/scopes", autoEnrollmentHandler.Scopes)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auto-enrollment/tokens", autoEnrollmentHandler.List)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/auto-enrollment/tokens", autoEnrollmentHandler.Create)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Get("/auto-enrollment/tokens/{tokenId}", autoEnrollmentHandler.GetByID)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Patch("/auto-enrollment/tokens/{tokenId}", autoEnrollmentHandler.Update)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Delete("/auto-enrollment/tokens/{tokenId}", autoEnrollmentHandler.Delete)
			r.With(middleware.RequirePermission("can_manage_settings", permissionsStore)).Post("/auto-enrollment/tokens/{tokenId}/macos-profile", autoEnrollmentHandler.MacOSProfile)
		})
	})

	// SPA fallback: serve embedded frontend for unmatched paths (/, /login, /dashboard, etc.)
	if frontendFS != nil {
		distFS, err := fs.Sub(frontendFS, "static/frontend/dist")
		if err == nil {
			r.NotFound(SPAHandler(distFS).ServeHTTP)
		}
	}

	internal := newInternalRouter(internalRouterDeps{cfg: cfg, db: db, rdb: rdb, registry: ctxRegistry, poolCache: poolCache, redisCache: redisCache,
		cfgResolver: cfgResolver, licence: licenseHandler, log: log})
	return r, internal
}

func healthHandler(db *database.DB, rdb *redisclient.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		dbOK := db.Health(ctx) == nil
		redisOK := rdb != nil && redisAnswers(ctx, rdb)

		allHealthy := dbOK && redisOK

		status := http.StatusOK
		if !allHealthy {
			status = http.StatusServiceUnavailable
		}

		// Return structured JSON for monitoring tools.
		// Accept header or ?format=json triggers JSON; plain "healthy"/"unhealthy"
		// is kept for simple uptime checks (curl, Docker HEALTHCHECK).
		if r.URL.Query().Get("format") == "json" || strings.Contains(r.Header.Get("Accept"), "application/json") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = fmt.Fprintf(w, `{"status":%q,"database":%q,"redis":%q}`,
				boolStatus(allHealthy), boolStatus(dbOK), boolStatus(redisOK))
			return
		}

		w.WriteHeader(status)
		if allHealthy {
			_, _ = w.Write([]byte("healthy"))
		} else {
			_, _ = w.Write([]byte("unhealthy"))
		}
	}
}

const healthRedisTimeout = 5 * time.Second

func redisAnswers(ctx context.Context, rdb *redisclient.Client) bool {
	ctx, cancel, rdb := redisconn.Within(ctx, rdb, healthRedisTimeout)
	defer cancel()
	return rdb.Ping(ctx).Err() == nil
}

func boolStatus(ok bool) string {
	if ok {
		return "ok"
	}
	return "unhealthy"
}

// corsOriginResolver returns a dynamic origin for context-aware mode.
// When ctxRegistry has an entry for X-Forwarded-Host, returns (origin, true).
func corsOriginResolver(ctxRegistry *hostctx.Registry) middleware.OriginResolver {
	return func(r *http.Request) (string, bool) {
		if ctxRegistry == nil {
			return "", false
		}
		host := hostctx.ForwardedHost(r)
		if host == "" {
			return "", false
		}
		if hostctx.EntryFromContext(r.Context()) == nil && ctxRegistry.GetByHost(host) == nil {
			return "", false
		}
		return middleware.EffectiveOrigin(r, host), true
	}
}

// workspaceOrigin is a workspace's own origin; main keeps CORS_ORIGIN.
func workspaceOrigin(r *http.Request) (string, bool) {
	if hostctx.EntryFromContext(r.Context()) == nil {
		return "", false
	}
	return middleware.EffectiveOrigin(r, hostctx.RequestHost(r.Context())), true
}

func agentHostRateKey(r *http.Request) string {
	sum := sha256.Sum256([]byte(r.Header.Get("X-API-ID") + " " + middleware.ClientIPKey(r)))
	return hex.EncodeToString(sum[:16])
}

func calendarFeedRateKey(r *http.Request) string {
	id := chi.URLParam(r, "feedId")
	if _, err := uuid.Parse(id); err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(chi.URLParam(r, "secret")))
	return id + ":" + hex.EncodeToString(sum[:8])
}

func logPortalHandoffConfig(cfg *config.Config, registry bool, log *slog.Logger) {
	if log == nil || !cfg.PortalHandoffConfigured() {
		return
	}
	if !registry {
		log.Warn("PORTAL_HANDOFF_* is set but this server has no context registry, so sign-in through the client portal stays off")
		return
	}
	kids := make([]string, 0, 2)
	for kid := range cfg.PortalHandoffKeys() {
		kids = append(kids, kid)
	}
	sort.Strings(kids)
	log.Info("portal hand-off configured", "issuer", cfg.PortalHandoffIssuer, "url", cfg.PortalHandoffURL, "key_ids", strings.Join(kids, ","))
}

func oidcConfigWithoutRedis(cfg *config.Config, settingsStore *store.SettingsStore, enc *util.Encryption) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		oidcResolved, _ := config.ResolveOidcConfig(r.Context(), handler.ContextConfig(r.Context(), cfg), settingsStore.GetFirst)
		clientSecret, _ := handler.OidcClientSecret(oidcResolved, enc)
		valid := oidcResolved.Enabled && oidcResolved.IssuerURL != "" && oidcResolved.ClientID != "" && clientSecret != "" && oidcResolved.RedirectURI != ""
		buttonText := oidcResolved.ButtonText
		if buttonText == "" {
			buttonText = "Login with SSO"
		}
		handler.JSON(w, http.StatusOK, map[string]interface{}{
			"enabled":          valid,
			"buttonText":       buttonText,
			"disableLocalAuth": valid && oidcResolved.DisableLocalAuth,
		})
	}
}
