package handler

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
)

// SettingsHandler handles settings routes.
type SettingsHandler struct {
	settings  *store.SettingsStore
	users     *store.UsersStore
	enc       *util.Encryption
	registry  *agentregistry.Registry
	assetsDir string
	cfg       *config.Config
	resolved  *config.ResolvedConfig
	// Per-context caches derived from the settings row, dropped on write.
	evictors    []hostctx.HostEvictor
	audit       *store.AuditLogsStore
	policies    *store.PoliciesStore
	permissions *store.PermissionsStore
	flips       *VulnScanFlips
	lookupTXT   func(string) (string, error)
}

// WithAudit records every environment setting change in the audit log.
func (h *SettingsHandler) WithAudit(a *store.AuditLogsStore) *SettingsHandler {
	h.audit = a
	return h
}

// WithEvictors wires the caches invalidated on a settings write.
func (h *SettingsHandler) WithEvictors(e ...hostctx.HostEvictor) *SettingsHandler {
	h.evictors = append(h.evictors, e...)
	return h
}

func (h *SettingsHandler) invalidateContextCaches(ctx context.Context) {
	host := hostctx.TenantHostKey(ctx)
	for _, e := range h.evictors {
		if e != nil {
			e.EvictHost(host)
		}
	}
}

// NewSettingsHandler creates a new settings handler.
// enc is optional; when set, used for AI API key encryption and AIStatus decrypt check.
// registry is optional; when set, used to push settings_update to connected agents when interval changes.
// assetsDir is deprecated (unused). Custom logos are stored in the database.
func NewSettingsHandler(settings *store.SettingsStore, users *store.UsersStore, enc *util.Encryption, registry *agentregistry.Registry, assetsDir string) *SettingsHandler {
	return &SettingsHandler{settings: settings, users: users, enc: enc, registry: registry, assetsDir: assetsDir}
}

// NewSettingsHandlerWithConfig creates a settings handler with config for environment endpoints.
func NewSettingsHandlerWithConfig(settings *store.SettingsStore, users *store.UsersStore, enc *util.Encryption, registry *agentregistry.Registry, assetsDir string, cfg *config.Config, resolved *config.ResolvedConfig) *SettingsHandler {
	return &SettingsHandler{settings: settings, users: users, enc: enc, registry: registry, assetsDir: assetsDir, cfg: cfg, resolved: resolved}
}

// Get handles GET /settings.
func (h *SettingsHandler) Get(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	JSON(w, http.StatusOK, settingsToResponse(s, h.enc))
}

// GetServerURL handles GET /settings/server-url (public, used by install commands and Add Host wizard).
func (h *SettingsHandler) GetServerURL(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		JSON(w, http.StatusOK, map[string]string{"server_url": EffectiveServerURL(r, "")})
		return
	}
	JSON(w, http.StatusOK, map[string]string{"server_url": EffectiveServerURL(r, s.ServerURL)})
}

type serverURLCORSCheckResponse struct {
	ServerURL string `json:"server_url"`
	Allowed   bool   `json:"allowed"`
	Reason    string `json:"reason"`
}

// ServerURLCORSCheck handles GET /settings/server-url/cors-check.
func (h *SettingsHandler) ServerURLCORSCheck(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	JSON(w, http.StatusOK, checkServerURLCORS(r, EffectiveServerURL(r, s.ServerURL)))
}

func checkServerURLCORS(r *http.Request, serverURL string) serverURLCORSCheckResponse {
	resp := serverURLCORSCheckResponse{ServerURL: serverURL}
	if validateServerURL(serverURL) != nil {
		resp.Reason = "server_url_invalid"
		return resp
	}
	u, _ := url.Parse(serverURL)
	if !middleware.CORSAllowsHost(r, u.Host) && !contextServesURL(r, u) {
		resp.Reason = "host_not_in_cors_origin"
		return resp
	}
	resp.Allowed = true
	return resp
}

// GetCurrentURL handles GET /settings/current-url (public). Returns the effective URL from X-Forwarded-* or Host.
func (h *SettingsHandler) GetCurrentURL(w http.ResponseWriter, r *http.Request) {
	scheme := middleware.RequestScheme(r)
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	if host == "" {
		host = "localhost:3000"
	}
	url := scheme + "://" + host
	JSON(w, http.StatusOK, map[string]string{"url": url})
}

// VersionCurrent handles GET /version/current (matches Node backend for frontend compatibility).
func (h *SettingsHandler) VersionCurrent(version string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s, err := h.settings.GetFirst(r.Context())
		if err != nil {
			JSON(w, http.StatusOK, map[string]interface{}{
				"version": version, "latest_version": nil, "is_update_available": false,
				"last_update_check": nil, "buildDate": time.Now().UTC().Format(time.RFC3339),
				"environment": "production",
			})
			return
		}
		var lastCheck interface{}
		if s.LastUpdateCheck != nil {
			lastCheck = s.LastUpdateCheck.Format(time.RFC3339)
		}
		JSON(w, http.StatusOK, map[string]interface{}{
			"version":             version,
			"latest_version":      s.LatestVersion,
			"is_update_available": s.UpdateAvailable,
			"last_update_check":   lastCheck,
			"buildDate":           time.Now().UTC().Format(time.RFC3339),
			"environment":         "production",
		})
	}
}

const serverVersionDNS = "server.vcheck.patchmon.net"

// VersionCheckUpdates handles GET /version/check-updates (matches Node backend).
// Fetches latest server version from DNS (server.vcheck.patchmon.net) and returns update info.
func (h *SettingsHandler) VersionCheckUpdates(currentVersion string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		s, err := h.settings.GetFirst(ctx)
		if err != nil {
			Error(w, http.StatusBadRequest, "Settings not found")
			return
		}

		// Fetch fresh version from DNS (same as Node and agent version detection)
		lookup := h.lookupTXT
		if lookup == nil {
			lookup = util.LookupVersionFromDNS
		}
		if hostctx.KindOf(ctx) == hostctx.KindWorkspace {
			lookup = func(string) (string, error) { return currentVersion, nil }
		}
		checked := false
		latestVersion, err := lookup(serverVersionDNS)
		if err != nil {
			// Fall back to cached data from settings
			if s.LatestVersion != nil && *s.LatestVersion != "" {
				latestVersion = *s.LatestVersion
			} else {
				latestVersion = currentVersion
			}
		} else {
			latestVersion = strings.TrimSpace(strings.Trim(latestVersion, "\"'"))
			if !util.ValidConfigVersion(latestVersion) {
				latestVersion = ""
				if s.LatestVersion != nil {
					latestVersion = *s.LatestVersion
				} else {
					latestVersion = currentVersion
				}
			} else {
				checked = true
			}
		}

		// Determine if update is available
		isUpdateAvailable := false
		if latestVersion != "" && currentVersion != "" {
			isUpdateAvailable = util.CompareVersions(latestVersion, currentVersion) > 0
		} else if s.LatestVersion != nil {
			isUpdateAvailable = s.UpdateAvailable
		}

		// Build latestRelease object (matches Node response format)
		var latestRelease map[string]interface{}
		if latestVersion != "" {
			latestRelease = map[string]interface{}{
				"version":     latestVersion,
				"tagName":     "v" + latestVersion,
				"publishedAt": nil,
				"htmlUrl":     "https://github.com/PatchMon/PatchMon/releases/tag/v" + latestVersion,
			}
		}
		if checked {
			// Persist to settings so /version/current shows fresh data (like Node versionUpdateCheck job)
			now := time.Now()
			s.LastUpdateCheck = &now
			_ = h.settings.RecordVersionCheck(ctx, s.ID, now, &latestVersion, isUpdateAvailable)
		}

		var lastCheck interface{}
		if s.LastUpdateCheck != nil {
			lastCheck = s.LastUpdateCheck.Format(time.RFC3339)
		}

		JSON(w, http.StatusOK, map[string]interface{}{
			"currentVersion":    currentVersion,
			"latestVersion":     latestVersion,
			"isUpdateAvailable": isUpdateAvailable,
			"lastUpdateCheck":   lastCheck,
			"latestRelease":     latestRelease,
		})
	}
}

// AIStatus handles GET /ai/status (matches Node backend for frontend compatibility).
func (h *SettingsHandler) AIStatus(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		JSON(w, http.StatusOK, map[string]interface{}{
			"ai_enabled":     false,
			"ai_api_key_set": false,
		})
		return
	}
	apiKeySet := false
	if s.AiAPIKey != nil && *s.AiAPIKey != "" {
		if h.enc != nil {
			_, err := h.enc.Decrypt(*s.AiAPIKey)
			apiKeySet = err == nil
		} else {
			apiKeySet = true
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"ai_enabled":     s.AiEnabled,
		"ai_api_key_set": apiKeySet,
	})
}

// isDiscordProperlyConfigured returns true only when Discord OAuth is enabled and has valid Client ID + decryptable secret.
func (h *SettingsHandler) isDiscordProperlyConfigured(s *models.Settings) bool {
	if s == nil || !s.DiscordOAuthEnabled {
		return false
	}
	if s.DiscordClientID == nil || *s.DiscordClientID == "" {
		return false
	}
	if s.DiscordClientSecret == nil || *s.DiscordClientSecret == "" {
		return false
	}
	if h.enc == nil {
		return false
	}
	_, err := h.enc.Decrypt(*s.DiscordClientSecret)
	return err == nil
}

// resolvedConfigFor resolves config from a freshly read settings row rather than h.resolved.
func (h *SettingsHandler) resolvedConfigFor(ctx context.Context, s *models.Settings) *config.ResolvedConfig {
	if h.cfg == nil {
		return h.resolved
	}
	return config.ResolveConfig(ctx, h.cfg, s)
}

func (h *SettingsHandler) loginPageVersion(showGithubVersion bool) string {
	if !showGithubVersion || h.cfg == nil {
		return ""
	}
	return h.cfg.Version
}

