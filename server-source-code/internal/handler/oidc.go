package handler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/netguard"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// OidcHandler handles OIDC authentication routes.
type OidcHandler struct {
	cfg         *config.Config
	resolvedCfg *config.ResolvedConfig
	oidcStore   *store.OidcSessionStore
	users       *store.UsersStore
	auth        *AuthHandler
	settings    *store.SettingsStore
	enc         *util.Encryption
	log         *slog.Logger
	lic         *license.Service
	portal      *PortalHandoffHandler

	// clientMu protects entries, keyed by context.
	clientMu sync.RWMutex
	entries  map[string]*oidcContextEntry
	// entryMu holds a per-context mutex, so a slow provider discovery in one
	// context does not block another. Mirrors PoolCache.hostLock.
	entryMu sync.Map

	probeMu    sync.Mutex
	probes     map[string]*providerProbe
	probeLocks sync.Map
	probeHTTP  *http.Client
}

// The TTLs also cap how often unauthenticated callers can make us probe the
// provider. One failed probe is not an outage: it takes providerFailuresNeeded
// in a row, re-checked after providerRecheckTTL.
const (
	providerProbeTimeout   = 3 * time.Second
	providerProbeTTL       = 30 * time.Second
	providerRecheckTTL     = 5 * time.Second
	providerDownTTL        = 10 * time.Second
	providerFailuresNeeded = 2
	providerFailureWindow  = time.Minute
)

type providerProbe struct {
	issuer      string
	identity    string
	unreachable bool
	reason      string
	failures    int
	probedAt    time.Time
	expiresAt   time.Time
}

// Eviction on settings save is the primary invalidation; the TTL is a backstop.
const oidcClientTTL = 10 * time.Minute

const oidcBuildTimeout = 10 * time.Second

type oidcContextEntry struct {
	client   *oidc.Client
	resolved *config.ResolvedOidcConfig
	// True when all required fields are present, even if the provider is down.
	configuredValid bool
	expiresAt       time.Time
	identity        string
}

func (e *oidcContextEntry) usable(identity string) bool {
	return e != nil && e.identity == identity && time.Now().Before(e.expiresAt)
}

// NewOidcHandler creates a new OIDC handler.
func NewOidcHandler(cfg *config.Config, resolved *config.ResolvedOidcConfig, resolvedCfg *config.ResolvedConfig, client *oidc.Client, configuredValid bool, oidcStore *store.OidcSessionStore, users *store.UsersStore, auth *AuthHandler, settings *store.SettingsStore, enc *util.Encryption, log *slog.Logger) *OidcHandler {
	h := &OidcHandler{
		cfg:         cfg,
		resolvedCfg: resolvedCfg,
		oidcStore:   oidcStore,
		users:       users,
		auth:        auth,
		settings:    settings,
		enc:         enc,
		log:         log,
		entries:     map[string]*oidcContextEntry{},
	}
	// Seed the default context ("" key) from the startup resolve.
	h.entries[""] = &oidcContextEntry{
		client:          client,
		resolved:        resolved,
		configuredValid: configuredValid,
		expiresAt:       time.Now().Add(oidcClientTTL),
	}
	return h
}

// entryLock returns the per-context mutex.
func (h *OidcHandler) entryLock(key string) *sync.Mutex {
	v, _ := h.entryMu.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// entryFor returns the OIDC entry for ctx's context, building it on first use.
// Never nil; an unconfigured context yields a zero entry.
func (h *OidcHandler) entryFor(ctx context.Context) *oidcContextEntry {
	key, identity := hostctx.TenantHostKey(ctx), hostctx.Identity(ctx)

	h.clientMu.RLock()
	e := h.entries[key]
	h.clientMu.RUnlock()
	if e.usable(identity) {
		return e
	}

	lock := h.entryLock(key)
	lock.Lock()
	defer lock.Unlock()

	// Re-check: another request may have built it while we waited.
	h.clientMu.RLock()
	e = h.entries[key]
	h.clientMu.RUnlock()
	if e.usable(identity) {
		return e
	}

	// Build off a context that survives client disconnect, so an abandoned
	// request cannot cache a negative result. WithoutCancel keeps ctx values.
	buildCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), oidcBuildTimeout)
	defer cancel()

	built, err := h.buildEntry(buildCtx)
	if err != nil {
		// Keep the previous entry rather than caching a negative result.
		if h.log != nil {
			h.log.Warn("OIDC settings read failed, keeping previous configuration", "error", err)
		}
		h.clientMu.RLock()
		prev := h.entries[key]
		h.clientMu.RUnlock()
		if prev != nil && prev.identity == identity {
			return prev
		}
		return &oidcContextEntry{expiresAt: time.Now()}
	}

	built.identity = identity
	h.clientMu.Lock()
	h.entries[key] = built
	h.clientMu.Unlock()
	return built
}

// buildEntry resolves this context's OIDC settings and constructs its client.
// oidc.NewClient performs no I/O; discovery is deferred to first use.
func (h *OidcHandler) buildEntry(ctx context.Context) (*oidcContextEntry, error) {
	empty := &oidcContextEntry{expiresAt: time.Now().Add(oidcClientTTL)}
	if h.settings == nil {
		return empty, nil
	}
	// Read the row here: ResolveOidcConfig treats a read failure as "no DB
	// settings" and falls back to env, which hides the difference.
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		return nil, err
	}
	oidcResolved, _ := config.ResolveOidcConfig(ctx, ContextConfig(ctx, h.cfg), func(context.Context) (*models.Settings, error) {
		return s, nil
	})
	clientSecret, ok := OidcClientSecret(oidcResolved, h.enc)
	if !ok {
		if h.log != nil {
			h.log.Warn(OidcSecretUnreadableWarning, "context", hostctx.TenantHostKey(ctx))
		}
		return empty, nil
	}
	valid := oidcResolved.Enabled && oidcResolved.IssuerURL != "" && oidcResolved.ClientID != "" && clientSecret != "" && oidcResolved.RedirectURI != ""
	if !valid {
		return empty, nil
	}
	resolvedPtr := &oidcResolved
	c, _ := oidc.NewClient(ctx, oidc.Config{
		IssuerURL:    oidcResolved.IssuerURL,
		ClientID:     oidcResolved.ClientID,
		ClientSecret: clientSecret,
		RedirectURI:  oidcResolved.RedirectURI,
		Scopes:       oidcResolved.Scopes,
	})
	return &oidcContextEntry{
		client:          c,
		resolved:        resolvedPtr,
		configuredValid: true,
		expiresAt:       time.Now().Add(oidcClientTTL),
	}, nil
}

// evictOidcClient drops this context's cached entry.
func (h *OidcHandler) evictOidcClient(ctx context.Context) {
	h.EvictHost(hostctx.TenantHostKey(ctx))
}

// EvictHost drops a named context's cached entry. Satisfies hostctx.HostEvictor.
func (h *OidcHandler) EvictHost(host string) {
	if h == nil {
		return
	}
	// Per-key lock first, so an in-flight build stores before we delete.
	lock := h.entryLock(host)
	lock.Lock()
	defer lock.Unlock()

	h.clientMu.Lock()
	delete(h.entries, host)
	h.clientMu.Unlock()

	h.probeMu.Lock()
	delete(h.probes, host)
	h.probeMu.Unlock()
}

func (h *OidcHandler) cachedProbe(key, issuer, identity string) *providerProbe {
	h.probeMu.Lock()
	defer h.probeMu.Unlock()
	if p := h.probes[key]; p != nil && p.issuer == issuer && p.identity == identity && time.Now().Before(p.expiresAt) {
		return p
	}
	return nil
}

// providerUnreachable probes the context's provider at most once per
// providerProbeTTL, however many sign-in attempts arrive meanwhile.
func (h *OidcHandler) providerUnreachable(ctx context.Context, e *oidcContextEntry) (bool, string) {
	key := hostctx.TenantHostKey(ctx)
	issuer := e.resolved.IssuerURL
	if p := h.cachedProbe(key, issuer, e.identity); p != nil {
		return p.unreachable, p.reason
	}
	v, _ := h.probeLocks.LoadOrStore(key, &sync.Mutex{})
	lock := v.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()
	if p := h.cachedProbe(key, issuer, e.identity); p != nil {
		return p.unreachable, p.reason
	}

	// Detached from the request, so a caller hanging up cannot record a false outage.
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), providerProbeTimeout)
	defer cancel()
	hc := h.probeHTTP
	if hc == nil {
		hc = netguard.DeploymentClient(ctx)
	}
	failed, reason := e.client.ProbeDiscovery(probeCtx, hc)
	now := time.Now()

	h.probeMu.Lock()
	defer h.probeMu.Unlock()
	if h.probes == nil {
		h.probes = map[string]*providerProbe{}
	}
	next := &providerProbe{issuer: issuer, identity: e.identity, probedAt: now, expiresAt: now.Add(providerProbeTTL)}
	if failed {
		next.failures = 1
		if prev := h.probes[key]; prev != nil && prev.issuer == issuer && prev.identity == e.identity && prev.failures > 0 && now.Sub(prev.probedAt) < providerFailureWindow {
			next.failures = prev.failures + 1
		}
		next.unreachable = next.failures >= providerFailuresNeeded
		next.expiresAt = now.Add(providerRecheckTTL)
		if next.unreachable {
			next.reason = reason
			next.expiresAt = now.Add(providerDownTTL)
		}
	}
	h.probes[key] = next
	return next.unreachable, next.reason
}

// entryDisablesLocalAuth holds only while SSO is fully configured, so a context
// whose SSO settings are incomplete is never left with no way to sign in.
func (h *OidcHandler) entryDisablesLocalAuth(e *oidcContextEntry) bool {
	if !e.configuredValid {
		return false
	}
	if e.resolved != nil {
		return e.resolved.DisableLocalAuth
	}
	return h.cfg.OidcDisableLocalAuth
}

// LocalAuthConfiguredOff reports whether ctx's context has password sign-in
// turned off, whatever the fallback, without probing the provider.
func (h *OidcHandler) LocalAuthConfiguredOff(ctx context.Context) bool {
	return h != nil && h.entryDisablesLocalAuth(h.entryFor(ctx))
}

// LocalAuthDecision reports whether ctx's context refuses password sign-in. A
// non-empty fallback means it would, but the provider is unreachable and the
// context allows passwords in that case; it carries the reason.
func (h *OidcHandler) LocalAuthDecision(ctx context.Context) (disabled bool, fallback string) {
	if h == nil {
		return false, ""
	}
	e := h.entryFor(ctx)
	if !h.entryDisablesLocalAuth(e) {
		return false, ""
	}
	if e.client == nil || e.resolved == nil || !e.resolved.LocalAuthFallback {
		return true, ""
	}
	if unreachable, reason := h.providerUnreachable(ctx, e); unreachable {
		return false, reason
	}
	return true, ""
}

// Config handles GET /api/v1/auth/oidc/config.
func (h *OidcHandler) Config(w http.ResponseWriter, r *http.Request) {
	e := h.entryFor(r.Context())
	resolved := e.resolved
	configuredValid := e.configuredValid

	enabled := configuredValid
	disableLocalAuth, fallback := h.LocalAuthDecision(r.Context())
	var buttonText string
	var syncRoles bool
	if resolved != nil {
		buttonText = resolved.ButtonText
		syncRoles = resolved.SyncRoles
	} else {
		cfg := ContextConfig(r.Context(), h.cfg)
		buttonText = cfg.OidcButtonText
		syncRoles = cfg.OidcSyncRoles
	}
	if buttonText == "" {
		buttonText = "Login with SSO"
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"enabled":          enabled,
		"buttonText":       buttonText,
		"disableLocalAuth": disableLocalAuth,
		"syncRoles":        syncRoles,
		// The login form is back, for superadmins only, because SSO is unreachable.
		"passwordFallback": fallback != "",
	})
}