// GetLoginSettings handles GET /settings/login-settings (public, used by login screen and first-time admin setup).
// Includes has_admin_users and oidc fields for first-time setup flow (replaces /auth/check-admin-users).
func (h *SettingsHandler) GetLoginSettings(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		// Settings table may be empty (e.g. fresh Docker deploy without default row).
		// Still check users table for admin existence - do not assume hasAdminUsers=false.
		hasAdminUsers := false
		portalBypass := false
		if h.users != nil {
			if done, doneErr := h.users.SetupCompleted(r.Context()); doneErr == nil {
				hasAdminUsers = done
				portalBypass = !done && portalHandoffEntry(r.Context(), h.cfg) != nil
			}
		}
		// In admin/multi-context mode, always hide GitHub version info on login.
		showGithubVersionFallback := true
		if h.cfg != nil && (h.cfg.AdminMode || h.cfg.RegistryDatabaseURL != "" || inWorkspace(r.Context())) {
			showGithubVersionFallback = false
		}
		currentVersion := h.loginPageVersion(showGithubVersionFallback)
		showNewsletter := (h.cfg == nil || !h.cfg.AdminMode) && !inWorkspace(r.Context())
		adminMode := h.cfg != nil && h.cfg.AdminMode
		JSON(w, http.StatusOK, markWorkspace(r.Context(), map[string]interface{}{
			"signup_enabled":               false,
			"show_github_version_on_login": showGithubVersionFallback,
			"current_version":              currentVersion,
			"show_newsletter":              showNewsletter,
			"admin_mode":                   adminMode,
			"discord": map[string]interface{}{
				"enabled":    false,
				"buttonText": "Login with Discord",
			},
			"hasAdminUsers": hasAdminUsers,
			"oidc": map[string]interface{}{
				"enabled":          false,
				"autoCreateUsers":  false,
				"canBypassWelcome": false,
			},
			"portal":          map[string]interface{}{"canBypassWelcome": portalBypass},
			"password_policy": resolvePasswordPolicy(h.resolvedConfigFor(r.Context(), nil)),
		}))
		return
	}
	discordButtonText := "Login with Discord"
	if s.DiscordButtonText != nil && *s.DiscordButtonText != "" {
		discordButtonText = *s.DiscordButtonText
	}

	hasAdminUsers := false
	canBypassWelcome := false
	portalBypass := false
	if h.users != nil {
		done, err := h.users.SetupCompleted(r.Context())
		if err == nil {
			hasAdminUsers = done
			canBypassWelcome = s.OidcEnabled && s.OidcAutoCreateUsers && !done
			portalBypass = !done && portalHandoffEntry(r.Context(), h.cfg) != nil
		}
	}

	// In admin/multi-context mode, always hide GitHub version info on the login page —
	// managed contexts should not see the upstream repo's release panel.
	showGithubVersion := s.ShowGithubVersionOnLogin
	if h.cfg != nil && (h.cfg.AdminMode || h.cfg.RegistryDatabaseURL != "" || inWorkspace(r.Context())) {
		showGithubVersion = false
	}
	currentVersion := h.loginPageVersion(showGithubVersion)

	showNewsletter := (h.cfg == nil || !h.cfg.AdminMode) && !inWorkspace(r.Context())
	adminMode := h.cfg != nil && h.cfg.AdminMode
	JSON(w, http.StatusOK, markWorkspace(r.Context(), map[string]interface{}{
		"signup_enabled":               signUpOpen(r.Context(), h.cfg, s),
		"show_github_version_on_login": showGithubVersion,
		"current_version":              currentVersion,
		"show_newsletter":              showNewsletter,
		"admin_mode":                   adminMode,
		"discord": map[string]interface{}{
			"enabled":    h.isDiscordProperlyConfigured(s),
			"buttonText": discordButtonText,
		},
		"logo_dark":     s.LogoDark,
		"logo_light":    s.LogoLight,
		"favicon":       s.Favicon,
		"updated_at":    s.UpdatedAt,
		"hasAdminUsers": hasAdminUsers,
		"oidc": map[string]interface{}{
			"enabled":          s.OidcEnabled,
			"autoCreateUsers":  s.OidcAutoCreateUsers,
			"canBypassWelcome": canBypassWelcome,
		},
		"portal":          map[string]interface{}{"canBypassWelcome": portalBypass},
		"password_policy": resolvePasswordPolicy(h.resolvedConfigFor(r.Context(), s)),
	}))
}

// GetEnvConfig handles GET /settings/env-config (environment config for settings page display).
// Requires can_manage_settings permission. Matches Node backend for frontend compatibility.
func (h *SettingsHandler) GetEnvConfig(w http.ResponseWriter, r *http.Request) {
	if inWorkspace(r.Context()) {
		Error(w, http.StatusForbidden, "Setting not available")
		return
	}
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	env := func(key, fallback string) string {
		if v := os.Getenv(key); v != "" {
			return v
		}
		return fallback
	}
	envEffective := env("APP_ENV", env("NODE_ENV", "production"))
	envConfig := map[string]interface{}{
		"server": map[string]string{
			"CORS_ORIGIN":         env("CORS_ORIGIN", "Not set"),
			"CORS_ORIGINS":        env("CORS_ORIGINS", "Not set"),
			"PORT":                env("PORT", "3001"),
			"APP_ENV":             envEffective,
			"ENV":                 envEffective,
			"DB_SERVER_PROTOCOL":  orEmpty(s.ServerProtocol, "Not set"),
			"DB_SERVER_HOST":      orEmpty(s.ServerHost, "Not set"),
			"DB_SERVER_PORT":      strconv.Itoa(s.ServerPort),
			"DB_SERVER_URL":       orEmpty(s.ServerURL, "Not set"),
			"ENV_SERVER_PROTOCOL": env("SERVER_PROTOCOL", "Not set (DB value takes precedence)"),
			"ENV_SERVER_HOST":     env("SERVER_HOST", "Not set (DB value takes precedence)"),
			"ENV_SERVER_PORT":     env("SERVER_PORT", "Not set (DB value takes precedence)"),
		},
		"frontend": map[string]string{
			"VITE_API_URL": env("VITE_API_URL", "Check frontend/.env file"),
		},
	}
	JSON(w, http.StatusOK, envConfig)
}

// envVarMeta describes a configurable environment variable.
type envVarMeta struct {
	Category        string `json:"category"`
	Key             string `json:"key"`
	EffectiveValue  string `json:"effectiveValue"`
	EffectiveSource string `json:"effectiveSource"`
	EnvValue        string `json:"envValue,omitempty"`
	DBValue         string `json:"dbValue,omitempty"`
	DefaultValue    string `json:"defaultValue"`
	Editable        bool   `json:"editable"`
	Conflict        bool   `json:"conflict"`
	Description     string `json:"description"`
}

// GetEnvironmentConfig handles GET /settings/environment.
func (h *SettingsHandler) GetEnvironmentConfig(w http.ResponseWriter, r *http.Request) {
	if h.cfg == nil || h.resolved == nil {
		JSON(w, http.StatusOK, map[string]interface{}{"variables": []envVarMeta{}})
		return
	}
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	// Re-resolve config from fresh settings so EffectiveValue reflects current DB state
	// (h.resolved is from server startup and would show stale values after DB updates)
	cfg := ContextConfig(r.Context(), h.cfg)
	resolved := config.ResolveConfig(r.Context(), cfg, s)
	dbTz := ""
	if s.Timezone != nil {
		dbTz = *s.Timezone
	}
	slog.Debug("env config get timezone", "db_raw", dbTz, "resolved", resolved.Timezone, "env_TZ", os.Getenv("TZ"), "env_TIMEZONE", os.Getenv("TIMEZONE"))
	variables := buildEnvironmentVariables(cfg, resolved, s)
	if h.cfg.AdminMode || inWorkspace(r.Context()) {
		filtered := make([]envVarMeta, 0, 1)
		for _, v := range variables {
			if adminModeConfigKeys[v.Key] {
				filtered = append(filtered, v)
			}
		}
		variables = filtered
	}
	JSON(w, http.StatusOK, map[string]interface{}{"variables": variables})
}