// Login handles GET /api/v1/auth/oidc/login.
func (h *OidcHandler) Login(w http.ResponseWriter, r *http.Request) {
	entry := h.entryFor(r.Context())
	client := entry.client

	if client == nil {
		Error(w, http.StatusBadRequest, "OIDC authentication is not configured")
		return
	}
	if h.requireHTTPS(w, r) {
		return
	}
	if entry.resolved != nil {
		if to := ssoStartRedirect(r, entry.resolved.RedirectURI); to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
	}
	state := generateState()
	authURL, session, err := client.AuthCodeURL(r.Context(), state)
	if err != nil {
		if h.log != nil {
			h.log.Error("oidc auth url failed", "error", err)
		}
		Error(w, http.StatusServiceUnavailable, "Failed to reach the OIDC provider; please try again shortly")
		return
	}
	ttl := time.Duration(h.cfg.OidcSessionTTL) * time.Second
	if ttl <= 0 {
		ttl = 600 * time.Second
	}
	sessionData := &store.OidcSessionData{
		CodeVerifier: session.CodeVerifier,
		Nonce:        session.Nonce,
		State:        state,
		CreatedAt:    time.Now().UnixMilli(),
		ReturnTo:     safeReturnTo(r.URL.Query().Get("return_to")),
	}
	if err := h.oidcStore.Store(r.Context(), state, sessionData, ttl); err != nil {
		if h.log != nil {
			h.log.Error("oidc store session failed", "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to initiate OIDC login")
		return
	}
	// Narrow Path to the OIDC routes so this cookie isn't transmitted on every
	// request to the app (defense-in-depth; it carries no credential, only a
	// random 32-byte state value, but least-privilege scoping is the right default).
	http.SetCookie(w, &http.Cookie{
		Name:     "oidc_state",
		Value:    state,
		Path:     "/api/v1/auth/oidc",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   h.cfg.Env == "production" && (r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"),
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

// Callback handles GET /api/v1/auth/oidc/callback.
func (h *OidcHandler) Callback(w http.ResponseWriter, r *http.Request) {
	client := h.entryFor(r.Context()).client

	if client == nil {
		http.Redirect(w, r, "/login?error=OIDC+not+enabled", http.StatusFound)
		return
	}
	q := r.URL.Query()
	code := q.Get("code")
	state := q.Get("state")
	errParam := q.Get("error")
	if errParam != "" {
		if h.log != nil {
			h.log.Error("oidc idp error", "error", errParam, "description", q.Get("error_description"))
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	if state == "" {
		if h.log != nil {
			h.log.Error("oidc callback missing state")
		}
		http.Redirect(w, r, "/login?error=Invalid+authentication+response", http.StatusFound)
		return
	}
	if code == "" {
		if h.log != nil {
			h.log.Error("oidc callback missing code")
		}
		http.Redirect(w, r, "/login?error=Invalid+authentication+response", http.StatusFound)
		return
	}
	// Double-submit cookie check: the oidc_state cookie MUST be present and match.
	// A missing cookie used to be accepted (only mismatches were rejected), which
	// allowed a login-CSRF / forced-login attack where an attacker who captured a
	// valid state+code pair could trick a victim (whose browser has no oidc_state
	// cookie for this flow) into completing the callback and getting auth cookies
	// for the attacker's account. We now require cookie presence AND a match, in
	// addition to the server-side state store GetAndDelete below.
	cookieState, _ := r.Cookie("oidc_state")
	if cookieState == nil {
		if h.log != nil {
			h.log.Error("oidc state cookie missing", "state_present", state != "")
		}
		http.Redirect(w, r, "/login?error=Invalid+authentication+response", http.StatusFound)
		return
	}
	if cookieState.Value != state {
		if h.log != nil {
			h.log.Error("oidc state mismatch")
		}
		http.Redirect(w, r, "/login?error=Invalid+authentication+response", http.StatusFound)
		return
	}
	sessionData, err := h.oidcStore.GetAndDelete(r.Context(), state)
	if err != nil || sessionData == nil {
		if h.log != nil {
			h.log.Error("oidc session not found or expired", "error", err)
		}
		http.Redirect(w, r, "/login?error=Session+expired", http.StatusFound)
		return
	}
	// Path must match how the cookie was set (see Login handler) for the browser to clear it.
	http.SetCookie(w, &http.Cookie{Name: "oidc_state", Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1, HttpOnly: true, Secure: isSecureRequest(r)})
	userInfo, err := client.Exchange(r.Context(), code, sessionData.CodeVerifier, state, sessionData.Nonce, q)
	if err != nil {
		if h.log != nil {
			h.log.Error("oidc exchange failed", "error", err)
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	user, failURL := h.resolveOidcUser(r.Context(), userInfo)
	if user != nil && failURL == oidcConfirmLinkPath {
		h.startPendingLink(w, r, user, userInfo, sessionData.ReturnTo)
		return
	}
	if user != nil && failURL == oidcRelinkUsedMarker {
		h.auth.recordAuditAsync(r, auditEventOidcRelinkUse, user, true, map[string]any{"issuer": userInfo.Issuer, "sub": userInfo.Sub})
	}
	if user == nil {
		http.Redirect(w, r, failURL, http.StatusFound)
		return
	}
	if failURL := h.finishOidcSignIn(r, user, userInfo); failURL != "" {
		http.Redirect(w, r, failURL, http.StatusFound)
		return
	}
	h.auth.CompleteOidcLogin(w, r, user, sessionData.ReturnTo)
}

// finishOidcSignIn applies role sync and records the login for a resolved user; a non-empty result is where to send the browser instead.
func (h *OidcHandler) finishOidcSignIn(r *http.Request, user *models.User, userInfo *oidc.UserInfo) string {
	effectiveRole := user.Role // preserve existing role by default
	syncRole, onlyKeepsSuperadmin := false, false
	if h.oidcSyncRoles(r.Context()) {
		mappedRole, onlyKeeps := h.mapGroupsToRole(r.Context(), userInfo.Groups)
		if h.log != nil && len(userInfo.Groups) == 0 {
			h.log.Warn("oidc no groups in token", "email", userInfo.Email, "hint", "Create a Scope Mapping in Authentik to add 'groups' claim")
		}
		// Lockout guardrail: if the user is already a superadmin in the DB and
		// no OIDC superadmin group is configured, there is no OIDC path that
		// can grant superadmin. Silently demoting them here would lock the
		// instance out of superadmin management. Preserve the existing role
		// and log a warning so operators notice the misconfiguration.
		if user.Role == "superadmin" && mappedRole != "superadmin" && h.oidcSuperadminGroup(r.Context()) == "" {
			if h.log != nil {
				h.log.Warn("oidc sync skip demote superadmin",
					"email", userInfo.Email,
					"mapped_role", mappedRole,
					"hint", "set oidc_superadmin_group to manage superadmin role via OIDC")
			}
		} else {
			effectiveRole = mappedRole
			syncRole, onlyKeepsSuperadmin = true, onlyKeeps
		}
	}
	if syncRole {
		role, failURL := h.syncOidcRole(r, user, userInfo, effectiveRole, onlyKeepsSuperadmin)
		if failURL != "" {
			return failURL
		}
		effectiveRole = role
	} else {
		role, failURL := h.recordOidcLoginKeepRole(r, user, userInfo)
		if failURL != "" {
			return failURL
		}
		effectiveRole = role
	}
	user.AvatarURL = strPtr(userInfo.Picture)
	user.FirstName = strPtr(userInfo.GivenName)
	user.LastName = strPtr(userInfo.FamilyName)
	user.Role = effectiveRole
	if userInfo.IDToken != "" && h.oidcStore != nil {
		_ = h.oidcStore.StoreIDToken(r.Context(), user.ID, userInfo.IDToken)
	}
	return ""
}

const (
	auditEventOidcRoleSyncRefused = "oidc_role_sync_refused"
	defaultOidcScopes             = "openid email profile groups"
)

func (h *OidcHandler) syncOidcRole(r *http.Request, user *models.User, userInfo *oidc.UserInfo, mapped string, onlyKeepsSuperadmin bool) (string, string) {
	p := store.OidcLoginProfile{AvatarURL: strPtr(userInfo.Picture), FirstName: strPtr(userInfo.GivenName), LastName: strPtr(userInfo.FamilyName), VerifiedEmail: verifiedEmail(userInfo), OnlyKeepsSuperadmin: onlyKeepsSuperadmin}
	if user.Role == models.RoleMSPClient {
		p.GroupRole = h.groupRole(r.Context(), userInfo.Groups)
	}
	refused := newAuditEntry(r, auditEventOidcRoleSyncRefused, user.ID, user.ID, false, nil)
	res, err := h.users.ApplyOidcRoleSync(r.Context(), user.ID, p, mapped, refused)
	role := res.Role
	mapped = res.MappedRole
	switch {
	case err == nil:
	case errors.Is(err, store.ErrLastSuperadmin), errors.Is(err, store.ErrLastAdmin), errors.Is(err, store.ErrLastWayIn):
		if h.log != nil {
			h.log.Warn("oidc role sync kept the stored role", "user_id", user.ID, "email", userInfo.Email,
				"stored_role", role, "mapped_role", mapped, "reason", err.Error(),
				"hint", "give another user the "+role+" role and have them sign in before removing this user from the IdP group for that role")
		}
		if res.IsActive && h.auth != nil {
			h.auth.emitEventAsync(r, roleSyncRefusedEvent(r, h.auth.clientIP(r), user, role, mapped, err))
		}
	default:
		if h.log != nil {
			h.log.Error("oidc role sync failed", "user_id", user.ID, "error", err)
		}
		return "", "/login?error=Authentication+failed"
	}
	if !res.IsActive {
		if h.log != nil {
			h.log.Error("oidc login inactive user", "user_id", user.ID)
		}
		return "", "/login?error=Account+disabled"
	}
	if role != res.PreviousRole && h.auth != nil {
		if n := h.auth.terminals.CloseUser(r.Context(), user.ID, TerminalCloseAccountChanged); n > 0 && h.log != nil {
			h.log.Info("closed SSH terminals after SSO role sync changed the role", "user_id", user.ID, "terminals", n)
		}
	}
	return role, ""
}

func roleSyncRefusedEvent(r *http.Request, ip string, user *models.User, stored, mapped string, reason error) notifications.Event {
	which := "administrator"
	if errors.Is(reason, store.ErrLastSuperadmin) {
		which = "superadmin"
	}
	advice := "Give another user that role before removing this user from the identity provider group."
	if errors.Is(reason, store.ErrLastWayIn) {
		which = "superadmin who can sign in"
		advice = "Give another superadmin a PatchMon password before removing this user from the identity provider group."
	}
	return notifications.Event{
		Type:          auditEventOidcRoleSyncRefused,
		Severity:      "warning",
		Title:         "SSO Role Change Refused",
		Message:       "SSO sign-in for " + user.Username + " would have changed their role from " + stored + " to " + mapped + ", leaving no active " + which + ". They kept the " + stored + " role. " + advice,
		ReferenceType: "user",
		ReferenceID:   user.ID,
		Metadata: map[string]interface{}{
			"user_id":     user.ID,
			"username":    user.Username,
			"stored_role": stored,
			"mapped_role": mapped,
			"reason":      reason.Error(),
			"ip_address":  ip,
			"user_agent":  r.UserAgent(),
		},
	}
}

func verifiedEmail(info *oidc.UserInfo) string {
	if !info.EmailVerified {
		return ""
	}
	return info.Email
}

func (h *OidcHandler) recordOidcLoginKeepRole(r *http.Request, user *models.User, userInfo *oidc.UserInfo) (string, string) {
	p := store.OidcLoginProfile{AvatarURL: strPtr(userInfo.Picture), FirstName: strPtr(userInfo.GivenName), LastName: strPtr(userInfo.FamilyName), VerifiedEmail: verifiedEmail(userInfo)}
	res, err := h.users.RecordOidcLoginKeepRole(r.Context(), user.ID, p)
	if err != nil {
		if h.log != nil {
			h.log.Error("oidc login record failed", "user_id", user.ID, "error", err)
		}
		return "", "/login?error=Authentication+failed"
	}
	if !res.IsActive {
		if h.log != nil {
			h.log.Error("oidc login inactive user", "user_id", user.ID)
		}
		return "", "/login?error=Account+disabled"
	}
	return res.Role, ""
}

func (h *OidcHandler) resolveOidcUser(ctx context.Context, userInfo *oidc.UserInfo) (*models.User, string) {
	if userInfo.Issuer == "" {
		if h.log != nil {
			h.log.Error("oidc login rejected: no issuer for the subject", "sub", userInfo.Sub)
		}
		return nil, "/login?error=Authentication+failed"
	}
	user, err := h.users.GetByOidcSubOrEmail(ctx, userInfo.Sub, userInfo.Email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		if h.log != nil {
			h.log.Error("oidc user lookup failed", "error", err)
		}
		return nil, "/login?error=Authentication+failed"
	}
	// The lookup matches on oidc_sub OR email; establish which before trusting it.
	matchedBySub, legacyLink := oidcIdentityMatches(user, userInfo, h.oidcIssuerURL(ctx))
	if matchedBySub && legacyLink {
		previous := strVal(user.OidcProvider, "")
		if err := h.users.UpdateOidcProvider(ctx, user.ID, userInfo.Issuer); err == nil {
			user.OidcProvider = &userInfo.Issuer
			if h.log != nil {
				h.log.Warn("oidc legacy link bound to issuer", "user_id", user.ID, "email", user.Email,
					"previous_provider", previous, "issuer", userInfo.Issuer)
			}
		}
	}

	// An email match, or auto-create, means the email claim decides who this is,
	// so it has to be verified.
	if !matchedBySub && !userInfo.EmailVerified {
		if h.oidcTrustUnverifiedEmail(ctx) {
			if h.log != nil {
				h.log.Warn("oidc accepting unverified email: trust_unverified_email is enabled",
					"email", userInfo.Email, "sub", userInfo.Sub)
			}
		} else {
			if h.log != nil {
				h.log.Warn("oidc login rejected: unverified email claim",
					"email", userInfo.Email, "sub", userInfo.Sub,
					"reason", userInfo.EmailVerifiedReason,
					"hint", "see the operator guide, The verified email requirement")
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
	}

	if user == nil && h.oidcAutoCreateUsers(ctx) {
		user = h.createOidcUser(ctx, userInfo)
		matchedBySub = user != nil
	}
	if user == nil {
		if msg, refused := firstUserRefusal(h.users.MayCreateFirst(ctx, false)); refused {
			if done, err := h.users.SetupCompleted(ctx); err == nil && !done {
				if h.log != nil {
					h.log.Warn("oidc login refused: the context is not set up yet", "email", userInfo.Email)
				}
				return nil, "/login?error=" + url.QueryEscape(msg)
			}
		}
		if h.log != nil && !h.oidcAutoCreateUsers(ctx) {
			h.log.Error("oidc user not found and auto-create disabled", "email", userInfo.Email)
		}
		return nil, "/login?error=Unable+to+sign+in+with+this+account"
	}
	if !user.IsActive {
		if h.log != nil {
			h.log.Error("oidc login inactive user", "email", userInfo.Email)
		}
		return nil, "/login?error=Account+disabled"
	}
	if !matchedBySub {
		// An email match must not override an established identity binding.
		if user.OidcSub != nil {
			if h.log != nil && *user.OidcSub == userInfo.Sub {
				h.log.Error("oidc login rejected: account is linked to a different issuer",
					"email", userInfo.Email, "sub", userInfo.Sub, "issuer", userInfo.Issuer,
					"linked_provider", strVal(user.OidcProvider, ""),
					"hint", "if you moved to a new IdP, an admin can unlink the SSO identity under Settings > Users; see the operator guide")
			} else if h.log != nil {
				h.log.Error("oidc login rejected: account is linked to a different subject",
					"email", userInfo.Email, "sub", userInfo.Sub,
					"linked_sub", *user.OidcSub, "linked_provider", strVal(user.OidcProvider, ""),
					"hint", "if the IdP user was re-created or the IdP changed, an admin can unlink the SSO identity under Settings > Users; see the operator guide")
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		if user.PortalSubject != nil {
			if h.log != nil {
				h.log.Error("oidc login rejected: account is connected to the client portal",
					"user_id", user.ID, "sub", userInfo.Sub, "issuer", userInfo.Issuer)
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		if user.DiscordID != nil && !hasOwnCredential(user) {
			if h.log != nil {
				h.log.Error("oidc login rejected: account signs in with Discord only",
					"user_id", user.ID, "sub", userInfo.Sub, "issuer", userInfo.Issuer)
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		if hasOwnCredential(user) {
			// Only a claim the IdP itself verified may skip the owner's confirmation, whatever trust_unverified_email says.
			if userInfo.EmailVerified {
				linked, err := h.users.LinkOidcByRelinkAllowance(ctx, user.ID, userInfo.Sub, userInfo.Issuer, userInfo.Email, strPtr(userInfo.Picture))
				if err != nil && h.log != nil {
					h.log.Warn("oidc relink allowance check failed", "user_id", user.ID, "error", err)
				}
				if err == nil && linked {
					if h.log != nil {
						h.log.Info("oidc identity linked with the relink allowance from an admin unlink", "user_id", user.ID, "issuer", userInfo.Issuer)
					}
					sub, issuer := userInfo.Sub, userInfo.Issuer
					user.OidcSub, user.OidcProvider, user.AvatarURL = &sub, &issuer, strPtr(userInfo.Picture)
					return user, oidcRelinkUsedMarker
				}
			}
			if h.log != nil {
				h.log.Info("oidc email match needs the account owner to confirm the link",
					"user_id", user.ID, "sub", userInfo.Sub, "issuer", userInfo.Issuer)
			}
			return user, oidcConfirmLinkPath
		}
		existing, _ := h.users.GetByOidcSub(ctx, userInfo.Sub)
		if existing != nil && existing.ID != user.ID {
			if h.log != nil {
				h.log.Error("oidc sub already linked", "email", existing.Email)
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		if portalRelinkPending(user) {
			if h.log != nil {
				h.log.Error("oidc login rejected: account is inside a client portal relink window", "user_id", user.ID, "sub", userInfo.Sub)
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		issuer := userInfo.Issuer
		linked, err := h.users.LinkOidcByEmail(ctx, user.ID, userInfo.Sub, issuer, strPtr(userInfo.Picture))
		if err != nil || !linked {
			if h.log != nil {
				h.log.Error("oidc email link not written: the account changed during sign-in", "user_id", user.ID, "error", err)
			}
			return nil, "/login?error=Unable+to+sign+in+with+this+account"
		}
		user.OidcSub = &userInfo.Sub
		user.OidcProvider = &issuer
		user.AvatarURL = strPtr(userInfo.Picture)
	}
	return user, ""
}

// GetSettings handles GET /api/v1/auth/oidc/settings.
func (h *OidcHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	cfg := ContextConfig(r.Context(), h.cfg)
	if h.settings == nil {
		JSON(w, http.StatusOK, h.withCustomSSOLock(r.Context(), oidcSettingsResponse(nil, nil, true, nil)))
		return
	}
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		JSON(w, http.StatusOK, h.withCustomSSOLock(r.Context(), oidcSettingsResponse(nil, nil, h.configuredViaEnv(r.Context()), h.envPreview(r.Context()))))
		return
	}
	secretSet := false
	if s.OidcClientSecret != nil && *s.OidcClientSecret != "" && h.enc != nil {
		_, err := h.enc.Decrypt(*s.OidcClientSecret)
		secretSet = err == nil
	}
	callbackURL := buildOidcCallbackURL(cfg, s)
	JSON(w, http.StatusOK, h.withCustomSSOLock(r.Context(), oidcSettingsResponse(s, &secretSet, h.configuredViaEnv(r.Context()), h.envPreview(r.Context()), callbackURL)))
}

func (h *OidcHandler) managed(ctx context.Context) bool {
	return managedServer(ctx, h.cfg)
}

// configuredViaEnv and envPreview say nothing on a managed server, where the environment is the platform's and not the context's.
func (h *OidcHandler) configuredViaEnv(ctx context.Context) bool {
	return !h.managed(ctx) && config.ConfiguredViaEnv(h.cfg)
}

func (h *OidcHandler) envPreview(ctx context.Context) map[string]string {
	if h.managed(ctx) {
		return nil
	}
	return config.EnvPreview(h.cfg)
}

// ImportFromEnv handles POST /api/v1/auth/oidc/settings/import-from-env.
// Copies OIDC config from env vars to the database.
func (h *OidcHandler) ImportFromEnv(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		Error(w, http.StatusServiceUnavailable, "Settings not available")
		return
	}
	if h.managed(r.Context()) {
		Error(w, http.StatusForbidden, "Importing SSO settings from the environment is not available on this server")
		return
	}
	if !h.configuredViaEnv(r.Context()) {
		Error(w, http.StatusBadRequest, "OIDC is not configured via .env")
		return
	}
	noCustomSSO := h.lic.RefuseCustomSSO(r.Context())
	s, err := h.settings.EditOidc(r.Context(), func(perms *store.PermissionsStore, s *models.Settings) error {
		before := *s
		// Copy env values to settings
		s.OidcEnabled = h.cfg.OidcEnabled
		s.OidcIssuerURL = strOrNil(strings.TrimSpace(h.cfg.OidcIssuerURL))
		s.OidcClientID = strOrNil(strings.TrimSpace(h.cfg.OidcClientID))
		s.OidcRedirectURI = strOrNil(strings.TrimSpace(h.cfg.OidcRedirectURI))
		scopes := strings.TrimSpace(h.cfg.OidcScopes)
		if scopes == "" {
			scopes = defaultOidcScopes
		}
		s.OidcScopes = &scopes
		s.OidcButtonText = strPtr(strings.TrimSpace(h.cfg.OidcButtonText))
		if s.OidcButtonText == nil || *s.OidcButtonText == "" {
			t := "Login with SSO"
			s.OidcButtonText = &t
		}
		s.OidcAutoCreateUsers = h.cfg.OidcAutoCreateUsers
		defRole := strings.TrimSpace(h.cfg.OidcDefaultRole)
		if defRole == "" {
			defRole = "user"
		}
		s.OidcDefaultRole = &defRole
		s.OidcDisableLocalAuth = h.cfg.OidcDisableLocalAuth
		s.OidcSyncRoles = h.cfg.OidcSyncRoles
		s.OidcAdminGroup = strOrNil(strings.TrimSpace(h.cfg.OidcAdminGroup))
		s.OidcSuperadminGroup = strOrNil(strings.TrimSpace(h.cfg.OidcSuperadminGroup))
		s.OidcHostManagerGroup = strOrNil(strings.TrimSpace(h.cfg.OidcHostManagerGroup))
		s.OidcReadonlyGroup = strOrNil(strings.TrimSpace(h.cfg.OidcReadonlyGroup))
		s.OidcUserGroup = strOrNil(strings.TrimSpace(h.cfg.OidcUserGroup))
		s.OidcEnforceHTTPS = h.cfg.OidcEnforceHTTPS
		s.OidcTrustUnverifiedEmail = h.cfg.OidcTrustUnverifiedEmail
		if secret := strings.TrimSpace(h.cfg.OidcClientSecret); secret != "" {
			encrypted, err := encryptSecret(h.enc, "oidc_client_secret", secret)
			if err != nil {
				return err
			}
			s.OidcClientSecret = &encrypted
		}
		return restrictedOidcChange(r, perms, h.cfg, noCustomSSO, &before, s)
	})
	if err != nil {
		writeSettingsEditError(w, err, "Failed to import OIDC settings")
		return
	}
	h.evictOidcClient(r.Context())
	secretSet := false
	if s.OidcClientSecret != nil && *s.OidcClientSecret != "" && h.enc != nil {
		_, err := h.enc.Decrypt(*s.OidcClientSecret)
		secretSet = err == nil
	}
	callbackURL := buildOidcCallbackURL(h.cfg, s)
	JSON(w, http.StatusOK, h.withCustomSSOLock(r.Context(), oidcSettingsResponse(s, &secretSet, h.configuredViaEnv(r.Context()), h.envPreview(r.Context()), callbackURL)))
}

// oidcTrustChanged reports whether before -> after changes which identity provider PatchMon trusts
// or how its claims become roles; repointing these lets the editor sign in as any user.
func oidcTrustChanged(before, after *models.Settings) bool {
	d := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return before.OidcEnabled != after.OidcEnabled ||
		before.OidcDisableLocalAuth != after.OidcDisableLocalAuth ||
		before.OidcLocalAuthFallback != after.OidcLocalAuthFallback ||
		before.OidcAutoCreateUsers != after.OidcAutoCreateUsers ||
		d(before.OidcIssuerURL) != d(after.OidcIssuerURL) ||
		d(before.OidcClientID) != d(after.OidcClientID) ||
		d(before.OidcClientSecret) != d(after.OidcClientSecret) ||
		d(before.OidcRedirectURI) != d(after.OidcRedirectURI) ||
		!slices.Equal(oidcScopes(before.OidcScopes), oidcScopes(after.OidcScopes)) ||
		before.OidcTrustUnverifiedEmail != after.OidcTrustUnverifiedEmail ||
		before.OidcSyncRoles != after.OidcSyncRoles ||
		orUser(d(before.OidcDefaultRole)) != orUser(d(after.OidcDefaultRole)) ||
		d(before.OidcSuperadminGroup) != d(after.OidcSuperadminGroup) ||
		d(before.OidcAdminGroup) != d(after.OidcAdminGroup) ||
		d(before.OidcHostManagerGroup) != d(after.OidcHostManagerGroup) ||
		d(before.OidcReadonlyGroup) != d(after.OidcReadonlyGroup) ||
		d(before.OidcUserGroup) != d(after.OidcUserGroup)
}

func oidcScopes(p *string) []string {
	scopes := strings.Fields(ptrOrDefault(p, ""))
	if len(scopes) == 0 {
		scopes = strings.Fields(defaultOidcScopes)
	}
	slices.Sort(scopes)
	return slices.Compact(scopes)
}

func orUser(role string) string {
	if role == "" {
		return "user"
	}
	return role
}

// restrictedOidcChange refuses a change of the provider trust settings without can_manage_superusers, of a role mapping the caller
// may not grant, or, when noCustomSSO is set, of an own identity provider that the plan does not include.
func restrictedOidcChange(r *http.Request, perms *store.PermissionsStore, cfg *config.Config, noCustomSSO *license.Refusal, before, after *models.Settings) error {
	callerRole, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if oidcTrustChanged(before, after) && !canManageSuperusers(r.Context(), perms, callerRole) {
		return settingsRefusal("Enabling SSO, or changing the SSO provider, client credentials, redirect URI, scopes, local login, the password fallback during an SSO outage, user auto-creation, email trust or role mapping, requires the Manage Superusers permission")
	}
	if role, refused := ungrantableRoleChange(r.Context(), perms, cfg, callerRole, before, after); refused {
		return settingsRefusal("You cannot change the OIDC role mapping for a role you are not allowed to grant: " + role)
	}
	if noCustomSSO != nil && customSSOChange(before, after) {
		return noCustomSSO
	}
	return nil
}

func (h *OidcHandler) WithLicense(l *license.Service) *OidcHandler {
	h.lic = l
	return h
}

func customSSOChange(before, after *models.Settings) bool {
	return after.OidcEnabled && oidcTrustChanged(before, after)
}

func (h *OidcHandler) withCustomSSOLock(ctx context.Context, res map[string]interface{}) map[string]interface{} {
	locked := !h.lic.CustomSSOAllowed(ctx)
	res["custom_sso_locked"] = locked
	res["managed_server"] = h.managed(ctx)
	res["managed_by_server"] = h.managed(ctx) && config.ConfiguredViaEnv(ContextConfig(ctx, h.cfg))
	if u := h.lic.CustomSSOUpgradeURL(); locked && u != "" {
		res["upgrade_url"] = u
	}
	return res
}

// UpdateSettings handles PUT /api/v1/auth/oidc/settings.
func (h *OidcHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		Error(w, http.StatusServiceUnavailable, "Settings not available")
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	noCustomSSO := h.lic.RefuseCustomSSO(r.Context())
	s, err := h.settings.EditOidc(r.Context(), func(perms *store.PermissionsStore, s *models.Settings) error {
		before := *s
		if err := applyOidcSettingsUpdate(s, req, h.enc); err != nil {
			return err
		}
		return restrictedOidcChange(r, perms, h.cfg, noCustomSSO, &before, s)
	})
	if err != nil {
		writeSettingsEditError(w, err, "Failed to update OIDC settings")
		return
	}
	secretSet := false
	if s.OidcClientSecret != nil && *s.OidcClientSecret != "" && h.enc != nil {
		_, err := h.enc.Decrypt(*s.OidcClientSecret)
		secretSet = err == nil
	}
	h.evictOidcClient(r.Context())
	callbackURL := buildOidcCallbackURL(ContextConfig(r.Context(), h.cfg), s)
	JSON(w, http.StatusOK, h.withCustomSSOLock(r.Context(), oidcSettingsResponse(s, &secretSet, h.configuredViaEnv(r.Context()), h.envPreview(r.Context()), callbackURL)))
}

func oidcSettingsResponse(s *models.Settings, secretSet *bool, configuredViaEnv bool, envPreview map[string]string, callbackURL ...string) map[string]interface{} {
	res := map[string]interface{}{
		"configured_via_env":          configuredViaEnv,
		"env_preview":                 envPreview,
		"oidc_enabled":                false,
		"oidc_issuer_url":             nil,
		"oidc_client_id":              nil,
		"oidc_client_secret_set":      false,
		"oidc_redirect_uri":           nil,
		"oidc_scopes":                 defaultOidcScopes,
		"oidc_auto_create_users":      false,
		"oidc_default_role":           "user",
		"oidc_disable_local_auth":     false,
		"oidc_button_text":            "Login with SSO",
		"oidc_sync_roles":             false,
		"oidc_admin_group":            nil,
		"oidc_superadmin_group":       nil,
		"oidc_host_manager_group":     nil,
		"oidc_readonly_group":         nil,
		"oidc_user_group":             nil,
		"oidc_enforce_https":          true,
		"oidc_trust_unverified_email": false,
		"oidc_local_auth_fallback":    false,
		"callback_url":                "",
	}
	if s != nil {
		res["oidc_enabled"] = s.OidcEnabled
		res["oidc_issuer_url"] = s.OidcIssuerURL
		res["oidc_client_id"] = s.OidcClientID
		res["oidc_redirect_uri"] = s.OidcRedirectURI
		res["oidc_scopes"] = ptrOrDefault(s.OidcScopes, defaultOidcScopes)
		res["oidc_auto_create_users"] = s.OidcAutoCreateUsers
		res["oidc_default_role"] = ptrOrDefault(s.OidcDefaultRole, "user")
		res["oidc_disable_local_auth"] = s.OidcDisableLocalAuth
		res["oidc_button_text"] = ptrOrDefault(s.OidcButtonText, "Login with SSO")
		res["oidc_sync_roles"] = s.OidcSyncRoles
		res["oidc_admin_group"] = s.OidcAdminGroup
		res["oidc_superadmin_group"] = s.OidcSuperadminGroup
		res["oidc_host_manager_group"] = s.OidcHostManagerGroup
		res["oidc_readonly_group"] = s.OidcReadonlyGroup
		res["oidc_user_group"] = s.OidcUserGroup
		res["oidc_enforce_https"] = s.OidcEnforceHTTPS
		res["oidc_trust_unverified_email"] = s.OidcTrustUnverifiedEmail
		res["oidc_local_auth_fallback"] = s.OidcLocalAuthFallback
	}
	if secretSet != nil {
		res["oidc_client_secret_set"] = *secretSet
	}
	if len(callbackURL) > 0 {
		res["callback_url"] = callbackURL[0]
	}
	return res
}

func buildOidcCallbackURL(cfg *config.Config, s *models.Settings) string {
	base := strings.TrimSuffix(cfg.CORSOrigin, "/")
	if s != nil && strings.TrimSpace(s.ServerURL) != "" {
		base = strings.TrimSuffix(strings.TrimSpace(s.ServerURL), "/")
	}
	return base + "/api/v1/auth/oidc/callback"
}

func applyOidcSettingsUpdate(s *models.Settings, req map[string]interface{}, enc *util.Encryption) error {
	if v, ok := getReqBool(req, "oidc_enabled", "oidcEnabled"); ok {
		s.OidcEnabled = v
	}
	if v, ok := getReqString(req, "oidc_issuer_url", "oidcIssuerUrl"); ok {
		s.OidcIssuerURL = &v
		if v == "" {
			s.OidcIssuerURL = nil
		}
	}
	if v, ok := getReqString(req, "oidc_client_id", "oidcClientId"); ok {
		s.OidcClientID = &v
		if v == "" {
			s.OidcClientID = nil
		}
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_client_secret", "oidcClientSecret"); ok {
		if v == "" {
			s.OidcClientSecret = nil
		} else {
			encrypted, err := encryptSecret(enc, "oidc_client_secret", v)
			if err != nil {
				return err
			}
			s.OidcClientSecret = &encrypted
		}
	}
	if v, ok := getReqString(req, "oidc_redirect_uri", "oidcRedirectUri"); ok {
		s.OidcRedirectURI = &v
		if v == "" {
			s.OidcRedirectURI = nil
		}
	}
	if v, ok := getReqString(req, "oidc_scopes", "oidcScopes"); ok {
		t := v
		if t == "" {
			t = defaultOidcScopes
		}
		s.OidcScopes = &t
	}
	if v, ok := getReqBool(req, "oidc_auto_create_users", "oidcAutoCreateUsers"); ok {
		s.OidcAutoCreateUsers = v
	}
	if v, _ := getReqString(req, "oidc_default_role", "oidcDefaultRole"); strings.TrimSpace(v) != "" {
		s.OidcDefaultRole = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqBool(req, "oidc_disable_local_auth", "oidcDisableLocalAuth"); ok {
		s.OidcDisableLocalAuth = v
	}
	if v, ok := getReqString(req, "oidc_button_text", "oidcButtonText"); ok {
		t := v
		if t == "" {
			t = "Login with SSO"
		}
		s.OidcButtonText = &t
	}
	if v, ok := getReqBool(req, "oidc_sync_roles", "oidcSyncRoles"); ok {
		s.OidcSyncRoles = v
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_admin_group", "oidcAdminGroup"); ok {
		s.OidcAdminGroup = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_superadmin_group", "oidcSuperadminGroup"); ok {
		s.OidcSuperadminGroup = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_host_manager_group", "oidcHostManagerGroup"); ok {
		s.OidcHostManagerGroup = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_readonly_group", "oidcReadonlyGroup"); ok {
		s.OidcReadonlyGroup = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqStringOrEmpty(req, "oidc_user_group", "oidcUserGroup"); ok {
		s.OidcUserGroup = strOrNil(strings.TrimSpace(v))
	}
	if v, ok := getReqBool(req, "oidc_enforce_https", "oidcEnforceHttps"); ok {
		s.OidcEnforceHTTPS = v
	}
	if v, ok := getReqBool(req, "oidc_trust_unverified_email", "oidcTrustUnverifiedEmail"); ok {
		s.OidcTrustUnverifiedEmail = v
	}
	if v, ok := getReqBool(req, "oidc_local_auth_fallback", "oidcLocalAuthFallback"); ok {
		s.OidcLocalAuthFallback = v
	}
	return nil
}

func strOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Logout handles GET /api/v1/auth/oidc/logout.
func (h *OidcHandler) Logout(w http.ResponseWriter, r *http.Request) {
	client := h.entryFor(r.Context()).client
	after := ContextConfig(r.Context(), h.cfg).OidcPostLogoutURI

	if client == nil {
		http.Redirect(w, r, after, http.StatusFound)
		return
	}
	var idTokenHint string
	if userID, _ := r.Context().Value(middleware.UserIDKey).(string); userID != "" {
		idTokenHint, _ = h.oidcStore.GetAndDeleteIDToken(r.Context(), userID)
	}
	clearAuthCookies(w, r)
	// Path must match how the cookie was set in Login handler.
	http.SetCookie(w, &http.Cookie{Name: "oidc_state", Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1, HttpOnly: true, Secure: isSecureRequest(r)})
	logoutURL := client.LogoutURL(after, idTokenHint, h.oidcClientID(r.Context()))
	if logoutURL != "" {
		http.Redirect(w, r, logoutURL, http.StatusFound)
	} else {
		http.Redirect(w, r, after, http.StatusFound)
	}
}

func (h *OidcHandler) requireHTTPS(w http.ResponseWriter, r *http.Request) bool {
	resolved := h.entryFor(r.Context()).resolved
	if resolved != nil && !resolved.EnforceHTTPS {
		return false
	}
	if h.cfg.Env != "production" {
		return false
	}
	secure := r.TLS != nil
	if !secure && h.resolvedCfg != nil && h.resolvedCfg.TrustProxy {
		secure = r.Header.Get("X-Forwarded-Proto") == "https"
	}
	if !secure {
		if h.log != nil {
			h.log.Error("oidc rejected: HTTPS required")
		}
		Error(w, http.StatusForbidden, "HTTPS required for authentication")
		return true
	}
	return false
}

func generateState() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return uuid.New().String()
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// oidcIdentityMatches reports whether user is bound to this sub at this issuer.
// legacy marks a hostname-only or empty binding, which the caller upgrades.
func oidcIdentityMatches(user *models.User, info *oidc.UserInfo, configuredIssuer string) (matched, legacy bool) {
	if user == nil || user.OidcSub == nil || *user.OidcSub != info.Sub {
		return false, false
	}
	stored := strings.TrimSpace(strVal(user.OidcProvider, ""))
	switch {
	case stored == "":
		configuredHost := extractHost(strings.TrimSpace(configuredIssuer))
		return configuredHost != "" && strings.EqualFold(configuredHost, extractHost(info.Issuer)), true
	case !strings.Contains(stored, "://"):
		return strings.EqualFold(stored, extractHost(info.Issuer)), true
	default:
		return oidc.SameIssuer(stored, info.Issuer), false
	}
}

func extractHost(u string) string {
	parsed, err := url.Parse(u)
	if err != nil {
		return u
	}
	return parsed.Hostname()
}

// resolvedSnapshot returns this context's resolved OIDC config, or nil.
// Accessors must go through this rather than touching the cache directly.
func (h *OidcHandler) resolvedSnapshot(ctx context.Context) *config.ResolvedOidcConfig {
	return h.entryFor(ctx).resolved
}

func (h *OidcHandler) oidcIssuerURL(ctx context.Context) string {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return r.IssuerURL
	}
	return ContextConfig(ctx, h.cfg).OidcIssuerURL
}

func (h *OidcHandler) oidcClientID(ctx context.Context) string {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return r.ClientID
	}
	return ContextConfig(ctx, h.cfg).OidcClientID
}

func (h *OidcHandler) oidcAutoCreateUsers(ctx context.Context) bool {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return r.AutoCreateUsers
	}
	return ContextConfig(ctx, h.cfg).OidcAutoCreateUsers
}

func (h *OidcHandler) oidcTrustUnverifiedEmail(ctx context.Context) bool {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return r.TrustUnverifiedEmail
	}
	return ContextConfig(ctx, h.cfg).OidcTrustUnverifiedEmail
}

func (h *OidcHandler) oidcSyncRoles(ctx context.Context) bool {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return r.SyncRoles
	}
	return ContextConfig(ctx, h.cfg).OidcSyncRoles
}

// oidcSuperadminGroup returns the effective OIDC superadmin group mapping.
// Empty string means no group is configured (superadmin cannot be granted via OIDC).
func (h *OidcHandler) oidcSuperadminGroup(ctx context.Context) string {
	if r := h.resolvedSnapshot(ctx); r != nil {
		return strings.TrimSpace(r.SuperadminGroup)
	}
	return strings.TrimSpace(ContextConfig(ctx, h.cfg).OidcSuperadminGroup)
}

// groupRole is the role that an SSO group gives, or "" when none matches.
func (h *OidcHandler) groupRole(ctx context.Context, groups []string) string {
	if r := h.resolvedSnapshot(ctx); r != nil {
		noDefault := *r
		noDefault.DefaultRole = ""
		return mapGroupsToRoleFromResolved(groups, &noDefault)
	}
	noDefault := *ContextConfig(ctx, h.cfg)
	noDefault.OidcDefaultRole = ""
	return mapGroupsToRoleFromConfig(groups, &noDefault)
}

// mapGroupsToRole reports onlyKeepsSuperadmin for the default role that a managed server has stored: it makes nobody a superadmin.
func (h *OidcHandler) mapGroupsToRole(ctx context.Context, groups []string) (role string, onlyKeepsSuperadmin bool) {
	r := h.resolvedSnapshot(ctx)
	if r == nil {
		return mapGroupsToRoleFromConfig(groups, ContextConfig(ctx, h.cfg)), false
	}
	if r.ConfiguredViaEnv || r.DefaultRole != "superadmin" || !h.managed(ctx) {
		return mapGroupsToRoleFromResolved(groups, r), false
	}
	byGroup := *r
	byGroup.DefaultRole = ""
	if role = mapGroupsToRoleFromResolved(groups, &byGroup); role != "" {
		return role, false
	}
	return "superadmin", true
}

func mapGroupsToRoleFromResolved(groups []string, r *config.ResolvedOidcConfig) string {
	if len(groups) == 0 {
		return r.DefaultRole
	}
	lower := make([]string, len(groups))
	for i, g := range groups {
		lower[i] = strings.ToLower(g)
	}
	superadminGroup := strings.ToLower(r.SuperadminGroup)
	adminGroup := strings.ToLower(r.AdminGroup)
	hostManagerGroup := strings.ToLower(r.HostManagerGroup)
	readonlyGroup := strings.ToLower(r.ReadonlyGroup)
	userGroup := strings.ToLower(r.UserGroup)
	// Superadmin: in superadmin group (optionally also admin for backward compat)
	if superadminGroup != "" {
		for _, g := range lower {
			if g == superadminGroup {
				return "superadmin"
			}
		}
	}
	if adminGroup != "" {
		for _, g := range lower {
			if g == adminGroup {
				return "admin"
			}
		}
	}
	if hostManagerGroup != "" {
		for _, g := range lower {
			if g == hostManagerGroup {
				return "host_manager"
			}
		}
	}
	if readonlyGroup != "" {
		for _, g := range lower {
			if g == readonlyGroup {
				return "readonly"
			}
		}
	}
	if userGroup != "" {
		for _, g := range lower {
			if g == userGroup {
				return "user"
			}
		}
	}
	return r.DefaultRole
}

func mapGroupsToRoleFromConfig(groups []string, cfg *config.Config) string {
	if len(groups) == 0 {
		return cfg.OidcDefaultRole
	}
	lower := make([]string, len(groups))
	for i, g := range groups {
		lower[i] = strings.ToLower(g)
	}
	superadminGroup := strings.ToLower(cfg.OidcSuperadminGroup)
	adminGroup := strings.ToLower(cfg.OidcAdminGroup)
	hostManagerGroup := strings.ToLower(cfg.OidcHostManagerGroup)
	readonlyGroup := strings.ToLower(cfg.OidcReadonlyGroup)
	userGroup := strings.ToLower(cfg.OidcUserGroup)
	// Superadmin: in superadmin group alone
	if superadminGroup != "" {
		for _, g := range lower {
			if g == superadminGroup {
				return "superadmin"
			}
		}
	}
	if adminGroup != "" {
		for _, g := range lower {
			if g == adminGroup {
				return "admin"
			}
		}
	}
	if hostManagerGroup != "" {
		for _, g := range lower {
			if g == hostManagerGroup {
				return "host_manager"
			}
		}
	}
	if readonlyGroup != "" {
		for _, g := range lower {
			if g == readonlyGroup {
				return "readonly"
			}
		}
	}
	if userGroup != "" {
		for _, g := range lower {
			if g == userGroup {
				return "user"
			}
		}
	}
	return cfg.OidcDefaultRole
}

var usernameSanitize = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

func oidcBaseUsername(info *oidc.UserInfo) string {
	base := usernameSanitize.ReplaceAllString(strings.Split(info.PreferredUsername, "@")[0], "")
	if len(base) < 3 {
		base = usernameSanitize.ReplaceAllString(strings.Split(info.Email, "@")[0], "")
	}
	if len(base) > 32 {
		base = base[:32]
	}
	return base
}

func (h *OidcHandler) createOidcUser(ctx context.Context, info *oidc.UserInfo) *models.User {
	baseUsername := oidcBaseUsername(info)
	username := baseUsername
	counter := 1
	for {
		taken, err := h.users.ExistsByUsernameOrEmail(ctx, username, username, "")
		if err == nil && !taken {
			break
		}
		username = baseUsername + fmt.Sprintf("%d", counter)
		counter++
		if counter > 1000 {
			username = baseUsername + uuid.New().String()[:8]
			break
		}
	}
	role, onlyKeepsSuperadmin := h.mapGroupsToRole(ctx, info.Groups)
	if onlyKeepsSuperadmin {
		role = "user"
	}
	if h.log != nil && len(info.Groups) == 0 && h.oidcSyncRoles(ctx) {
		h.log.Warn("oidc no groups in token for new user", "email", info.Email, "hint", "Create a Scope Mapping in Authentik to add 'groups' claim")
	}
	// Must check the error: a transient failure would otherwise fail open and
	// promote an ordinary user to superadmin.
	setupDone, setupErr := h.users.SetupCompleted(ctx)
	if setupErr != nil {
		if h.log != nil {
			h.log.Error("oidc: cannot determine setup state, refusing to auto-create",
				"error", setupErr, "email", info.Email)
		}
		return nil
	}
	issuer := info.Issuer
	emailSetBy := store.EmailSetBySelf
	if verifiedEmail(info) != "" {
		emailSetBy = store.EmailSetBySSOVerified
	}
	newUser := func(role string) *models.User {
		return &models.User{
			ID:           uuid.New().String(),
			Username:     username,
			Email:        strings.ToLower(info.Email),
			Role:         role,
			IsActive:     true,
			FirstName:    strPtr(info.GivenName),
			LastName:     strPtr(info.FamilyName),
			OidcSub:      &info.Sub,
			OidcProvider: &issuer,
			AvatarURL:    strPtr(info.Picture),
			EmailSetBy:   &emailSetBy,
		}
	}
	if !setupDone {
		u := newUser("superadmin")
		audit := store.AuditEntry{
			Event:     auditEventFirstUserCreated,
			RequestID: requestIDFrom(ctx),
			Success:   true,
			Metadata:  map[string]any{"method": "oidc", "username": u.Username, "email": u.Email, "issuer": issuer},
		}
		err := h.users.CreateFirstOidcUser(ctx, u, info.Sub, issuer, strPtr(info.Picture), audit)
		if err == nil {
			if h.log != nil {
				h.log.Info("oidc first user promoted to superadmin", "email", info.Email)
			}
			if h.auth != nil {
				h.auth.emitFirstUserCreated(ctx, u, "oidc")
			}
			AutoSubscribeIfHosted(ctx, h.cfg != nil && h.cfg.AdminMode, h.users, h.log, u)
			return u
		}
		if !errors.Is(err, store.ErrSetupCompleted) {
			if h.log != nil {
				if store.IsUserIdentityConflict(err) {
					h.log.Warn("oidc create first user refused: username or email already in use", "email", info.Email)
				} else {
					h.log.Error("oidc create first user failed", "error", err, "email", info.Email)
				}
			}
			return nil
		}
	}
	create := h.users.CreateOidcUser
	if h.groupRole(ctx, info.Groups) == "" {
		create = h.users.CreateSelfMadeOidcUser
	}
	u := newUser(role)
	if err := create(ctx, u, info.Sub, issuer, strPtr(info.Picture)); err != nil {
		if h.log != nil {
			if store.IsUserIdentityConflict(err) {
				h.log.Warn("oidc create user refused: username or email already in use", "email", info.Email)
			} else {
				h.log.Error("oidc create user failed", "error", err, "email", info.Email)
			}
		}
		return nil
	}
	AutoSubscribeIfHosted(ctx, h.cfg != nil && h.cfg.AdminMode, h.users, h.log, u)
	return u
}