func buildEnvironmentVariables(cfg *config.Config, resolved *config.ResolvedConfig, s *models.Settings) []envVarMeta {
	env := func(k string) string { return os.Getenv(k) }
	envDefault := func(k, d string) string {
		if v := os.Getenv(k); v != "" {
			return v
		}
		return d
	}
	dbInt := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	dbBool := func(p *bool) string {
		if p == nil {
			return ""
		}
		if *p {
			return "true"
		}
		return "false"
	}
	dbStr := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	envTZ := strings.TrimSpace(config.EnvTimezone(cfg))
	corsEffective := resolved.CORSOrigin
	corsSource := source(env("CORS_ORIGIN"), dbStr(s.CorsOrigin), "http://localhost:3000")
	enableLoggingStr := boolStr(resolved.EnableLogging)
	logLevelEffective := resolved.LogLevel
	trustProxyStr := boolStr(resolved.TrustProxy)
	blockPrivateDefault := boolStr(cfg.RegistryDatabaseURL != "")
	out := []envVarMeta{
		// Database - env-only, startup/deployment; configure via .env
		{Category: "Database", Key: "DATABASE_URL", EffectiveValue: maskDatabaseURL(cfg.DatabaseURL), EffectiveSource: source(env("DATABASE_URL"), "", ""), EnvValue: maskEnvIfSet("DATABASE_URL"), DBValue: "", DefaultValue: "(required)", Editable: false, Conflict: false, Description: "Connection string; startup/deployment only - configure via .env"},
		{Category: "Database", Key: "DB_CONNECTION_LIMIT", EffectiveValue: strconv.Itoa(cfg.DBConnectionLimit), EffectiveSource: source(env("DB_CONNECTION_LIMIT"), "", "30"), EnvValue: env("DB_CONNECTION_LIMIT"), DBValue: "", DefaultValue: "30", Editable: false, Conflict: false, Description: "Max connections in pool; startup only - configure via .env"},
		{Category: "Database", Key: "DB_CONNECT_TIMEOUT", EffectiveValue: strconv.Itoa(cfg.DBConnectTimeout), EffectiveSource: source(env("DB_CONNECT_TIMEOUT"), "", "10"), EnvValue: env("DB_CONNECT_TIMEOUT"), DBValue: "", DefaultValue: "10", Editable: false, Conflict: false, Description: "Connect timeout (seconds); startup only - configure via .env"},
		{Category: "Database", Key: "PM_DB_CONN_MAX_ATTEMPTS", EffectiveValue: strconv.Itoa(cfg.DBConnMaxAttempts), EffectiveSource: source(env("PM_DB_CONN_MAX_ATTEMPTS"), "", "30"), EnvValue: env("PM_DB_CONN_MAX_ATTEMPTS"), DBValue: "", DefaultValue: "30", Editable: false, Conflict: false, Description: "Retry attempts at startup; configure via .env"},
		{Category: "Database", Key: "PM_DB_CONN_WAIT_INTERVAL", EffectiveValue: strconv.Itoa(cfg.DBConnWaitInterval), EffectiveSource: source(env("PM_DB_CONN_WAIT_INTERVAL"), "", "2"), EnvValue: env("PM_DB_CONN_WAIT_INTERVAL"), DBValue: "", DefaultValue: "2", Editable: false, Conflict: false, Description: "Seconds between connection retries; configure via .env"},
		{Category: "Server", Key: "CORS_ORIGIN", EffectiveValue: corsEffective, EffectiveSource: corsSource, EnvValue: env("CORS_ORIGIN"), DBValue: dbStr(s.CorsOrigin), DefaultValue: "http://localhost:3000", Editable: true, Conflict: env("CORS_ORIGIN") != "" && s.CorsOrigin != nil && *s.CorsOrigin != "", Description: "Browser origin(s) allowed to use PatchMon, e.g. https://patchmon.example.com. Comma-separated for multiple origins. Requires a server restart to take effect."},
		{Category: "Server", Key: "ENABLE_HSTS", EffectiveValue: boolStr(resolved.EnableHSTS), EffectiveSource: source(env("ENABLE_HSTS"), dbBool(s.EnableHSTS), "false"), EnvValue: env("ENABLE_HSTS"), DBValue: dbBool(s.EnableHSTS), DefaultValue: "false", Editable: true, Conflict: env("ENABLE_HSTS") != "" && s.EnableHSTS != nil, Description: "Enable HSTS header for HTTPS"},
		{Category: "Server", Key: "TRUST_PROXY", EffectiveValue: trustProxyStr, EffectiveSource: source(env("TRUST_PROXY"), dbBool(s.TrustProxy), "true"), EnvValue: env("TRUST_PROXY"), DBValue: dbBool(s.TrustProxy), DefaultValue: "true", Editable: false, Conflict: env("TRUST_PROXY") != "" && s.TrustProxy != nil, Description: "Trust proxy headers (X-Forwarded-Proto / X-Forwarded-For) from a reverse proxy. Read once at startup and applied process-wide, so it describes the deployment rather than a single context; configure via .env. Default true; set to false only if PatchMon is exposed directly to the internet without a proxy."},
		{Category: "Server", Key: "TRUSTED_PROXY_RANGES", EffectiveValue: strings.Join(cfg.TrustedProxyRanges, ", "), EffectiveSource: source(env("TRUSTED_PROXY_RANGES"), "", ""), EnvValue: env("TRUSTED_PROXY_RANGES"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Comma-separated CIDRs or IPs of reverse proxies in front of PatchMon, used to resolve the real client IP from X-Forwarded-For. When empty, X-Forwarded-For is read from loopback, private, link-local and CGNAT peers; when set, only from the peers listed, so include your own proxy. Leave empty for a single proxy on a private network; set it when the proxy has a public address or proxies are chained (e.g. Cloudflare in front of NPM). Env only, and deliberately not editable here: widening it would allow X-Forwarded-For spoofing."},
		{Category: "Server", Key: "OUTBOUND_BLOCK_PRIVATE_ADDRESSES", EffectiveValue: boolStr(cfg.BlockPrivateOutbound), EffectiveSource: source(env("OUTBOUND_BLOCK_PRIVATE_ADDRESSES"), "", blockPrivateDefault), EnvValue: env("OUTBOUND_BLOCK_PRIVATE_ADDRESSES"), DBValue: "", DefaultValue: blockPrivateDefault, Editable: false, Conflict: false, Description: "Refuse connections from the server to private addresses for webhooks, ntfy, email, OIDC and direct SSH. Env only, and deliberately not editable here: it limits what someone with access to these settings can reach."},
		{Category: "Server", Key: "PORT", EffectiveValue: strconv.Itoa(cfg.Port), EffectiveSource: source(env("PORT"), "", "3001"), EnvValue: env("PORT"), DBValue: "", DefaultValue: "3001", Editable: false, Conflict: false, Description: "Backend API port; configure via .env"},
		{Category: "Server", Key: "APP_ENV", EffectiveValue: cfg.Env, EffectiveSource: source(env("APP_ENV"), "", envDefault("NODE_ENV", "production")), EnvValue: env("APP_ENV"), DBValue: "", DefaultValue: "production", Editable: false, Conflict: false, Description: "Environment mode (production/development)"},
		{Category: "Server", Key: "TIMEZONE", EffectiveValue: resolved.Timezone, EffectiveSource: source(envTZ, dbStr(s.Timezone), "UTC"), EnvValue: envTZ, DBValue: dbStr(s.Timezone), DefaultValue: "UTC", Editable: true, Conflict: envTZ != "" && s.Timezone != nil && *s.Timezone != "", Description: "IANA timezone (e.g. America/New_York, Europe/London)"},
		{Category: "Logging", Key: "ENABLE_LOGGING", EffectiveValue: enableLoggingStr, EffectiveSource: source(env("ENABLE_LOGGING"), dbBool(s.EnableLogging), "true"), EnvValue: env("ENABLE_LOGGING"), DBValue: dbBool(s.EnableLogging), DefaultValue: "true", Editable: true, Conflict: env("ENABLE_LOGGING") != "" && s.EnableLogging != nil, Description: "Enable backend logging to stdout"},
		{Category: "Logging", Key: "LOG_LEVEL", EffectiveValue: logLevelEffective, EffectiveSource: source(env("LOG_LEVEL"), dbStr(s.LogLevel), "info"), EnvValue: env("LOG_LEVEL"), DBValue: dbStr(s.LogLevel), DefaultValue: "info", Editable: true, Conflict: env("LOG_LEVEL") != "" && s.LogLevel != nil && *s.LogLevel != "", Description: "Log level: debug, info, warn, error"},
		{Category: "Authentication", Key: "MAX_LOGIN_ATTEMPTS", EffectiveValue: strconv.Itoa(resolved.MaxLoginAttempts), EffectiveSource: source(env("MAX_LOGIN_ATTEMPTS"), dbInt(s.MaxLoginAttempts), strconv.Itoa(cfg.MaxLoginAttempts)), EnvValue: env("MAX_LOGIN_ATTEMPTS"), DBValue: dbInt(s.MaxLoginAttempts), DefaultValue: "5", Editable: true, Conflict: env("MAX_LOGIN_ATTEMPTS") != "" && s.MaxLoginAttempts != nil, Description: "Max failed login attempts before lockout"},
		{Category: "Authentication", Key: "LOCKOUT_DURATION_MINUTES", EffectiveValue: strconv.Itoa(resolved.LockoutDurationMin), EffectiveSource: source(env("LOCKOUT_DURATION_MINUTES"), dbInt(s.LockoutDurationMinutes), "15"), EnvValue: env("LOCKOUT_DURATION_MINUTES"), DBValue: dbInt(s.LockoutDurationMinutes), DefaultValue: "15", Editable: true, Conflict: env("LOCKOUT_DURATION_MINUTES") != "" && s.LockoutDurationMinutes != nil, Description: "Lockout duration in minutes"},
		{Category: "Authentication", Key: "SESSION_INACTIVITY_TIMEOUT_MINUTES", EffectiveValue: strconv.Itoa(resolved.SessionInactivityTimeoutMin), EffectiveSource: source(env("SESSION_INACTIVITY_TIMEOUT_MINUTES"), dbInt(s.SessionInactivityTimeoutMinutes), "30"), EnvValue: env("SESSION_INACTIVITY_TIMEOUT_MINUTES"), DBValue: dbInt(s.SessionInactivityTimeoutMinutes), DefaultValue: "30", Editable: true, Conflict: env("SESSION_INACTIVITY_TIMEOUT_MINUTES") != "" && s.SessionInactivityTimeoutMinutes != nil, Description: "Session inactivity timeout in minutes"},
		{Category: "Authentication", Key: "TFA_MAX_REMEMBER_SESSIONS", EffectiveValue: strconv.Itoa(resolved.TfaMaxRememberSessions), EffectiveSource: source(env("TFA_MAX_REMEMBER_SESSIONS"), dbInt(s.TfaMaxRememberSessions), "5"), EnvValue: env("TFA_MAX_REMEMBER_SESSIONS"), DBValue: dbInt(s.TfaMaxRememberSessions), DefaultValue: "5", Editable: true, Conflict: env("TFA_MAX_REMEMBER_SESSIONS") != "" && s.TfaMaxRememberSessions != nil, Description: "Max TFA remember-me sessions per user"},
		{Category: "Password policy", Key: "PASSWORD_MIN_LENGTH", EffectiveValue: strconv.Itoa(resolved.PasswordMinLength), EffectiveSource: source(env("PASSWORD_MIN_LENGTH"), dbInt(s.PasswordMinLength), "8"), EnvValue: env("PASSWORD_MIN_LENGTH"), DBValue: dbInt(s.PasswordMinLength), DefaultValue: "8", Editable: true, Conflict: env("PASSWORD_MIN_LENGTH") != "" && s.PasswordMinLength != nil, Description: "Minimum password length"},
		{Category: "Password policy", Key: "PASSWORD_REQUIRE_UPPERCASE", EffectiveValue: boolStr(resolved.PasswordRequireUppercase), EffectiveSource: source(env("PASSWORD_REQUIRE_UPPERCASE"), dbBool(s.PasswordRequireUppercase), "true"), EnvValue: env("PASSWORD_REQUIRE_UPPERCASE"), DBValue: dbBool(s.PasswordRequireUppercase), DefaultValue: "true", Editable: true, Conflict: env("PASSWORD_REQUIRE_UPPERCASE") != "" && s.PasswordRequireUppercase != nil, Description: "Require uppercase in password"},
		{Category: "Password policy", Key: "PASSWORD_REQUIRE_LOWERCASE", EffectiveValue: boolStr(resolved.PasswordRequireLowercase), EffectiveSource: source(env("PASSWORD_REQUIRE_LOWERCASE"), dbBool(s.PasswordRequireLowercase), "true"), EnvValue: env("PASSWORD_REQUIRE_LOWERCASE"), DBValue: dbBool(s.PasswordRequireLowercase), DefaultValue: "true", Editable: true, Conflict: env("PASSWORD_REQUIRE_LOWERCASE") != "" && s.PasswordRequireLowercase != nil, Description: "Require lowercase in password"},
		{Category: "Password policy", Key: "PASSWORD_REQUIRE_NUMBER", EffectiveValue: boolStr(resolved.PasswordRequireNumber), EffectiveSource: source(env("PASSWORD_REQUIRE_NUMBER"), dbBool(s.PasswordRequireNumber), "true"), EnvValue: env("PASSWORD_REQUIRE_NUMBER"), DBValue: dbBool(s.PasswordRequireNumber), DefaultValue: "true", Editable: true, Conflict: env("PASSWORD_REQUIRE_NUMBER") != "" && s.PasswordRequireNumber != nil, Description: "Require number in password"},
		{Category: "Password policy", Key: "PASSWORD_REQUIRE_SPECIAL", EffectiveValue: boolStr(resolved.PasswordRequireSpecial), EffectiveSource: source(env("PASSWORD_REQUIRE_SPECIAL"), dbBool(s.PasswordRequireSpecial), "true"), EnvValue: env("PASSWORD_REQUIRE_SPECIAL"), DBValue: dbBool(s.PasswordRequireSpecial), DefaultValue: "true", Editable: true, Conflict: env("PASSWORD_REQUIRE_SPECIAL") != "" && s.PasswordRequireSpecial != nil, Description: "Require special char in password"},
		{Category: "Server performance", Key: "JSON_BODY_LIMIT", EffectiveValue: formatBytesEnv(resolved.JSONBodyLimitBytes), EffectiveSource: source(env("JSON_BODY_LIMIT"), dbStr(s.JSONBodyLimit), "5mb"), EnvValue: env("JSON_BODY_LIMIT"), DBValue: dbStr(s.JSONBodyLimit), DefaultValue: "5mb", Editable: true, Conflict: env("JSON_BODY_LIMIT") != "" && s.JSONBodyLimit != nil, Description: "Max JSON body size (e.g. 5mb)"},
		{Category: "Server performance", Key: "AGENT_UPDATE_BODY_LIMIT", EffectiveValue: formatBytesEnv(resolved.AgentUpdateBodyLimitBytes), EffectiveSource: source(env("AGENT_UPDATE_BODY_LIMIT"), dbStr(s.AgentUpdateBodyLimit), "5mb"), EnvValue: env("AGENT_UPDATE_BODY_LIMIT"), DBValue: dbStr(s.AgentUpdateBodyLimit), DefaultValue: "5mb", Editable: true, Conflict: env("AGENT_UPDATE_BODY_LIMIT") != "" && s.AgentUpdateBodyLimit != nil, Description: "Max agent report body size"},
		{Category: "Server performance", Key: "COMPLIANCE_BODY_LIMIT", EffectiveValue: formatBytesEnv(resolved.ComplianceBodyLimitBytes), EffectiveSource: source(env("COMPLIANCE_BODY_LIMIT"), dbStr(s.ComplianceBodyLimit), "20mb"), EnvValue: env("COMPLIANCE_BODY_LIMIT"), DBValue: dbStr(s.ComplianceBodyLimit), DefaultValue: "20mb", Editable: true, Conflict: env("COMPLIANCE_BODY_LIMIT") != "" && s.ComplianceBodyLimit != nil, Description: "Max compliance scan result body size"},
		{Category: "Server performance", Key: "AGENT_PING_BODY_LIMIT", EffectiveValue: formatBytesEnv(resolved.AgentPingBodyLimitBytes), EffectiveSource: source(env("AGENT_PING_BODY_LIMIT"), dbStr(s.AgentPingBodyLimit), "64kb"), EnvValue: env("AGENT_PING_BODY_LIMIT"), DBValue: dbStr(s.AgentPingBodyLimit), DefaultValue: "64kb", Editable: true, Conflict: env("AGENT_PING_BODY_LIMIT") != "" && s.AgentPingBodyLimit != nil, Description: "Max agent ping body size"},
		{Category: "Server performance", Key: "DB_TRANSACTION_LONG_TIMEOUT", EffectiveValue: strconv.Itoa(resolved.DBTransactionLongTimeout), EffectiveSource: source(env("DB_TRANSACTION_LONG_TIMEOUT"), dbInt(s.DBTransactionLongTimeout), "60000"), EnvValue: env("DB_TRANSACTION_LONG_TIMEOUT"), DBValue: dbInt(s.DBTransactionLongTimeout), DefaultValue: "60000", Editable: true, Conflict: env("DB_TRANSACTION_LONG_TIMEOUT") != "" && s.DBTransactionLongTimeout != nil, Description: "Long transaction timeout (ms)"},
		rebootsEnabledMeta(env("REBOOTS_ENABLED"), dbBool(s.RebootsEnabled), resolved.RebootsEnabled),
		{Category: "Patching", Key: "PATCH_RUN_STALL_TIMEOUT_MIN", EffectiveValue: strconv.Itoa(resolved.PatchRunStallTimeoutMin), EffectiveSource: source(env("PATCH_RUN_STALL_TIMEOUT_MIN"), dbInt(s.PatchRunStallTimeoutMinutes), "30"), EnvValue: env("PATCH_RUN_STALL_TIMEOUT_MIN"), DBValue: dbInt(s.PatchRunStallTimeoutMinutes), DefaultValue: "30", Editable: true, Conflict: env("PATCH_RUN_STALL_TIMEOUT_MIN") != "" && s.PatchRunStallTimeoutMinutes != nil, Description: "Minutes before stuck running patches are auto-marked as timed_out. Min 5. Picked up on the next cleanup sweep (every 10 min)."},
		{Category: "Reporting", Key: "AGENT_REPORTS_RETENTION_DAYS", EffectiveValue: strconv.Itoa(resolved.AgentReportsRetentionDays), EffectiveSource: source(env("AGENT_REPORTS_RETENTION_DAYS"), dbInt(s.AgentReportsRetentionDays), "30"), EnvValue: env("AGENT_REPORTS_RETENTION_DAYS"), DBValue: dbInt(s.AgentReportsRetentionDays), DefaultValue: "30", Editable: true, Conflict: env("AGENT_REPORTS_RETENTION_DAYS") != "" && s.AgentReportsRetentionDays != nil, Description: "Days to retain Agent Activity rows (ping, full, partial, docker, compliance) before the daily cleanup deletes them. Min 7, max 365. Picked up on the next cleanup sweep (02:00 daily)."},
		{Category: "Authentication", Key: "JWT_EXPIRES_IN", EffectiveValue: config.EffectiveJWTExpiresIn(resolved.JwtExpiresIn), EffectiveSource: jwtExpiresInSource(resolved.JwtExpiresIn, env("JWT_EXPIRES_IN"), dbStr(s.JwtExpiresIn)), EnvValue: env("JWT_EXPIRES_IN"), DBValue: dbStr(s.JwtExpiresIn), DefaultValue: "1h", Editable: true, Conflict: env("JWT_EXPIRES_IN") != "" && s.JwtExpiresIn != nil && *s.JwtExpiresIn != "", Description: "JWT access token expiration (e.g. 1h, 30m)"},
		{Category: "Authentication", Key: "AUTH_BROWSER_SESSION_COOKIES", EffectiveValue: boolStr(resolved.AuthBrowserSessionCookies), EffectiveSource: source(env("AUTH_BROWSER_SESSION_COOKIES"), dbBool(s.AuthBrowserSessionCookies), "false"), EnvValue: env("AUTH_BROWSER_SESSION_COOKIES"), DBValue: dbBool(s.AuthBrowserSessionCookies), DefaultValue: "false", Editable: true, Conflict: env("AUTH_BROWSER_SESSION_COOKIES") != "" && s.AuthBrowserSessionCookies != nil, Description: "Use browser session cookies for auth (cleared when the browser session ends; not persisted across browser restarts)"},
		{Category: "Authentication", Key: "MAX_TFA_ATTEMPTS", EffectiveValue: strconv.Itoa(resolved.MaxTfaAttempts), EffectiveSource: source(env("MAX_TFA_ATTEMPTS"), dbInt(s.MaxTfaAttempts), "5"), EnvValue: env("MAX_TFA_ATTEMPTS"), DBValue: dbInt(s.MaxTfaAttempts), DefaultValue: "5", Editable: true, Conflict: env("MAX_TFA_ATTEMPTS") != "" && s.MaxTfaAttempts != nil, Description: "Failed TFA code attempts before lockout"},
		{Category: "Authentication", Key: "TFA_LOCKOUT_DURATION_MINUTES", EffectiveValue: strconv.Itoa(resolved.TfaLockoutDurationMin), EffectiveSource: source(env("TFA_LOCKOUT_DURATION_MINUTES"), dbInt(s.TfaLockoutDurationMinutes), "30"), EnvValue: env("TFA_LOCKOUT_DURATION_MINUTES"), DBValue: dbInt(s.TfaLockoutDurationMinutes), DefaultValue: "30", Editable: true, Conflict: env("TFA_LOCKOUT_DURATION_MINUTES") != "" && s.TfaLockoutDurationMinutes != nil, Description: "Minutes locked out after exceeding TFA attempts"},
		{Category: "Authentication", Key: "TFA_REMEMBER_ME_EXPIRES_IN", EffectiveValue: resolved.TfaRememberMeExpiresIn, EffectiveSource: source(env("TFA_REMEMBER_ME_EXPIRES_IN"), dbStr(s.TfaRememberMeExpiresIn), "30d"), EnvValue: env("TFA_REMEMBER_ME_EXPIRES_IN"), DBValue: dbStr(s.TfaRememberMeExpiresIn), DefaultValue: "30d", Editable: true, Conflict: env("TFA_REMEMBER_ME_EXPIRES_IN") != "" && s.TfaRememberMeExpiresIn != nil && *s.TfaRememberMeExpiresIn != "", Description: "Remember-me token expiration (e.g. 30d, 7d)"},
		{Category: "Authentication", Key: "JWT_SECRET", EffectiveValue: maskDatabaseURL(cfg.JWTSecret), EffectiveSource: source(env("JWT_SECRET"), "", ""), EnvValue: maskEnvIfSet("JWT_SECRET"), DBValue: "", DefaultValue: "(required)", Editable: false, Conflict: false, Description: "Secret for signing JWT tokens; configure via .env only"},
		{Category: "Authentication", Key: "DEFAULT_USER_ROLE", EffectiveValue: resolved.DefaultUserRole, EffectiveSource: source(env("DEFAULT_USER_ROLE"), s.DefaultUserRole, cfg.DefaultUserRole), EnvValue: env("DEFAULT_USER_ROLE"), DBValue: s.DefaultUserRole, DefaultValue: "user", Editable: true, Conflict: env("DEFAULT_USER_ROLE") != "" && s.DefaultUserRole != "", Description: "Default role for new users"},
		{Category: "Rate limits", Key: "RATE_LIMIT_WINDOW_MS", EffectiveValue: strconv.Itoa(resolved.RateLimitWindowMs), EffectiveSource: source(env("RATE_LIMIT_WINDOW_MS"), dbInt(s.RateLimitWindowMs), "900000"), EnvValue: env("RATE_LIMIT_WINDOW_MS"), DBValue: dbInt(s.RateLimitWindowMs), DefaultValue: "900000", Editable: true, Conflict: env("RATE_LIMIT_WINDOW_MS") != "" && s.RateLimitWindowMs != nil, Description: "General rate limit window (ms)"},
		{Category: "Rate limits", Key: "RATE_LIMIT_MAX", EffectiveValue: strconv.Itoa(resolved.RateLimitMax), EffectiveSource: source(env("RATE_LIMIT_MAX"), dbInt(s.RateLimitMax), "5000"), EnvValue: env("RATE_LIMIT_MAX"), DBValue: dbInt(s.RateLimitMax), DefaultValue: "5000", Editable: true, Conflict: env("RATE_LIMIT_MAX") != "" && s.RateLimitMax != nil, Description: "Max requests per window"},
		{Category: "Rate limits", Key: "AUTH_RATE_LIMIT_WINDOW_MS", EffectiveValue: strconv.Itoa(resolved.AuthRateLimitWindowMs), EffectiveSource: source(env("AUTH_RATE_LIMIT_WINDOW_MS"), dbInt(s.AuthRateLimitWindowMs), "600000"), EnvValue: env("AUTH_RATE_LIMIT_WINDOW_MS"), DBValue: dbInt(s.AuthRateLimitWindowMs), DefaultValue: "600000", Editable: true, Conflict: env("AUTH_RATE_LIMIT_WINDOW_MS") != "" && s.AuthRateLimitWindowMs != nil, Description: "Auth rate limit window (ms)"},
		{Category: "Rate limits", Key: "AUTH_RATE_LIMIT_MAX", EffectiveValue: strconv.Itoa(resolved.AuthRateLimitMax), EffectiveSource: source(env("AUTH_RATE_LIMIT_MAX"), dbInt(s.AuthRateLimitMax), "500"), EnvValue: env("AUTH_RATE_LIMIT_MAX"), DBValue: dbInt(s.AuthRateLimitMax), DefaultValue: "500", Editable: true, Conflict: env("AUTH_RATE_LIMIT_MAX") != "" && s.AuthRateLimitMax != nil, Description: "Max auth requests per window"},
		{Category: "Rate limits", Key: "AGENT_RATE_LIMIT_WINDOW_MS", EffectiveValue: strconv.Itoa(resolved.AgentRateLimitWindowMs), EffectiveSource: source(env("AGENT_RATE_LIMIT_WINDOW_MS"), dbInt(s.AgentRateLimitWindowMs), "60000"), EnvValue: env("AGENT_RATE_LIMIT_WINDOW_MS"), DBValue: dbInt(s.AgentRateLimitWindowMs), DefaultValue: "60000", Editable: true, Conflict: env("AGENT_RATE_LIMIT_WINDOW_MS") != "" && s.AgentRateLimitWindowMs != nil, Description: "Agent API rate limit window (ms)"},
		{Category: "Rate limits", Key: "AGENT_RATE_LIMIT_MAX", EffectiveValue: strconv.Itoa(resolved.AgentRateLimitMax), EffectiveSource: source(env("AGENT_RATE_LIMIT_MAX"), dbInt(s.AgentRateLimitMax), "1000"), EnvValue: env("AGENT_RATE_LIMIT_MAX"), DBValue: dbInt(s.AgentRateLimitMax), DefaultValue: "1000", Editable: true, Conflict: env("AGENT_RATE_LIMIT_MAX") != "" && s.AgentRateLimitMax != nil, Description: "Max agent requests per window"},
		{Category: "Rate limits", Key: "PASSWORD_RATE_LIMIT_WINDOW_MS", EffectiveValue: strconv.Itoa(resolved.PasswordRateLimitWindowMs), EffectiveSource: source(env("PASSWORD_RATE_LIMIT_WINDOW_MS"), dbInt(s.PasswordRateLimitWindowMs), "900000"), EnvValue: env("PASSWORD_RATE_LIMIT_WINDOW_MS"), DBValue: dbInt(s.PasswordRateLimitWindowMs), DefaultValue: "900000", Editable: true, Conflict: env("PASSWORD_RATE_LIMIT_WINDOW_MS") != "" && s.PasswordRateLimitWindowMs != nil, Description: "Password change rate limit window (ms)"},
		{Category: "Rate limits", Key: "PASSWORD_RATE_LIMIT_MAX", EffectiveValue: strconv.Itoa(resolved.PasswordRateLimitMax), EffectiveSource: source(env("PASSWORD_RATE_LIMIT_MAX"), dbInt(s.PasswordRateLimitMax), "5"), EnvValue: env("PASSWORD_RATE_LIMIT_MAX"), DBValue: dbInt(s.PasswordRateLimitMax), DefaultValue: "5", Editable: true, Conflict: env("PASSWORD_RATE_LIMIT_MAX") != "" && s.PasswordRateLimitMax != nil, Description: "Max password changes per window"},
		{Category: "Redis", Key: "REDIS_HOST", EffectiveValue: cfg.RedisHost, EffectiveSource: source(env("REDIS_HOST"), "", "localhost"), EnvValue: env("REDIS_HOST"), DBValue: "", DefaultValue: "localhost", Editable: false, Conflict: false, Description: "Redis host; configure via .env"},
		{Category: "Redis", Key: "REDIS_PORT", EffectiveValue: strconv.Itoa(cfg.RedisPort), EffectiveSource: source(env("REDIS_PORT"), "", "6379"), EnvValue: env("REDIS_PORT"), DBValue: "", DefaultValue: "6379", Editable: false, Conflict: false, Description: "Redis port; configure via .env"},
		{Category: "Redis", Key: "REDIS_PASSWORD", EffectiveValue: maskDatabaseURL(cfg.RedisPassword), EffectiveSource: source(env("REDIS_PASSWORD"), "", ""), EnvValue: maskEnvIfSet("REDIS_PASSWORD"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Redis password; configure via .env only"},
		{Category: "Redis", Key: "REDIS_USER", EffectiveValue: orEmpty(cfg.RedisUser, " -"), EffectiveSource: source(env("REDIS_USER"), "", ""), EnvValue: env("REDIS_USER"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Redis username (Redis 6+ ACL); configure via .env"},
		{Category: "Redis", Key: "REDIS_DB", EffectiveValue: strconv.Itoa(cfg.RedisDB), EffectiveSource: source(env("REDIS_DB"), "", "0"), EnvValue: env("REDIS_DB"), DBValue: "", DefaultValue: "0", Editable: false, Conflict: false, Description: "Redis database number; configure via .env"},
		{Category: "Redis", Key: "REDIS_TLS", EffectiveValue: boolStr(cfg.RedisTLS), EffectiveSource: source(env("REDIS_TLS"), "", "false"), EnvValue: env("REDIS_TLS"), DBValue: "", DefaultValue: "false", Editable: false, Conflict: false, Description: "Enable Redis TLS; configure via .env"},
		{Category: "Redis", Key: "REDIS_TLS_VERIFY", EffectiveValue: boolStr(os.Getenv("REDIS_TLS_VERIFY") != "false"), EffectiveSource: source(env("REDIS_TLS_VERIFY"), "", "true"), EnvValue: env("REDIS_TLS_VERIFY"), DBValue: "", DefaultValue: "true", Editable: false, Conflict: false, Description: "Verify Redis TLS cert; false to skip; configure via .env"},
		{Category: "Redis", Key: "REDIS_TLS_CA", EffectiveValue: orEmpty(cfg.RedisTLSCA, " -"), EffectiveSource: source(env("REDIS_TLS_CA"), "", ""), EnvValue: env("REDIS_TLS_CA"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Redis TLS CA file path or PEM; configure via .env"},
		{Category: "Redis", Key: "REDIS_CONNECT_TIMEOUT_MS", EffectiveValue: strconv.Itoa(cfg.RedisConnectTimeout), EffectiveSource: source(env("REDIS_CONNECT_TIMEOUT_MS"), "", "60000"), EnvValue: env("REDIS_CONNECT_TIMEOUT_MS"), DBValue: "", DefaultValue: "60000", Editable: false, Conflict: false, Description: "Redis connect timeout (ms); configure via .env"},
		{Category: "Redis", Key: "REDIS_COMMAND_TIMEOUT_MS", EffectiveValue: strconv.Itoa(cfg.RedisCommandTimeout), EffectiveSource: source(env("REDIS_COMMAND_TIMEOUT_MS"), "", "60000"), EnvValue: env("REDIS_COMMAND_TIMEOUT_MS"), DBValue: "", DefaultValue: "60000", Editable: false, Conflict: false, Description: "Redis command timeout (ms); configure via .env"},
		{Category: "Encryption", Key: "AI_ENCRYPTION_KEY", EffectiveValue: maskDatabaseURL(os.Getenv("AI_ENCRYPTION_KEY")), EffectiveSource: source(maskEnvIfSet("AI_ENCRYPTION_KEY"), "", ""), EnvValue: maskEnvIfSet("AI_ENCRYPTION_KEY"), DBValue: "", DefaultValue: "(optional)", Editable: false, Conflict: false, Description: "Encryption key for AI keys, bootstrap tokens; configure via .env only"},
		{Category: "Encryption", Key: "SESSION_SECRET", EffectiveValue: maskDatabaseURL(os.Getenv("SESSION_SECRET")), EffectiveSource: source(maskEnvIfSet("SESSION_SECRET"), "", ""), EnvValue: maskEnvIfSet("SESSION_SECRET"), DBValue: "", DefaultValue: "(optional)", Editable: false, Conflict: false, Description: "Fallback encryption key; configure via .env only"},
		{Category: "Deployment", Key: "ENV_FILE", EffectiveValue: orEmpty(env("ENV_FILE"), ".env"), EffectiveSource: source(env("ENV_FILE"), "", ".env"), EnvValue: env("ENV_FILE"), DBValue: "", DefaultValue: ".env", Editable: false, Conflict: false, Description: "Path to .env file; configure via .env"},
		{Category: "Deployment", Key: "AGENTS_DIR", EffectiveValue: orEmpty(env("AGENTS_DIR"), " -"), EffectiveSource: source(env("AGENTS_DIR"), "", ""), EnvValue: env("AGENTS_DIR"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Agent binaries directory for install script; configure via .env"},
		{Category: "Deployment", Key: "AGENT_BINARIES_DIR", EffectiveValue: orEmpty(env("AGENT_BINARIES_DIR"), " -"), EffectiveSource: source(env("AGENT_BINARIES_DIR"), "", ""), EnvValue: env("AGENT_BINARIES_DIR"), DBValue: "", DefaultValue: "(empty)", Editable: false, Conflict: false, Description: "Agent binaries path; overrides AGENTS_DIR; configure via .env"},
	}
	return out
}

// maskDatabaseURL returns "hidden" when the URL is set (sensitive); " -" when empty.
func maskDatabaseURL(s string) string {
	if s == "" {
		return " -"
	}
	return "hidden"
}

// maskEnvIfSet returns "Set" if the env var is non-empty (to avoid exposing secrets), else "".
func maskEnvIfSet(key string) string {
	if os.Getenv(key) != "" {
		return "Set"
	}
	return ""
}

func jwtExpiresInSource(resolved, envVal, dbVal string) string {
	if _, ok := config.ParseJWTExpiresIn(resolved); !ok {
		return "default"
	}
	return source(envVal, dbVal, config.DefaultJWTExpiresInSetting)
}

func source(envVal, dbVal, defaultVal string) string {
	if envVal != "" {
		return "env"
	}
	if dbVal != "" {
		return "db"
	}
	return "default"
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func formatBytesEnv(n int64) string {
	for _, u := range []struct {
		size   int64
		suffix string
	}{{1 << 30, "gb"}, {1 << 20, "mb"}, {1 << 10, "kb"}} {
		if n != 0 && n%u.size == 0 {
			return strconv.FormatInt(n/u.size, 10) + u.suffix
		}
	}
	return strconv.FormatInt(n, 10) + "b"
}

// UpdateEnvironmentConfig handles PATCH /settings/environment/:key.
func (h *SettingsHandler) UpdateEnvironmentConfig(w http.ResponseWriter, r *http.Request) {
	key := chi.URLParam(r, "key")
	if key == "" {
		Error(w, http.StatusBadRequest, "Key required")
		return
	}
	if (h.cfg != nil && h.cfg.AdminMode || inWorkspace(r.Context())) && !adminModeConfigKeys[key] {
		Error(w, http.StatusForbidden, "Setting not available")
		return
	}
	var req struct {
		Value interface{} `json:"value"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Value == nil {
		Error(w, http.StatusBadRequest, "Value is required")
		return
	}
	if key == "CORS_ORIGIN" {
		v, ok := req.Value.(string)
		if !ok {
			Error(w, http.StatusBadRequest, "CORS_ORIGIN requires a string value")
			return
		}
		if err := middleware.ValidateOrigins(v); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
		if hostctx.ProcessMode() == hostctx.ModeWorkspaces && slices.Contains(middleware.ParseOrigins(v), "*") {
			Error(w, http.StatusBadRequest, "CORS_ORIGIN cannot be * on a server with workspaces, because every unknown name would open this server. List its addresses, for example https://patchmon.example.com")
			return
		}
		if address := hostctx.WorkspaceInOrigins(r.Context(), v); address != "" {
			Error(w, http.StatusBadRequest, address+" is the address of a workspace. CORS_ORIGIN lists only the addresses of this server itself; with that address in it, the workspace would stay closed after the next restart")
			return
		}
	}
	if key == "JWT_EXPIRES_IN" {
		v, _ := req.Value.(string)
		if err := config.ValidateJWTExpiresIn(v); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if config.IsBodyLimitKey(key) {
		v, _ := req.Value.(string)
		if err := config.ValidateBodyLimit(key, v); err != nil {
			Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	slog.Debug("env config update", "key", key, "value", req.Value)
	var err error
	if key == "DEFAULT_USER_ROLE" {
		role, ok := req.Value.(string)
		if !ok {
			Error(w, http.StatusBadRequest, "DEFAULT_USER_ROLE requires a string value")
			return
		}
		if role = strings.TrimSpace(role); role == "" {
			Error(w, http.StatusBadRequest, "Value is required")
			return
		}
		req.Value = role
		_, err = h.settings.Edit(r.Context(), func(perms *store.PermissionsStore, s *models.Settings) error {
			callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
			if role != s.DefaultUserRole && !canGrantRole(r.Context(), perms, callerRole, role) {
				return settingsRefusal("You cannot set the default role to a role you are not allowed to grant: " + role)
			}
			s.DefaultUserRole = role
			return nil
		})
	} else {
		var s *models.Settings
		if s, err = h.settings.GetFirst(r.Context()); err != nil {
			Error(w, http.StatusInternalServerError, "Failed to load settings")
			return
		}
		if err = h.settings.UpdateConfigKey(r.Context(), s.ID, key, req.Value); err != nil {
			err = invalidSetting{err}
		}
	}
	if err != nil {
		slog.Error("env config update failed", "key", key, "error", err)
		writeSettingsEditError(w, err, "Failed to update settings")
		return
	}
	h.invalidateContextCaches(r.Context())
	if h.audit != nil {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		if err := h.audit.Record(r.Context(), newAuditEntry(r, "environment_setting_changed", actor, "", true, map[string]any{"key": key, "value": req.Value})); err != nil {
			slog.Warn("env config: audit write failed", "key", key, "error", err)
		}
	}
	slog.Debug("env config update saved", "key", key)
	msg := "Saved. The new value is in effect."
	if startupOnlyConfigKeys[key] {
		msg = "Saved. Restart the application for this change to take effect."
	}
	JSON(w, http.StatusOK, map[string]string{"message": msg})
}

// rebootsEnabledMeta describes REBOOTS_ENABLED, which can only block: the source is the side that blocks.
func rebootsEnabledMeta(envVal, dbVal string, effective bool) envVarMeta {
	envBlocks := !config.EnvRebootsEnabled()
	dbBlocks := dbVal == "false"
	src, why := "default", "Reboots are allowed."
	switch {
	case envBlocks:
		src, why = "env", "Reboots are blocked by REBOOTS_ENABLED in the server environment."
	case dbBlocks:
		src, why = "db", "Reboots are blocked by this setting."
	case dbVal != "":
		src = "db"
	}
	return envVarMeta{Category: "Patching", Key: "REBOOTS_ENABLED", EffectiveValue: boolStr(effective), EffectiveSource: src, EnvValue: envVal, DBValue: dbVal,
		DefaultValue: "true", Editable: true, Conflict: envBlocks && dbVal != "",
		Description: why + " Set to false to block every reboot PatchMon would send: manual, bulk, after a patch run and from policies. It can only block: false here or in the server environment wins over true anywhere else. Reboots already sent to an agent are not recalled."}
}

// adminModeConfigKeys are the settings a context admin may see and change under ADMIN_MODE or in a workspace. REBOOTS_ENABLED
// is here because it can only block reboots in the admin's own context.
var adminModeConfigKeys = map[string]bool{"TIMEZONE": true, "REBOOTS_ENABLED": true}

// startupOnlyConfigKeys are wired into middleware or the logger when the process
// boots, so a saved value sits unused until a restart. Everything else resolves
// per request through ConfigResolver, whose cache this handler has just
// invalidated, and so applies immediately.
var startupOnlyConfigKeys = map[string]bool{
	"CORS_ORIGIN":                 true,
	"ENABLE_LOGGING":              true,
	"LOG_LEVEL":                   true,
	"ENABLE_HSTS":                 true,
	"TRUST_PROXY":                 true,
	"DB_TRANSACTION_LONG_TIMEOUT": true,
}

func orEmpty(s, fallback string) string {
	if s != "" {
		return s
	}
	return fallback
}

// billingInPortal reports a Cloud context whose billing is managed in the client portal: billed there, or no billing service here.
func (h *SettingsHandler) billingInPortal(r *http.Request) bool {
	if h.cfg == nil || !h.cfg.AdminMode {
		return false
	}
	entry := hostctx.EntryFromContext(r.Context())
	if entry == nil {
		return false
	}
	return entry.BillingSource == "sirius" || strings.TrimSpace(h.cfg.BillingServiceURL) == ""
}

func (h *SettingsHandler) clientPortalURL(ctx context.Context) string {
	if inWorkspace(ctx) {
		return ""
	}
	return h.cfg.ClientPortalURL()
}

// GetPublic handles GET /settings/public (read-only settings for all authenticated users).
func (h *SettingsHandler) GetPublic(w http.ResponseWriter, r *http.Request) {
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		// No settings row — resolve timezone from env/config defaults (no DB value).
		adminMode := h.cfg != nil && h.cfg.AdminMode
		JSON(w, http.StatusOK, addPortalLinks(h.cfg, r, markWorkspace(r.Context(), map[string]interface{}{
			"billing_portal":           h.billingInPortal(r),
			"client_portal_url":        h.clientPortalURL(r.Context()),
			"auto_update":              false,
			"alerts_enabled":           true,
			"timezone":                 config.ResolveTimezone(nil, ContextConfig(r.Context(), h.cfg)),
			"admin_mode":               adminMode,
			"signup_available":         !managedServer(r.Context(), h.cfg),
			"calendar_feeds_enabled":   true,
			"calendar_feed_max_detail": store.CalendarDetailMinimal,
		})))
		return
	}

	// Re-resolve timezone from this context's DB settings (not the startup-frozen h.resolved).
	// This ensures each context gets its own timezone in multi-context mode.
	timezone := config.ResolveTimezone(s.Timezone, ContextConfig(r.Context(), h.cfg))

	adminMode := h.cfg != nil && h.cfg.AdminMode
	JSON(w, http.StatusOK, addPortalLinks(h.cfg, r, markWorkspace(r.Context(), map[string]interface{}{
		"billing_portal":    h.billingInPortal(r),
		"client_portal_url": h.clientPortalURL(r.Context()),
		"auto_update":       s.AutoUpdate,
		"alerts_enabled":    s.AlertsEnabled,
		"logo_dark":         s.LogoDark,
		"logo_light":        s.LogoLight,
		"favicon":           s.Favicon,
		"updated_at":        s.UpdatedAt,
		"timezone":          timezone,
		"admin_mode":        adminMode,
		"signup_available":  !managedServer(r.Context(), h.cfg),
		// Exposed publicly so every authenticated user viewing hosts can render
		// the Reporting pill correctly (green/amber/red boundary is computed as
		// multiples of update_interval). Non-sensitive — just the agent
		// reporting cadence in minutes.
		"update_interval":          s.UpdateInterval,
		"calendar_feeds_enabled":   s.CalendarFeedsEnabled,
		"calendar_feed_max_detail": s.CalendarFeedMaxDetail,
	})))
}

// Update handles PATCH or PUT /settings.
func (h *SettingsHandler) Update(w http.ResponseWriter, r *http.Request) {
	var req map[string]interface{}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if managedServer(r.Context(), h.cfg) {
		delete(req, "signupEnabled")
		delete(req, "signup_enabled")
	}
	provider, _ := getReqString(req, "ai_provider", "aiProvider")
	aiKey, _ := getReqString(req, "ai_api_key", "aiApiKey")
	if msg := aiProviderRefusal(provider, aiKey); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}

	stored, err := h.settings.GetFirst(r.Context())
	if err != nil {
		writeSettingsEditError(w, err, "Failed to update settings")
		return
	}
	scans, msg := takeComplianceDefaults(req, stored)
	if msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	if !scans.Empty() && !roleHasPermission(r, h.permissions, "can_manage_hosts") {
		writePolicyPermissionError(w, errIntegrationsPermission)
		return
	}

	var before models.Settings
	s, err := h.settings.Edit(r.Context(), func(perms *store.PermissionsStore, s *models.Settings) error {
		before = *s
		if err := applySettingsUpdate(s, req, h.enc); err != nil {
			return invalidSetting{err}
		}
		callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
		if role, refused := ungrantableRoleChange(r.Context(), perms, h.cfg, callerRole, &before, s); refused {
			if s.DefaultUserRole == before.DefaultUserRole {
				return settingsRefusal("You cannot turn on sign-up, because new accounts would get a role you are not allowed to grant: " + role)
			}
			return settingsRefusal("You cannot set the default role to a role you are not allowed to grant: " + role)
		}
		return restrictedDiscordChange(r, perms, &before, s)
	})
	if err != nil {
		writeSettingsEditError(w, err, "Failed to update settings")
		return
	}
	if !scans.Empty() {
		if err := h.writeComplianceDefaults(r, scans); err != nil {
			if writePolicyPermissionError(w, err) {
				return
			}
			slog.Error("settings: compliance defaults not written to the default policy", "error", err)
			Error(w, http.StatusInternalServerError, "The other settings were saved, but the compliance settings were not")
			return
		}
		if stored, err := h.settings.GetFirst(r.Context()); err == nil {
			s = stored
		}
	}
	h.invalidateContextCaches(r.Context())

	intervalChanged := s.UpdateInterval != before.UpdateInterval && s.UpdateInterval > 0
	cacheRefreshChanged := s.PackageCacheRefreshMode != before.PackageCacheRefreshMode || s.PackageCacheRefreshMaxAge != before.PackageCacheRefreshMaxAge
	aptDisableRetriesChanged := s.AptDisableRetries != before.AptDisableRetries
	if h.registry != nil && (intervalChanged || cacheRefreshChanged || aptDisableRetriesChanged) {
		msg := map[string]interface{}{
			"type":                          "settings_update",
			"update_interval":               s.UpdateInterval,
			"package_cache_refresh_mode":    s.PackageCacheRefreshMode,
			"package_cache_refresh_max_age": s.PackageCacheRefreshMaxAge,
			"apt_disable_retries":           s.AptDisableRetries,
		}
		pushed := 0
		// Scoped to the caller's context: the registry pools every context this
		// process serves, so an unscoped fan-out would push one context's
		// settings onto every other context's agents.
		scope := hostctx.TenantHostKey(r.Context())
		for _, apiID := range h.registry.GetConnectedApiIDs(scope) {
			if err := h.registry.SendJSONScoped(apiID, scope, msg); err != nil {
				slog.Warn("failed to push settings_update to agent", logref.AgentKey, logref.Agent(apiID), "error", err)
			} else {
				pushed++
			}
		}
		if pushed > 0 {
			slog.Info("pushed settings_update to connected agents", "interval", s.UpdateInterval, "count", pushed)
		}
	}

	JSON(w, http.StatusOK, settingsToResponse(s, h.enc))
}

func settingsToResponse(s *models.Settings, enc *util.Encryption) map[string]interface{} {
	discordSecretSet := false
	if s.DiscordClientSecret != nil && *s.DiscordClientSecret != "" && enc != nil {
		_, err := enc.Decrypt(*s.DiscordClientSecret)
		discordSecretSet = err == nil
	}
	res := map[string]interface{}{
		"id": s.ID, "server_url": s.ServerURL, "server_protocol": s.ServerProtocol,
		"server_host": s.ServerHost, "server_port": s.ServerPort,
		"created_at": s.CreatedAt, "updated_at": s.UpdatedAt,
		"update_interval": s.UpdateInterval, "auto_update": s.AutoUpdate,
		"default_compliance_mode": s.DefaultComplianceMode, "compliance_scan_interval": s.ComplianceScanInterval,
		"package_cache_refresh_mode": s.PackageCacheRefreshMode, "package_cache_refresh_max_age": s.PackageCacheRefreshMaxAge,
		"apt_disable_retries":      s.AptDisableRetries,
		"calendar_feeds_enabled":   s.CalendarFeedsEnabled,
		"calendar_feed_max_detail": s.CalendarFeedMaxDetail,
		"github_repo_url":          s.GithubRepoURL,
		"ssh_key_path":             s.SSHKeyPath, "repository_type": s.RepositoryType,
		"last_update_check": s.LastUpdateCheck, "latest_version": s.LatestVersion,
		"update_available": s.UpdateAvailable,
		"signup_enabled":   s.SignupEnabled, "default_user_role": s.DefaultUserRole,
		"ignore_ssl_self_signed": s.IgnoreSSLSelfSigned,
		"logo_dark":              s.LogoDark, "logo_light": s.LogoLight, "favicon": s.Favicon,
		"metrics_enabled": s.MetricsEnabled, "metrics_anonymous_id": s.MetricsAnonymousID,
		"metrics_last_sent":            s.MetricsLastSent,
		"show_github_version_on_login": s.ShowGithubVersionOnLogin,
		"ai_enabled":                   s.AiEnabled, "ai_provider": s.AiProvider, "ai_model": s.AiModel,
		"alerts_enabled":        s.AlertsEnabled,
		"discord_oauth_enabled": s.DiscordOAuthEnabled, "discord_client_id": s.DiscordClientID,
		"discord_client_secret_set": discordSecretSet,
		"discord_redirect_uri":      s.DiscordRedirectURI, "discord_button_text": s.DiscordButtonText,
	}
	return res
}

// getReqString returns string from req for key or altKey (camelCase fallback).
func getReqString(req map[string]interface{}, key, altKey string) (string, bool) {
	if v, ok := req[key].(string); ok && v != "" {
		return v, true
	}
	if v, ok := req[altKey].(string); ok && v != "" {
		return v, true
	}
	return "", false
}

// getReqStringOrEmpty returns string from req for key or altKey; ok is true if key exists (even if empty).
func getReqStringOrEmpty(req map[string]interface{}, key, altKey string) (string, bool) {
	if v, ok := req[key].(string); ok {
		return v, true
	}
	if v, ok := req[altKey].(string); ok {
		return v, true
	}
	return "", false
}

// getReqBool returns bool from req for key or altKey.
func getReqBool(req map[string]interface{}, key, altKey string) (bool, bool) {
	if v, ok := req[key].(bool); ok {
		return v, true
	}
	if v, ok := req[altKey].(bool); ok {
		return v, true
	}
	return false, false
}

// getReqFloat64 returns float64 from req for key or altKey (for JSON numbers).
func getReqFloat64(req map[string]interface{}, key, altKey string) (float64, bool) {
	if v, ok := req[key].(float64); ok {
		return v, true
	}
	if v, ok := req[altKey].(float64); ok {
		return v, true
	}
	return 0, false
}

// constructServerURL builds a server URL from protocol, host, and port.
// Omits port for default ports (80 for http, 443 for https).
func constructServerURL(protocol, host string, port int) string {
	proto := strings.ToLower(protocol)
	if (proto == "https" && port == 443) || (proto == "http" && port == 80) {
		return proto + "://" + host
	}
	return proto + "://" + host + ":" + strconv.Itoa(port)
}

// Interpolated into generated install scripts across three sinks with different
// escaping rules: double-quoted sh, double-quoted PowerShell (backtick escapes),
// and single-quoted sh inside pct exec. Widening this set means checking all three.
// [ ] are for IPv6 literals; safe only because every expansion is quoted.
// Go's `$` is end-of-text, not end-of-line: do not add (?m).
var serverURLSafeChars = regexp.MustCompile(`^[A-Za-z0-9._:/\[\]-]+$`)

var serverHostSafeChars = regexp.MustCompile(`^[A-Za-z0-9._:\[\]-]+$`)

func validateServerURL(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > 2048 {
		return errors.New("server URL is too long")
	}
	if !serverURLSafeChars.MatchString(raw) {
		return errors.New("server URL contains disallowed characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("server URL is not a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("server URL must use http or https")
	}
	if u.Host == "" {
		return errors.New("server URL must include a host")
	}
	// url.Parse does not range-check the port unless asked.
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("server URL port must be between 1 and 65535")
		}
	}
	return nil
}

func validateServerURLParts(protocol, host string, port int, hasProtocol, hasHost, hasPort bool) error {
	if hasProtocol {
		switch strings.ToLower(protocol) {
		case "http", "https":
		default:
			return errors.New("server protocol must be http or https")
		}
	}
	if hasHost {
		if host == "" || len(host) > 253 || !serverHostSafeChars.MatchString(host) {
			return errors.New("server host is not a valid hostname")
		}
	}
	if hasPort && (port < 1 || port > 65535) {
		return errors.New("server port must be between 1 and 65535")
	}
	return nil
}

func applySettingsUpdate(s *models.Settings, req map[string]interface{}, enc *util.Encryption) error {
	urlVal, hasExplicitURL := getReqString(req, "server_url", "serverUrl")
	protoVal, hasProtocolVal := getReqString(req, "server_protocol", "serverProtocol")
	hostVal, hasHostVal := getReqString(req, "server_host", "serverHost")
	portVal, hasPortVal := getReqFloat64(req, "server_port", "serverPort")

	// Validate before mutating so a rejection leaves settings untouched.
	if hasExplicitURL {
		if err := validateServerURL(urlVal); err != nil {
			return err
		}
	}
	if err := validateServerURLParts(protoVal, hostVal, int(portVal), hasProtocolVal, hasHostVal, hasPortVal); err != nil {
		return err
	}

	if hasExplicitURL {
		s.ServerURL = urlVal
	}
	if hasProtocolVal {
		s.ServerProtocol = protoVal
	}
	if hasHostVal {
		s.ServerHost = hostVal
	}
	if hasPortVal {
		s.ServerPort = int(portVal)
	}
	// Derive server_url from protocol/host/port when any of those were updated (matches Node backend behavior).
	// Only derive when server_url was not explicitly sent (explicit URL takes precedence).
	if !hasExplicitURL && (hasProtocolVal || hasHostVal || hasPortVal) {
		// Built from a mix of new and stored values, so validate the result:
		// validateServerURLParts only saw the fields this request supplied.
		candidate := constructServerURL(s.ServerProtocol, s.ServerHost, s.ServerPort)
		if err := validateServerURL(candidate); err != nil {
			return err
		}
		s.ServerURL = candidate
	}
	if v, ok := getReqFloat64(req, "update_interval", "updateInterval"); ok {
		s.UpdateInterval = int(v)
	}
	if v, ok := getReqBool(req, "auto_update", "autoUpdate"); ok {
		s.AutoUpdate = v
	}
	if v, ok := getReqString(req, "package_cache_refresh_mode", "packageCacheRefreshMode"); ok {
		if v == "always" || v == "if_stale" || v == "never" {
			s.PackageCacheRefreshMode = v
		}
	}
	if v, ok := getReqFloat64(req, "package_cache_refresh_max_age", "packageCacheRefreshMaxAge"); ok {
		val := int(v)
		if val >= 1 && val <= 1440 {
			s.PackageCacheRefreshMaxAge = val
		}
	}
	if v, ok := getReqBool(req, "apt_disable_retries", "aptDisableRetries"); ok {
		s.AptDisableRetries = v
	}
	if v, ok := getReqBool(req, "calendar_feeds_enabled", "calendarFeedsEnabled"); ok {
		s.CalendarFeedsEnabled = v
	}
	if v, ok := getReqString(req, "calendar_feed_max_detail", "calendarFeedMaxDetail"); ok {
		if !store.ValidCalendarDetail(v) {
			return errors.New("calendar_feed_max_detail must be minimal or full")
		}
		s.CalendarFeedMaxDetail = v
	}
	if v, ok := getReqString(req, "github_repo_url", "githubRepoUrl"); ok {
		s.GithubRepoURL = v
	}
	if v, ok := getReqString(req, "ssh_key_path", "sshKeyPath"); ok {
		s.SSHKeyPath = &v
	}
	if v, ok := getReqString(req, "repository_type", "repositoryType"); ok {
		s.RepositoryType = v
	}
	if v, ok := getReqBool(req, "signup_enabled", "signupEnabled"); ok {
		s.SignupEnabled = v
	}
	if v, _ := getReqString(req, "default_user_role", "defaultUserRole"); strings.TrimSpace(v) != "" {
		s.DefaultUserRole = strings.TrimSpace(v)
	}
	if v, ok := getReqBool(req, "ignore_ssl_self_signed", "ignoreSslSelfSigned"); ok {
		s.IgnoreSSLSelfSigned = v
	}
	if v, ok := getReqString(req, "logo_dark", "logoDark"); ok {
		s.LogoDark = &v
	}
	if v, ok := getReqString(req, "logo_light", "logoLight"); ok {
		s.LogoLight = &v
	}
	if v, ok := getReqString(req, "favicon", "favicon"); ok {
		s.Favicon = &v
	}
	if v, ok := getReqBool(req, "show_github_version_on_login", "showGithubVersionOnLogin"); ok {
		s.ShowGithubVersionOnLogin = v
	}
	if v, ok := getReqBool(req, "alerts_enabled", "alertsEnabled"); ok {
		s.AlertsEnabled = v
	}
	if v, ok := getReqBool(req, "discord_oauth_enabled", "discordOauthEnabled"); ok {
		s.DiscordOAuthEnabled = v
	}
	if v, ok := getReqStringOrEmpty(req, "discord_client_id", "discordClientId"); ok {
		s.DiscordClientID = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqStringOrEmpty(req, "discord_redirect_uri", "discordRedirectUri"); ok {
		s.DiscordRedirectURI = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqString(req, "discord_button_text", "discordButtonText"); ok {
		s.DiscordButtonText = &v
	}
	if v, ok := getReqStringOrEmpty(req, "discord_client_secret", "discordClientSecret"); ok {
		if v == "" {
			s.DiscordClientSecret = nil
		} else {
			encrypted, err := encryptSecret(enc, "discord_client_secret", v)
			if err != nil {
				return err
			}
			s.DiscordClientSecret = &encrypted
		}
	}
	// AI settings
	if v, ok := getReqBool(req, "ai_enabled", "aiEnabled"); ok {
		s.AiEnabled = v
	}
	newAIKey, _ := getReqString(req, "ai_api_key", "aiApiKey")
	if v, ok := getReqString(req, "ai_provider", "aiProvider"); ok && allowedProviders[v] {
		setAIProvider(s, v, strings.TrimSpace(newAIKey) != "")
	}
	if v, ok := getReqString(req, "ai_model", "aiModel"); ok {
		s.AiModel = &v
		if v == "" {
			s.AiModel = nil
		}
	}
	if newAIKey != "" {
		encrypted, err := encryptSecret(enc, "ai_api_key", newAIKey)
		if err != nil {
			return err
		}
		s.AiAPIKey = &encrypted
	}
	return nil
}

// logoUploadReq is the request body for POST /settings/logos/upload.
type logoUploadReq struct {
	LogoType    string `json:"logoType"`
	FileContent string `json:"fileContent"`
	FileName    string `json:"fileName"`
}

// logoResetReq is the request body for POST /settings/logos/reset.
type logoResetReq struct {
	LogoType string `json:"logoType"`
}

// UploadLogo handles POST /api/v1/settings/logos/upload.
// Accepts JSON with logoType (dark|light|favicon), fileContent (base64 or data URL), fileName.
// Stores logo in database; no filesystem writes.
func (h *SettingsHandler) UploadLogo(w http.ResponseWriter, r *http.Request) {
	var req logoUploadReq
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.LogoType == "" || req.FileContent == "" {
		Error(w, http.StatusBadRequest, "Logo type and file content are required")
		return
	}
	if req.LogoType != "dark" && req.LogoType != "light" && req.LogoType != "favicon" {
		Error(w, http.StatusBadRequest, "Logo type must be 'dark', 'light', or 'favicon'")
		return
	}

	const maxFileSize = 5 * 1024 * 1024 // 5MB
	estimatedSize := (len(req.FileContent) * 3) / 4
	if estimatedSize > maxFileSize {
		Error(w, http.StatusBadRequest, "File size exceeds maximum allowed (5MB)")
		return
	}

	var rawBase64 string
	if strings.HasPrefix(req.FileContent, "data:") {
		idx := strings.Index(req.FileContent, ",")
		if idx < 0 {
			Error(w, http.StatusBadRequest, "Invalid data URL format")
			return
		}
		rawBase64 = req.FileContent[idx+1:]
	} else {
		rawBase64 = req.FileContent
	}
	fileBuf, err := base64.StdEncoding.DecodeString(rawBase64)
	if err != nil {
		Error(w, http.StatusBadRequest, "Invalid base64 file content")
		return
	}

	// Magic byte validation
	pngMagic := []byte{0x89, 0x50, 0x4e, 0x47}
	jpegMagic := []byte{0xff, 0xd8, 0xff}
	isPng := len(fileBuf) >= 4 && string(fileBuf[:4]) == string(pngMagic)
	isJpeg := len(fileBuf) >= 3 && string(fileBuf[:3]) == string(jpegMagic)
	isSvg := len(fileBuf) >= 100 && strings.Contains(string(fileBuf[:100]), "<svg")

	var contentType string
	if isPng {
		contentType = "image/png"
	} else if isJpeg {
		contentType = "image/jpeg"
	} else if isSvg {
		clean, err := sanitizeSVG(fileBuf)
		if err != nil {
			Error(w, http.StatusBadRequest, "Invalid SVG file")
			return
		}
		fileBuf = clean
		contentType = "image/svg+xml"
	} else {
		Error(w, http.StatusBadRequest, "Invalid file type. Allowed: PNG, JPEG, SVG")
		return
	}

	logoPath := "/api/v1/settings/logos/" + req.LogoType
	if _, err := h.settings.Edit(r.Context(), func(_ *store.PermissionsStore, s *models.Settings) error {
		switch req.LogoType {
		case "dark":
			s.LogoDark = &logoPath
			s.LogoDarkData = fileBuf
			s.LogoDarkContentType = &contentType
		case "light":
			s.LogoLight = &logoPath
			s.LogoLightData = fileBuf
			s.LogoLightContentType = &contentType
		case "favicon":
			s.Favicon = &logoPath
			s.FaviconData = fileBuf
			s.FaviconContentType = &contentType
		}
		return nil
	}); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update settings")
		return
	}

	size := int64(len(fileBuf))
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":       req.LogoType + " logo uploaded successfully",
		"fileName":      "logo_" + req.LogoType,
		"path":          logoPath,
		"size":          size,
		"sizeFormatted": strconv.FormatFloat(float64(size)/1024, 'f', 1, 64) + " KB",
	})
}

// ResetLogo handles POST /api/v1/settings/logos/reset.
func (h *SettingsHandler) ResetLogo(w http.ResponseWriter, r *http.Request) {
	var req logoResetReq
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.LogoType == "" {
		Error(w, http.StatusBadRequest, "Logo type is required")
		return
	}
	if req.LogoType != "dark" && req.LogoType != "light" && req.LogoType != "favicon" {
		Error(w, http.StatusBadRequest, "Logo type must be 'dark', 'light', or 'favicon'")
		return
	}

	if _, err := h.settings.Edit(r.Context(), func(_ *store.PermissionsStore, s *models.Settings) error {
		switch req.LogoType {
		case "dark":
			s.LogoDark = nil
			s.LogoDarkData = nil
			s.LogoDarkContentType = nil
		case "light":
			s.LogoLight = nil
			s.LogoLightData = nil
			s.LogoLightContentType = nil
		case "favicon":
			s.Favicon = nil
			s.FaviconData = nil
			s.FaviconContentType = nil
		}
		return nil
	}); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update settings")
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":  req.LogoType + " logo reset to default successfully",
		"logoType": req.LogoType,
	})
}

// GetLogo handles GET /api/v1/settings/logos/{type} (public, no auth).
// Streams custom logo bytes from database. Returns 404 if no custom logo.
func (h *SettingsHandler) GetLogo(w http.ResponseWriter, r *http.Request) {
	logoType := chi.URLParam(r, "type")
	if logoType != "dark" && logoType != "light" && logoType != "favicon" {
		Error(w, http.StatusBadRequest, "Logo type must be 'dark', 'light', or 'favicon'")
		return
	}

	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}

	var data []byte
	var contentType string
	switch logoType {
	case "dark":
		data = s.LogoDarkData
		if s.LogoDarkContentType != nil {
			contentType = *s.LogoDarkContentType
		}
	case "light":
		data = s.LogoLightData
		if s.LogoLightContentType != nil {
			contentType = *s.LogoLightContentType
		}
	case "favicon":
		data = s.FaviconData
		if s.FaviconContentType != nil {
			contentType = *s.FaviconContentType
		}
	}

	if len(data) == 0 {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", logoCSP)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(data)
}
