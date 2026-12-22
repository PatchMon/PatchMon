package handler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"log/slog"

	"github.com/PatchMon/PatchMon/server-source-code/internal/authfail"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// Note: AuthHandler uses sessions and settings stores for profile, signup, etc.

// AuthHandler handles auth routes.
type AuthHandler struct {
	cfg                    *config.Config
	resolved               *config.ResolvedConfig
	users                  *store.UsersStore
	sessions               *store.SessionsStore
	terminals              *TerminalConns
	trustedDevices         *store.TrustedDevicesStore
	settings               *store.SettingsStore
	tfaLockout             *store.TfaLockoutStore
	loginLockout           *store.LoginLockoutStore
	pendingLogin           *store.PendingLoginStore
	releaseNotesAcceptance *store.ReleaseNotesAcceptanceStore
	db                     database.DBProvider
	notify                 *notifications.Emitter
	// emitEvent overrides notify.EmitEvent; set only by tests.
	emitEvent func(ctx context.Context, d *database.DB, host string, ev notifications.Event)
	log       *slog.Logger
	// permissions is optional - used by MeContext to surface role permission flags
	// (such as can_manage_billing) alongside the user response. Wired via
	// WithPermissions to avoid threading it through the constructor signature.
	permissions *store.PermissionsStore
	// Resolves the calling context's own settings; `resolved` is startup-only.
	cfgResolver *hostctx.ConfigResolver
	localAuth   LocalAuthPolicy
	tfaReplay   *store.TfaReplayStore
	audit       *store.AuditLogsStore
}

// LocalAuthPolicy reports whether the calling context has turned off password
// sign-in; a non-empty fallback is the reason it is allowed through regardless.
type LocalAuthPolicy interface {
	LocalAuthDecision(ctx context.Context) (disabled bool, fallback string)
	// LocalAuthConfiguredOff ignores the fallback and never contacts the provider.
	LocalAuthConfiguredOff(ctx context.Context) bool
}

// WithLocalAuthPolicy wires the per-context "disable local authentication" setting.
func (h *AuthHandler) WithLocalAuthPolicy(p LocalAuthPolicy) *AuthHandler {
	h.localAuth = p
	return h
}

func (h *AuthHandler) localAuthDecision(ctx context.Context) (disabled bool, fallback string) {
	if h.localAuth != nil {
		if disabled, fallback = h.localAuth.LocalAuthDecision(ctx); disabled || fallback != "" {
			return disabled, fallback
		}
	}
	return h.envDisablesLocalAuth(), ""
}

func (h *AuthHandler) envDisablesLocalAuth() bool {
	return h.cfg != nil && h.cfg.OidcEnabled && h.cfg.OidcDisableLocalAuth
}

func (h *AuthHandler) localAuthConfiguredOff(ctx context.Context) bool {
	return (h.localAuth != nil && h.localAuth.LocalAuthConfiguredOff(ctx)) || h.envDisablesLocalAuth()
}

// dummyPasswordHash must stay a valid hash at the cost used for real passwords,
// or the comparison against it returns early and the timing leak reopens.
const dummyPasswordHash = "$2a$12$Jf3V8YDiVO/jiJmbThjnYeiiuNro41Hsodwjpw3O977bmeZiXvPLC"

// spendPasswordCheck returns only errLoginBusy; the comparison itself always fails.
func spendPasswordCheck(ctx context.Context, password string) error {
	if err := loginBcrypt.compare(ctx, dummyPasswordHash, strings.TrimSpace(password)); errors.Is(err, errLoginBusy) {
		return err
	}
	return nil
}

var errLoginBusy = errors.New("sign-in capacity exhausted")

// bcryptGateWait bounds the queue. A var so tests can shorten it.
var bcryptGateWait = 5 * time.Second

// writeLoginBusy must stay identical for every path, or saturation becomes an
// account-existence oracle.
func (h *AuthHandler) writeLoginBusy(w http.ResponseWriter, r *http.Request, username string) {
	h.logLoginFailure(r, "busy", username, "")
	w.Header().Set("Retry-After", "5")
	Error(w, http.StatusServiceUnavailable, "Too many sign-in attempts, try again shortly")
}

// bcryptGate caps concurrent sign-in bcrypt work for the whole process, so a
// username spray queues instead of starving every context of CPU.
type bcryptGate chan struct{}

var loginBcrypt = make(bcryptGate, loginBcryptSlots(runtime.GOMAXPROCS(0)))

// loginBcryptSlots leaves at least half the cores for everything else.
func loginBcryptSlots(procs int) int {
	return max(1, procs/2)
}

func (g bcryptGate) do(ctx context.Context, fn func() error) error {
	wait := time.NewTimer(bcryptGateWait)
	defer wait.Stop()
	select {
	case g <- struct{}{}:
	case <-ctx.Done():
		return errLoginBusy
	case <-wait.C:
		return errLoginBusy
	}
	defer func() { <-g }()
	return fn()
}

func (g bcryptGate) compare(ctx context.Context, hash, password string) error {
	return g.do(ctx, func() error {
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	})
}

const passwordBcryptCost = 12

// upgradePasswordHash rehashes a password stored at a lower cost, which would
// otherwise answer faster than dummyPasswordHash and stand out by timing.
func (h *AuthHandler) upgradePasswordHash(ctx context.Context, user *models.User, password string) {
	var newHash []byte
	err := loginBcrypt.do(ctx, func() error {
		var genErr error
		newHash, genErr = bcrypt.GenerateFromPassword([]byte(password), passwordBcryptCost)
		return genErr
	})
	if err == nil {
		var upgraded bool
		if upgraded, err = h.users.UpgradePasswordHash(ctx, user.ID, *user.PasswordHash, string(newHash)); upgraded {
			v := string(newHash)
			user.PasswordHash = &v
		} else if err == nil {
			h.readUpgradedHash(ctx, user, password)
		}
	}
	if err != nil && h.log != nil {
		h.log.Warn("password hash upgrade failed", "user_id", user.ID, "error", err)
	}
}

// readUpgradedHash takes over the hash that another sign-in with the same password has just stored.
func (h *AuthHandler) readUpgradedHash(ctx context.Context, user *models.User, password string) {
	fresh, err := h.users.GetByID(ctx, user.ID)
	if err == nil && fresh.PasswordHash != nil && loginBcrypt.compare(ctx, strings.TrimSpace(*fresh.PasswordHash), password) == nil {
		user.PasswordHash = fresh.PasswordHash
	}
}

// WithConfigResolver wires the per-context config resolver.
func (h *AuthHandler) WithConfigResolver(r *hostctx.ConfigResolver) *AuthHandler {
	h.cfgResolver = r
	return h
}

// resolvedFor returns the effective config for ctx's context.
func (h *AuthHandler) resolvedFor(ctx context.Context) *config.ResolvedConfig {
	if rc := h.cfgResolver.Resolve(ctx); rc != nil {
		return rc
	}
	return h.resolved
}

// WithTerminalConns lets ending a session close the SSH terminals opened from it.
func (h *AuthHandler) WithTerminalConns(t *TerminalConns) *AuthHandler {
	h.terminals = t
	return h
}

// WithPermissions attaches a PermissionsStore to the handler. Returns the handler
// so it can be chained from NewAuthHandler. Safe to call with nil.
func (h *AuthHandler) WithPermissions(p *store.PermissionsStore) *AuthHandler {
	h.permissions = p
	return h
}

// NewAuthHandler creates a new auth handler.
func NewAuthHandler(cfg *config.Config, resolved *config.ResolvedConfig, users *store.UsersStore, sessions *store.SessionsStore, trustedDevices *store.TrustedDevicesStore, settings *store.SettingsStore, tfaLockout *store.TfaLockoutStore, loginLockout *store.LoginLockoutStore, pendingLogin *store.PendingLoginStore, releaseNotesAcceptance *store.ReleaseNotesAcceptanceStore, db database.DBProvider, notify *notifications.Emitter, log *slog.Logger) *AuthHandler {
	return &AuthHandler{cfg: cfg, resolved: resolved, users: users, sessions: sessions, trustedDevices: trustedDevices, settings: settings, tfaLockout: tfaLockout, loginLockout: loginLockout, pendingLogin: pendingLogin, releaseNotesAcceptance: releaseNotesAcceptance, db: db, notify: notify, log: log}
}

// DeviceTrustCookieName is the HttpOnly cookie carrying the raw trust token.
// Decoupled from the session cookies: survives logout, dies only on revoke or expiry.
const DeviceTrustCookieName = "patchmon_device_trust"

// hasValidDeviceTrust looks up a trust record for the given user based on the
// inbound patchmon_device_trust cookie. Returns the matched record or nil.
// The match is keyed exclusively on (user_id, sha256(cookie_value)) — no IP,
// user-agent, or fingerprint is involved, so the trust survives network changes
// and browser updates.
func (h *AuthHandler) hasValidDeviceTrust(r *http.Request, userID string) *models.TrustedDevice {
	if h.trustedDevices == nil {
		return nil
	}
	c, err := r.Cookie(DeviceTrustCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	hash := store.HashTrustToken(c.Value)
	if hash == "" {
		return nil
	}
	td, err := h.trustedDevices.FindValid(r.Context(), userID, hash)
	if err != nil {
		if h.log != nil {
			h.log.Debug("trusted device lookup failed", "user_id", userID, "error", err)
		}
		return nil
	}
	return td
}

// setDeviceTrustCookie writes the raw trust token to the response as an
// HttpOnly cookie with a lifetime matching the trust record's expiry.
func (h *AuthHandler) setDeviceTrustCookie(w http.ResponseWriter, r *http.Request, rawToken string, expiresAt time.Time) {
	secure := isSecureRequest(r) && h.cfg.Env == "production"
	http.SetCookie(w, &http.Cookie{
		Name:     DeviceTrustCookieName,
		Value:    rawToken,
		Path:     "/",
		MaxAge:   int(time.Until(expiresAt).Seconds()),
		Expires:  expiresAt,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// clearDeviceTrustCookie expires the trust cookie on the client. Called only
// on explicit revocation paths, never on ordinary logout.
func clearDeviceTrustCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     DeviceTrustCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
	})
}

// LoginRequest is the request body for login.
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is the response for login (frontend expects token, not access_token).
type LoginResponse struct {
	Token        string       `json:"token"`
	AccessToken  string       `json:"access_token,omitempty"`
	RefreshToken string       `json:"refresh_token"`
	ExpiresIn    int64        `json:"expires_in"`
	ExpiresAt    string       `json:"expires_at,omitempty"`
	User         UserResponse `json:"user"`
}

// UserResponse is a user in API responses.
type UserResponse struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	Role     string `json:"role"`
}

// Login handles POST /auth/login.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	localAuthOff, localAuthFallback := h.localAuthDecision(r.Context())
	if localAuthOff {
		h.logLoginFailure(r, "local_auth_disabled", "", "")
		Error(w, http.StatusForbidden, "Local authentication is disabled. Please use SSO.")
		return
	}
	var req LoginRequest
	if err := decodeJSON(r, &req); err != nil {
		h.logLoginFailure(r, "malformed_request", "", "")
		if h.log != nil {
			h.log.Debug("auth login invalid body", "error", err)
		}
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Username == "" || req.Password == "" {
		h.logLoginFailure(r, "missing_credentials", req.Username, "")
		Error(w, http.StatusBadRequest, "username and password required")
		return
	}
	// No real identifier approaches this. Rejecting here keeps an oversized body
	// out of the user lookup and out of the lockout key.
	if len(req.Username) > maxLoginIdentifierBytes {
		h.logLoginFailure(r, "username_too_long", "", "", "length", len(req.Username))
		Error(w, http.StatusBadRequest, "username and password required")
		return
	}
	if h.log != nil {
		h.log.Debug("auth login attempt", "username", req.Username)
	}

	// Login lockout: check before password verification
	if h.loginLockout != nil {
		identifier := h.loginLockout.Identifier(h.clientIP(r), req.Username)
		if locked, remainingSec := h.loginLockout.IsLocked(r.Context(), identifier); locked {
			h.logLoginFailure(r, "locked_out", req.Username, "")
			writeLoginLockedResponse(w, remainingSec)
			return
		}
	}

	user, err := h.users.GetByUsernameOrEmail(r.Context(), req.Username)
	if err != nil {
		// A DB failure is not a wrong username. Counting it would let an outage
		// lock out the very people retrying a correct password.
		if spendPasswordCheck(r.Context(), req.Password) != nil {
			h.writeLoginBusy(w, r, req.Username)
			return
		}
		if authfail.Outage(err) {
			authfail.WriteUnavailable(w, "auth login", err, "ip", h.clientIP(r))
			return
		}
		// An unknown username consumes an attempt too, so that a 429 is reachable
		// for names that do not exist and stops being an "account exists" signal.
		// Deliberately no notification event: the username is unbounded attacker
		// input and each distinct guess would write a row.
		if h.loginLockout != nil {
			identifier := h.loginLockout.Identifier(h.clientIP(r), req.Username)
			if _, locked := h.loginLockout.RecordFailedAttempt(r.Context(), identifier); locked {
				h.logLoginFailure(r, "user_not_found", req.Username, "", "locked", true)
				writeLoginLockedResponse(w, h.lockoutRemaining(r.Context(), identifier))
				return
			}
		}
		h.logLoginFailure(r, "user_not_found", req.Username, "")
		Error(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}
	if h.log != nil {
		h.log.Debug("auth login user found", "user_id", user.ID, "username", user.Username, "is_active", user.IsActive, "has_password", user.PasswordHash != nil)
	}
	// Consumes an attempt as well. If it did not, the absence of a lockout would
	// identify exactly the SSO-only accounts, now that unknown usernames do lock out.
	if user.PasswordHash == nil {
		if spendPasswordCheck(r.Context(), req.Password) != nil {
			h.writeLoginBusy(w, r, req.Username)
			return
		}
		if locked := h.recordLoginFailure(w, r, req.Username); locked {
			h.logLoginFailure(r, "no_password_set", req.Username, user.ID, "locked", true)
			return
		}
		h.logLoginFailure(r, "no_password_set", req.Username, user.ID)
		Error(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	// Trim hash - database/text drivers can introduce trailing whitespace that breaks bcrypt
	hash := strings.TrimSpace(*user.PasswordHash)
	// Trim password - forms often introduce accidental leading/trailing whitespace
	password := strings.TrimSpace(req.Password)
	if err := loginBcrypt.compare(r.Context(), hash, password); err != nil {
		if errors.Is(err, errLoginBusy) {
			h.writeLoginBusy(w, r, req.Username)
			return
		}
		if h.loginLockout != nil {
			identifier := h.loginLockout.Identifier(h.clientIP(r), req.Username)
			_, locked := h.loginLockout.RecordFailedAttempt(r.Context(), identifier)
			if locked {
				h.emitEventAsync(r, notifications.Event{
					Type:          "account_locked",
					Severity:      "error",
					Title:         "Account Locked",
					Message:       "Account locked due to too many failed login attempts for user " + user.Username + ".",
					ReferenceType: "user",
					ReferenceID:   user.ID,
					Metadata: map[string]interface{}{
						"user_id":    user.ID,
						"username":   user.Username,
						"ip_address": h.clientIP(r),
						"user_agent": r.UserAgent(),
					},
				})
				h.logLoginFailure(r, "invalid_password", req.Username, user.ID, "locked", true)
				writeLoginLockedResponse(w, h.lockoutRemaining(r.Context(), identifier))
				return
			}
		}
		h.emitEventAsync(r, notifications.Event{
			Type:          "user_login_failed",
			Severity:      "warning",
			Title:         "Failed Login Attempt",
			Message:       "Failed login attempt for user " + user.Username + ".",
			ReferenceType: "user",
			ReferenceID:   user.ID,
			Metadata: map[string]interface{}{
				"user_id":    user.ID,
				"username":   user.Username,
				"ip_address": h.clientIP(r),
				"user_agent": r.UserAgent(),
				"reason":     "invalid_password",
			},
		})
		h.logLoginFailure(r, "invalid_password", req.Username, user.ID)
		if h.log != nil {
			h.log.Debug("auth login bcrypt failed", "user_id", user.ID, "hash_len", len(hash), "bcrypt_err", err.Error())
		}
		Error(w, http.StatusUnauthorized, "Invalid credentials")
		return
	}

	// Only after the password is proven, so the message cannot confirm a disabled account to a guesser.
	if !user.IsActive {
		if locked := h.recordLoginFailure(w, r, req.Username); locked {
			h.logLoginFailure(r, "account_disabled", req.Username, user.ID, "locked", true)
			return
		}
		h.logLoginFailure(r, "account_disabled", req.Username, user.ID)
		Error(w, http.StatusUnauthorized, "Account is disabled")
		return
	}

	if localAuthFallback != "" {
		// Answered like a wrong password, so an outage is not a password oracle for ordinary accounts.
		if user.Role != "superadmin" {
			h.recordAuditAsync(r, auditEventSSOFallbackRefused, user, false, map[string]any{"reason": "not_superadmin", "sso_reason": localAuthFallback})
			if locked := h.recordLoginFailure(w, r, req.Username); locked {
				h.logLoginFailure(r, "sso_fallback_not_superadmin", req.Username, user.ID, "locked", true)
				return
			}
			h.logLoginFailure(r, "sso_fallback_not_superadmin", req.Username, user.ID)
			Error(w, http.StatusUnauthorized, "Invalid credentials")
			return
		}
		if !user.TfaEnabled {
			h.recordAuditAsync(r, auditEventSSOFallbackRefused, user, false, map[string]any{"reason": "tfa_required", "sso_reason": localAuthFallback})
			h.emitEventAsync(r, notifications.Event{
				Type:          "sso_fallback_refused",
				Severity:      "warning",
				Title:         "Password Login Refused During SSO Outage",
				Message:       "Superadmin " + user.Username + " tried to sign in with a password while the SSO provider is unreachable, and was refused because two-factor authentication is not set up.",
				ReferenceType: "user",
				ReferenceID:   user.ID,
				Metadata: map[string]interface{}{
					"user_id":    user.ID,
					"username":   user.Username,
					"ip_address": h.clientIP(r),
					"user_agent": r.UserAgent(),
					"reason":     localAuthFallback,
				},
			})
			if locked := h.recordLoginFailure(w, r, req.Username); locked {
				h.logLoginFailure(r, "sso_fallback_tfa_required", req.Username, user.ID, "sso_reason", localAuthFallback, "locked", true)
				return
			}
			h.logLoginFailure(r, "sso_fallback_tfa_required", req.Username, user.ID, "sso_reason", localAuthFallback)
			Error(w, http.StatusForbidden, "Your identity provider is unreachable. Password sign-in is only allowed in that case for superadmins with two-factor authentication, which is not set up on this account.")
			return
		}
	}

	// Rehash exactly what was just verified; bcrypt cannot hash more than 72 bytes.
	if cost, err := bcrypt.Cost([]byte(hash)); err == nil && cost < passwordBcryptCost && len(password) <= 72 {
		h.upgradePasswordHash(r.Context(), user, password)
	}

	// Clear lockout on success
	if h.loginLockout != nil {
		identifier := h.loginLockout.Identifier(h.clientIP(r), req.Username)
		h.loginLockout.ClearFailedAttempts(r.Context(), identifier)
	}

	// TFA check: if enabled, require TFA verification unless a valid device-trust
	// cookie is present. Trust is keyed on (user_id, sha256(cookie_value)) only;
	// it is independent from the user_sessions table, network, and user-agent.
	if user.TfaEnabled {
		var td *models.TrustedDevice
		if localAuthFallback == "" {
			td = h.hasValidDeviceTrust(r, user.ID)
		}
		if td == nil {
			// Single-use proof the password was verified; VerifyTfa requires it.
			if h.pendingLogin == nil {
				if h.log != nil {
					h.log.Error("auth: pending-login store not configured, cannot start TFA")
				}
				Error(w, http.StatusInternalServerError, "Unable to start two-factor verification")
				return
			}
			ticket, err := h.pendingLogin.Create(r.Context(), user)
			if err != nil {
				if h.log != nil {
					h.log.Error("auth: failed to issue pending-login ticket", "user_id", user.ID, "error", err)
				}
				Error(w, http.StatusInternalServerError, "Unable to start two-factor verification")
				return
			}
			if h.log != nil {
				if localAuthFallback != "" {
					h.log.Warn("sso fallback: superadmin password accepted, two-factor pending", append(h.loginAttrs(r, user), "reason", localAuthFallback)...)
				} else {
					h.log.Info("password accepted, two-factor pending", h.loginAttrs(r, user)...)
				}
			}
			JSON(w, http.StatusOK, map[string]interface{}{
				"message":     "TFA verification required",
				"requiresTfa": true,
				"username":    user.Username,
				"tfaTicket":   ticket,
			})
			return
		}
		// Best-effort touch of last_used_at for the audit trail.
		if err := h.trustedDevices.TouchLastUsed(r.Context(), td.ID); err != nil && h.log != nil {
			h.log.Debug("trusted device touch failed", "id", td.ID, "error", err)
		}
	}

	h.completeLogin(w, r, user, false, "")
}

func (h *AuthHandler) loginAttrs(r *http.Request, user *models.User) []any {
	attrs := []any{"user_id", user.ID, "username", user.Username, "ip", h.clientIP(r)}
	if host := hostctx.TenantHostKey(r.Context()); host != "" {
		attrs = append(attrs, "host", host)
	}
	return attrs
}

// VerifyTfaRequest is the request body for verify-tfa.
type VerifyTfaRequest struct {
	Username   string `json:"username"`
	Token      string `json:"token"`
	RememberMe bool   `json:"remember_me"` // frontend sends snake_case
	// Single-use proof of the first factor, issued by Login.
	TfaTicket string `json:"tfa_ticket"`
}

// VerifyTfa handles POST /auth/verify-tfa.
func (h *AuthHandler) VerifyTfa(w http.ResponseWriter, r *http.Request) {
	off, ssoFallback := h.localAuthDecision(r.Context())
	if off {
		h.logLoginFailure(r, "local_auth_disabled", "", "")
		Error(w, http.StatusForbidden, "Local authentication is disabled. Please use SSO.")
		return
	}
	var req VerifyTfaRequest
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Token = strings.ToUpper(strings.TrimSpace(req.Token))
	if len(req.Token) != 6 {
		Error(w, http.StatusBadRequest, "6-character token required")
		return
	}
	if !util.TokenRegex.MatchString(req.Token) {
		h.logLoginFailure(r, "tfa_token_malformed", "", "")
		Error(w, http.StatusBadRequest, "Token must be 6 alphanumeric characters")
		return
	}

	// Consumed whether or not the code is correct, so a captured ticket cannot
	// be replayed. The user comes from the ticket, never from the request body.
	if h.pendingLogin == nil {
		if h.log != nil {
			h.log.Error("auth: pending-login store not configured, refusing TFA verification")
		}
		Error(w, http.StatusInternalServerError, "Two-factor verification unavailable")
		return
	}
	pending, err := h.pendingLogin.Consume(r.Context(), req.TfaTicket)
	if err != nil {
		// The username is whatever the client typed; the trusted identity comes
		// from the ticket, which is exactly what failed here.
		h.logLoginFailure(r, "tfa_ticket_invalid", "", "", "claimed_username", truncateForLog(req.Username, 64))
		Error(w, http.StatusUnauthorized, "Login session expired, please sign in again")
		return
	}

	user, err := h.users.GetByID(r.Context(), pending.UserID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth verify-tfa", err, "user_id", pending.UserID)
		return
	}
	if err != nil || user == nil || !user.IsActive || !user.TfaEnabled || user.TfaSecret == nil || (ssoFallback != "" && user.Role != "superadmin") {
		h.logLoginFailure(r, "tfa_user_ineligible", "", pending.UserID)
		Error(w, http.StatusUnauthorized, "Invalid credentials or TFA not enabled")
		return
	}
	if !pending.StillHolds(user) {
		h.logLoginFailure(r, "tfa_ticket_outdated", user.Username, user.ID)
		Error(w, http.StatusUnauthorized, "Login session expired, please sign in again")
		return
	}

	if h.tfaLockout != nil {
		locked, _ := h.tfaLockout.IsTFALocked(r.Context(), user.ID)
		if locked {
			h.logLoginFailure(r, "tfa_locked_out", user.Username, user.ID)
			Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
			return
		}
	}

	verified, err := verifyTfaCode(r.Context(), h.users, h.tfaReplay, user, req.Token)
	if err != nil {
		if h.log != nil {
			h.log.Error("auth: tfa verification failed", "user_id", user.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Two-factor verification unavailable")
		return
	}

	if !verified {
		if h.tfaLockout != nil {
			attempts, locked := h.tfaLockout.RecordFailedAttempt(r.Context(), user.ID)
			if locked {
				h.logLoginFailure(r, "invalid_tfa_code", user.Username, user.ID, "locked", true)
				Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
				return
			}
			h.logLoginFailure(r, "invalid_tfa_code", user.Username, user.ID)
			remaining := h.getMaxTfaAttempts(r.Context()) - attempts
			if remaining < 0 {
				remaining = 0
			}
			JSON(w, http.StatusUnauthorized, map[string]interface{}{
				"error":             "Invalid verification code",
				"remainingAttempts": remaining,
			})
			return
		}
		h.logLoginFailure(r, "invalid_tfa_code", user.Username, user.ID)
		Error(w, http.StatusUnauthorized, "Invalid verification code")
		return
	}

	if h.tfaLockout != nil {
		h.tfaLockout.ClearFailedAttempts(r.Context(), user.ID)
	}

	h.completeLogin(w, r, user, req.RememberMe && ssoFallback == "", ssoFallback)
}

const (
	auditEventSSOFallbackLogin   = "sso_fallback_login"
	auditEventSSOFallbackRefused = "sso_fallback_refused"
)

// WithAudit wires the audit_logs writer.
func (h *AuthHandler) WithAudit(a *store.AuditLogsStore) *AuthHandler {
	h.audit = a
	return h
}

func (h *AuthHandler) recordAudit(r *http.Request, event string, user *models.User, success bool, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(r.Context(), newAuditEntry(r, event, user.ID, user.ID, success, metadata)); err != nil && h.log != nil {
		h.log.Error("auth: audit write failed", "event", event, "user_id", user.ID, "error", err)
	}
}

// pendingAuditWrites bounds background audit writes on sign-in paths, which must
// stay off the request so a correct password answers as fast as a wrong one.
var pendingAuditWrites = make(chan struct{}, 16)

func (h *AuthHandler) recordAuditAsync(r *http.Request, event string, user *models.User, success bool, metadata map[string]any) {
	h.recordAuditAsyncFor(r, event, user.ID, success, metadata)
}

func (h *AuthHandler) recordAuditAsyncFor(r *http.Request, event, userID string, success bool, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	select {
	case pendingAuditWrites <- struct{}{}:
	default:
		if h.log != nil {
			h.log.Warn("audit write dropped: too many pending", "event", event, "user_id", userID)
		}
		return
	}
	entry := newAuditEntry(r, event, userID, userID, success, metadata)
	ctx := context.WithoutCancel(r.Context())
	go func() {
		defer func() { <-pendingAuditWrites }()
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := h.audit.Record(ctx, entry); err != nil && h.log != nil {
			h.log.Error("auth: audit write failed", "event", event, "user_id", userID, "error", err)
		}
	}()
}

// recordSSOFallbackLogin marks a session issued only because the SSO provider
// was unreachable.
func (h *AuthHandler) recordSSOFallbackLogin(r *http.Request, user *models.User, reason string) {
	ip := h.clientIP(r)
	h.recordAudit(r, auditEventSSOFallbackLogin, user, true, map[string]any{"sso_reason": reason})
	if h.log != nil {
		attrs := []any{"audit_action", "sso_fallback_login", "user_id", user.ID, "username", user.Username, "ip", ip, "reason", reason}
		if host := hostctx.TenantHostKey(r.Context()); host != "" {
			attrs = append(attrs, "host", host)
		}
		h.log.Warn("password login allowed because the SSO provider is unreachable", attrs...)
	}
	h.emitEventAsync(r, notifications.Event{
		Type:          "sso_fallback_login",
		Severity:      "warning",
		Title:         "Password Login During SSO Outage",
		Message:       "Superadmin " + user.Username + " signed in with a password because the SSO provider is unreachable.",
		ReferenceType: "user",
		ReferenceID:   user.ID,
		Metadata: map[string]interface{}{
			"user_id":    user.ID,
			"username":   user.Username,
			"ip_address": ip,
			"user_agent": r.UserAgent(),
			"reason":     reason,
		},
	})
}

func cookieSameSite(env string, useLax, secure bool) http.SameSite {
	if !useLax && env == "production" && secure {
		return http.SameSiteStrictMode
	}
	return http.SameSiteLaxMode
}

// setAccessCookie writes the access-token cookie. Shared by login and by
// /auth/refresh. Refresh passes useLax=false: the Lax relaxation exists for the
// IdP redirect chain at login time, and a refresh is an ordinary same-origin XHR
// that has no need of it.
func setAccessCookie(w http.ResponseWriter, r *http.Request, accessToken string, tokenMaxAge int64, env string, useLax, browserSessionCookies bool) {
	secure := isSecureRequest(r)
	maxAge := int(tokenMaxAge)
	if browserSessionCookies {
		maxAge = 0
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "token",
		Value:    accessToken,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure && env == "production",
		SameSite: cookieSameSite(env, useLax, secure),
	})
}

// setAuthCookiesWithRemember sets cookies; rememberMe uses 30-day refresh token.
// useLax forces SameSite=Lax (required for OIDC redirects from IdP).
// browserSessionCookies: when true, both cookies use MaxAge 0 (session cookies) so they are not
// persisted to disk and are dropped when the browser session ends (close all windows / quit).
func setAuthCookiesWithRemember(w http.ResponseWriter, r *http.Request, accessToken, refreshToken string, tokenMaxAge int64, rememberMe bool, env string, useLax bool, browserSessionCookies bool) {
	secure := isSecureRequest(r)
	sameSite := cookieSameSite(env, useLax, secure)
	setAccessCookie(w, r, accessToken, tokenMaxAge, env, useLax, browserSessionCookies)
	refreshMaxAge := 7 * 24 * 3600 // 7 days
	if rememberMe {
		refreshMaxAge = 30 * 24 * 3600 // 30 days
	}
	if browserSessionCookies {
		refreshMaxAge = 0
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "refresh_token",
		Value:    refreshToken,
		Path:     "/",
		MaxAge:   refreshMaxAge,
		HttpOnly: true,
		Secure:   secure && env == "production",
		SameSite: sameSite,
	})
}

// completeLogin creates tokens (ssoFallback is why a password was allowed although SSO is required), optionally creates session for remember-me, sets cookies, returns JSON.
func (h *AuthHandler) completeLogin(w http.ResponseWriter, r *http.Request, user *models.User, rememberMe bool, ssoFallback string) {
	expiresIn := h.getJwtExpiresInSeconds(r.Context())

	refreshExpSec := int64(7 * 24 * 3600)
	if rememberMe {
		refreshExpSec = 30 * 24 * 3600
	}
	refreshToken, err := h.createRefreshToken(user.ID, user.Role, refreshExpSec)
	if err != nil {
		if h.log != nil {
			h.log.Error("auth token creation failed", "user_id", user.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to create token")
		return
	}

	// Always create/reuse a session so it shows in the active sessions list.
	// Session reuse is keyed on X-Device-ID (stable across IP/UA changes).
	in := h.newSession(r, refreshToken, refreshExpSec)
	if ssoFallback != "" {
		in.OnlyRole = "superadmin"
	}

	// Mint a device-trust token when the user asked to skip MFA on this device.
	var trustExpiresAt time.Time
	var trustToken string
	if rememberMe && user.TfaEnabled && h.trustedDevices != nil {
		trustDuration := parseTfaRememberDuration(h.getTfaRememberMeExpiresIn(r.Context()))
		trustExpiresAt = time.Now().Add(trustDuration)
		rawToken, tokenHash, genErr := store.GenerateTrustToken()
		if genErr != nil {
			if h.log != nil {
				h.log.Error("trust token generation failed", "user_id", user.ID, "error", genErr)
			}
		} else {
			trustToken = rawToken
			in.TrustDevice = &store.CreateTrustedDeviceParams{
				UserID:    user.ID,
				TokenHash: tokenHash,
				DeviceID:  in.DeviceID,
				UserAgent: in.UserAgent,
				IPAddress: in.IP,
				Label:     buildDeviceLabel(in.UserAgent),
				ExpiresAt: trustExpiresAt,
			}
		}
	}

	signedIn, sessErr := h.sessions.SignIn(r.Context(), user, in)
	if sessErr != nil {
		h.logSessionRefused(r, "password", user, sessErr)
	}
	if errors.Is(sessErr, store.ErrSignInChanged) {
		Error(w, http.StatusUnauthorized, signInChangedMessage)
		return
	}
	if sessErr != nil {
		Error(w, http.StatusInternalServerError, "Failed to create session")
		return
	}
	if signedIn.TrustErr != nil {
		if h.log != nil {
			h.log.Error("trusted device create failed", "user_id", user.ID, "error", signedIn.TrustErr)
		}
	} else if in.TrustDevice != nil {
		h.setDeviceTrustCookie(w, r, trustToken, trustExpiresAt)
	}
	h.recordLastLogin(r, user)
	if h.log != nil {
		h.log.Info("login succeeded", h.loginAttrs(r, user)...)
	}
	if ssoFallback != "" {
		h.recordSSOFallbackLogin(r, user, ssoFallback)
	}

	accessToken, err := h.createAccessToken(user.ID, user.Role, signedIn.Session.ID, expiresIn)
	if err != nil {
		if h.log != nil {
			h.log.Error("auth token creation failed", "user_id", user.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to create token")
		return
	}

	expiresAt := time.Now().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339)

	setAuthCookiesWithRemember(w, r, accessToken, refreshToken, expiresIn, rememberMe, h.cfg.Env, false, h.authBrowserSessionCookies(r.Context()))

	// Emit user_login event
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "user_login",
				Severity:      "informational",
				Title:         "User Login",
				Message:       "User " + user.Username + " logged in successfully.",
				ReferenceType: "user",
				ReferenceID:   user.ID,
				Metadata: map[string]interface{}{
					"user_id":    user.ID,
					"username":   user.Username,
					"role":       user.Role,
					"ip_address": h.clientIP(r),
					"user_agent": r.UserAgent(),
				},
			})
		}
	}

	resp := map[string]interface{}{
		"message":       "Login successful",
		"token":         accessToken,
		"refresh_token": refreshToken,
		"expires_in":    expiresIn,
		"expires_at":    expiresAt,
		"user":          h.buildUserResponse(r.Context(), user),
	}
	if rememberMe && !trustExpiresAt.IsZero() {
		resp["tfa_bypass_until"] = trustExpiresAt.Format(time.RFC3339)
	}
	if user.TfaEnrolmentPending() {
		resp["tfaEnrolmentRequired"] = true
	}
	if user.PasswordChangePending() {
		resp["passwordChangeRequired"] = true
	}
	JSON(w, http.StatusOK, resp)
}

// buildDeviceLabel produces a short "Browser on OS" string from a User-Agent.
// Used for display in the Trusted Devices list; never used for trust decisions.
func buildDeviceLabel(ua string) string {
	p := parseUserAgent(ua)
	browser := p["browser"]
	os := p["os"]
	if browser == "" {
		browser = "Unknown browser"
	}
	if os == "" {
		os = "Unknown OS"
	}
	return browser + " on " + os
}

// clientIP returns the IP used for login lockout and session audit records.
//
// When TRUST_PROXY is on, the RealIP middleware has already resolved
// X-Forwarded-For into RemoteAddr; when it is off, RemoteAddr is the raw peer.
// Either way RemoteAddr is the correct source, and reading the header here
// would reintroduce lockout evasion via a client-supplied leftmost entry.
func (h *AuthHandler) clientIP(r *http.Request) string {
	return requestClientIP(r)
}

// maxLoginIdentifierBytes caps the username accepted at sign-in. 254 is the
// practical maximum length of an email address, and usernames are shorter.
const maxLoginIdentifierBytes = 254

// truncateForLog bounds unauthenticated input before it reaches the log.
func truncateForLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.ToValidUTF8(s[:max], "") + "..."
}

// pendingAuthEvents bounds the background goroutines sign-in events can hold,
// so a spray of failures cannot pile them up behind a slow database.
var pendingAuthEvents = newEventSlots(64, 1024)

// pendingSSOFallbackEvents is reserved so a spray of failed logins cannot crowd
// out the outage-fallback alerts.
var pendingSSOFallbackEvents = newEventSlots(8, 128)

var pendingRoleSyncEvents = newEventSlots(8, 128)

func slotsFor(eventType string) *eventSlots {
	if strings.HasPrefix(eventType, "sso_fallback_") {
		return pendingSSOFallbackEvents
	}
	if eventType == auditEventOidcRoleSyncRefused {
		return pendingRoleSyncEvents
	}
	return pendingAuthEvents
}

// eventSlots caps pending events per context host, so a context whose webhook never answers
// cannot take another context's share, under a process-wide ceiling.
type eventSlots struct {
	mu      sync.Mutex
	perHost int
	total   int
	n       int
	used    map[string]int
}

func newEventSlots(perHost, total int) *eventSlots {
	return &eventSlots{perHost: perHost, total: total, used: map[string]int{}}
}

func (s *eventSlots) acquire(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n >= s.total || s.used[host] >= s.perHost {
		return false
	}
	s.n++
	s.used[host]++
	return true
}

func (s *eventSlots) release(host string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n--
	if s.used[host]--; s.used[host] <= 0 {
		delete(s.used, host)
	}
}

func (s *eventSlots) pending(host string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.used[host]
}

// emitEventAsync sends a notification event without making the caller wait on
// it, so a wrong password for a real account answers as fast as any other.
func (h *AuthHandler) emitEventAsync(r *http.Request, ev notifications.Event) {
	emit := h.emitEvent
	if emit == nil && h.notify != nil {
		emit = h.notify.EmitEvent
	}
	if emit == nil || h.db == nil {
		return
	}
	d := h.db.DB(r.Context())
	if d == nil {
		return
	}
	slots := slotsFor(ev.Type)
	host := hostctx.TenantHostKey(r.Context())
	if !slots.acquire(host) {
		if h.log != nil {
			h.log.Warn("notification event dropped: too many pending", "event_type", ev.Type, "host", host)
		}
		return
	}
	ctx := context.WithoutCancel(r.Context())
	go func() {
		defer slots.release(host)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		emit(ctx, d, host, ev)
	}()
}

// logLoginFailure records a rejected sign-in at Warn, so it is visible at the
// default log level rather than only under LOG_LEVEL=debug. One line per
// rejected request; extra carries any additional slog attributes.
func (h *AuthHandler) logLoginFailure(r *http.Request, reason, username, userID string, extra ...any) {
	if h.log == nil {
		return
	}
	attrs := []any{
		"reason", reason,
		"ip", h.clientIP(r),
		"user_agent", truncateForLog(r.UserAgent(), 200),
	}
	if username != "" {
		attrs = append(attrs, "username", truncateForLog(username, 64))
	}
	if userID != "" {
		attrs = append(attrs, "user_id", userID)
	}
	if host := hostctx.TenantHostKey(r.Context()); host != "" {
		attrs = append(attrs, "host", host)
	}
	h.log.Warn("login failed", append(attrs, extra...)...)
}

// recordLoginFailure counts an attempt against the lockout for branches that
// reject before a password is ever checked, and writes the 429 itself when that
// attempt is the one that trips it. Returning 401 on the trip and only 429 on
// the request after would make the lockout arrive a request later than it does
// for an unknown username, which is the enumeration signal this exists to close.
func (h *AuthHandler) recordLoginFailure(w http.ResponseWriter, r *http.Request, username string) (handled bool) {
	if h.loginLockout == nil {
		return false
	}
	identifier := h.loginLockout.Identifier(h.clientIP(r), username)
	if _, locked := h.loginLockout.RecordFailedAttempt(r.Context(), identifier); !locked {
		return false
	}
	writeLoginLockedResponse(w, h.lockoutRemaining(r.Context(), identifier))
	return true
}

// lockoutRemaining returns seconds left on a lockout, falling back to the
// configured duration when Redis cannot supply a TTL.
func (h *AuthHandler) lockoutRemaining(ctx context.Context, identifier string) int {
	if h.loginLockout == nil {
		return 0
	}
	if _, remainingSec := h.loginLockout.IsLocked(ctx, identifier); remainingSec > 0 {
		return remainingSec
	}
	if h.resolved != nil {
		return h.resolvedFor(ctx).LockoutDurationMin * 60
	}
	return 900
}

func writeLoginLockedResponse(w http.ResponseWriter, remainingSec int) {
	w.Header().Set("Retry-After", strconv.Itoa(remainingSec))
	JSON(w, http.StatusTooManyRequests, map[string]interface{}{
		"message":           "Too many failed login attempts. Try again later.",
		"remaining_seconds": remainingSec,
	})
}

// authBrowserSessionCookies returns whether to use session-only cookies (env -> DB -> default).
func (h *AuthHandler) authBrowserSessionCookies(ctx context.Context) bool {
	if rc := h.resolvedFor(ctx); rc != nil {
		return rc.AuthBrowserSessionCookies
	}
	return h.cfg.AuthBrowserSessionCookies
}

// getJwtExpiresInSeconds returns JWT access token expiry in seconds (resolved from env -> DB -> default).
func (h *AuthHandler) getJwtExpiresInSeconds(ctx context.Context) int64 {
	s := h.cfg.JWTExpiresIn
	if rc := h.resolvedFor(ctx); rc != nil && rc.JwtExpiresIn != "" {
		s = rc.JwtExpiresIn
	}
	return config.JWTExpiresInSeconds(s)
}

// getTfaRememberMeExpiresIn returns TFA remember-me duration string (resolved from env -> DB -> default).
func (h *AuthHandler) getTfaRememberMeExpiresIn(ctx context.Context) string {
	if rc := h.resolvedFor(ctx); rc != nil && rc.TfaRememberMeExpiresIn != "" {
		return rc.TfaRememberMeExpiresIn
	}
	return h.cfg.TfaRememberMeExpiresIn
}

// getMaxTfaAttempts returns max TFA attempts before lockout (resolved from env -> DB -> default).
func (h *AuthHandler) getMaxTfaAttempts(ctx context.Context) int {
	if rc := h.resolvedFor(ctx); rc != nil && rc.MaxTfaAttempts > 0 {
		return rc.MaxTfaAttempts
	}
	return h.cfg.MaxTfaAttempts
}

func parseTfaRememberDuration(s string) time.Duration {
	s = strings.TrimSpace(strings.ToLower(s))
	if len(s) < 2 {
		return 30 * 24 * time.Hour
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 30 * 24 * time.Hour
	}
	switch s[len(s)-1] {
	case 'd':
		return time.Duration(n) * 24 * time.Hour
	case 'h':
		return time.Duration(n) * time.Hour
	case 'm':
		return time.Duration(n) * time.Minute
	default:
		return 30 * 24 * time.Hour
	}
}

// CompleteOidcLogin creates tokens, sets cookies (SameSite=Lax for IdP redirects), and redirects to success.
// Used by OIDC callback after successful authentication.
func (h *AuthHandler) CompleteOidcLogin(w http.ResponseWriter, r *http.Request, user *models.User, returnTo string) {
	if h.startOidcSession(w, r, user) != nil {
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	// Redirect to root (not /login) so the SPA auth bootstrap validates the fresh cookie
	// via /auth/profile and renders the dashboard directly. Going to /login would force the
	// Login page to mount first and flash before a second full reload. Relative redirect
	// avoids ERR_INVALID_REDIRECT from malformed CORS_ORIGIN.
	http.Redirect(w, r, loginRedirect(returnTo, "/?oidc=success"), http.StatusFound)
}

// startOidcSession creates the session and sets the auth cookies for an SSO sign-in.
func (h *AuthHandler) startOidcSession(w http.ResponseWriter, r *http.Request, user *models.User) error {
	_, err := h.startSSOSession(w, r, user, "oidc")
	return err
}

var ssoMethodLabels = map[string]string{"oidc": "OIDC", "portal": "the client portal"}

// startSSOSession creates the session, sets the auth cookies and returns the session id. It has logged the error it returns.
func (h *AuthHandler) startSSOSession(w http.ResponseWriter, r *http.Request, user *models.User, method string) (string, error) {
	expiresIn := h.getJwtExpiresInSeconds(r.Context())
	refreshExpSec := int64(7 * 24 * 3600)
	refreshToken, err := h.createRefreshToken(user.ID, user.Role, refreshExpSec)
	if err != nil {
		if h.log != nil {
			h.log.Error("sso token creation failed", "method", method, "user_id", user.ID, "error", err)
		}
		return "", err
	}
	signedIn, err := h.sessions.SignIn(r.Context(), user, h.newSession(r, refreshToken, refreshExpSec))
	if err != nil {
		h.logSessionRefused(r, method, user, err)
		return "", err
	}
	h.recordLastLogin(r, user)
	sessionID := signedIn.Session.ID
	accessToken, err := h.createAccessToken(user.ID, user.Role, sessionID, expiresIn)
	if err != nil {
		if h.log != nil {
			h.log.Error("sso token creation failed", "method", method, "user_id", user.ID, "error", err)
		}
		return "", err
	}
	setAuthCookiesWithRemember(w, r, accessToken, refreshToken, expiresIn, false, h.cfg.Env, true, h.authBrowserSessionCookies(r.Context()))

	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "user_login",
				Severity:      "informational",
				Title:         "User Login",
				Message:       "User " + user.Username + " logged in via " + ssoMethodLabels[method] + ".",
				ReferenceType: "user",
				ReferenceID:   user.ID,
				Metadata: map[string]interface{}{
					"user_id":    user.ID,
					"username":   user.Username,
					"role":       user.Role,
					"ip_address": h.clientIP(r),
					"user_agent": r.UserAgent(),
					"method":     method,
				},
			})
		}
	}

	return sessionID, nil
}

// CompleteDiscordLogin creates tokens, sets cookies, and redirects to /?discord=success.
// Used by Discord OAuth callback after successful authentication.
func (h *AuthHandler) CompleteDiscordLogin(w http.ResponseWriter, r *http.Request, user *models.User, returnTo string) {
	expiresIn := h.getJwtExpiresInSeconds(r.Context())
	refreshExpSec := int64(7 * 24 * 3600)
	refreshToken, err := h.createRefreshToken(user.ID, user.Role, refreshExpSec)
	if err != nil {
		if h.log != nil {
			h.log.Error("discord token creation failed", "user_id", user.ID, "error", err)
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	signedIn, err := h.sessions.SignIn(r.Context(), user, h.newSession(r, refreshToken, refreshExpSec))
	if err != nil {
		h.logSessionRefused(r, "discord", user, err)
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	h.recordLastLogin(r, user)
	accessToken, err := h.createAccessToken(user.ID, user.Role, signedIn.Session.ID, expiresIn)
	if err != nil {
		if h.log != nil {
			h.log.Error("discord token creation failed", "user_id", user.ID, "error", err)
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	setAuthCookiesWithRemember(w, r, accessToken, refreshToken, expiresIn, false, h.cfg.Env, true, h.authBrowserSessionCookies(r.Context()))

	// Emit user_login event for Discord login
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "user_login",
				Severity:      "informational",
				Title:         "User Login",
				Message:       "User " + user.Username + " logged in via Discord.",
				ReferenceType: "user",
				ReferenceID:   user.ID,
				Metadata: map[string]interface{}{
					"user_id":    user.ID,
					"username":   user.Username,
					"role":       user.Role,
					"ip_address": h.clientIP(r),
					"user_agent": r.UserAgent(),
					"method":     "discord",
				},
			})
		}
	}

	// Redirect to root (not /login) so the SPA auth bootstrap validates the fresh cookie
	// via /auth/profile and renders the dashboard directly. Relative redirect avoids
	// ERR_INVALID_REDIRECT from malformed CORS_ORIGIN.
	http.Redirect(w, r, loginRedirect(returnTo, "/?discord=success"), http.StatusFound)
}

// isSecureRequest returns true if the request is over HTTPS (TLS or X-Forwarded-Proto).
func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// clearAuthCookies removes auth cookies (matches Node backend).
// Secure must match the original cookie for the browser to clear it.
func clearAuthCookies(w http.ResponseWriter, r *http.Request) {
	secure := isSecureRequest(r)
	http.SetCookie(w, &http.Cookie{Name: "token", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
	http.SetCookie(w, &http.Cookie{Name: "refresh_token", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure})
}

// Refresh tokens are stored against the session row, never accepted as bearer.
const (
	tokenTypeAccess  = "access"
	tokenTypeRefresh = "refresh"
)

// sessionID is mandatory: the middleware gates its whole session-validity
// block on the claim being present, so a token without one is unrevocable.
func (h *AuthHandler) createAccessToken(userID, role, sessionID string, expSec int64) (string, error) {
	if sessionID == "" {
		return "", errors.New("refusing to mint a session-less access token")
	}
	return h.createToken(userID, role, expSec, sessionID, tokenTypeAccess)
}

func (h *AuthHandler) createRefreshToken(userID, role string, expSec int64) (string, error) {
	return h.createToken(userID, role, expSec, "", tokenTypeRefresh)
}

// recordLastLogin must follow the session: a refused sign-in is not a login. Losing a timestamp is not a reason to fail a valid one.
func (h *AuthHandler) recordLastLogin(r *http.Request, user *models.User) {
	if err := h.users.UpdateLastLogin(r.Context(), user.ID, time.Now()); err != nil && h.log != nil {
		h.log.Error("failed to record last login", "user_id", user.ID, "error", err)
	}
}

const signInChangedMessage = "Your sign-in details changed. Please sign in again"

// logSessionRefused logs why no session was made. A sign-in that was overtaken by a change is an ordinary refusal, not an error.
func (h *AuthHandler) logSessionRefused(r *http.Request, method string, user *models.User, err error) {
	if errors.Is(err, store.ErrSignInChanged) {
		h.logLoginFailure(r, "sign_in_changed", user.Username, user.ID, "method", method)
	} else if h.log != nil {
		h.log.Error("session creation failed", "method", method, "user_id", user.ID, "error", err)
	}
}

func (h *AuthHandler) newSession(r *http.Request, refreshToken string, seconds int64) store.NewSession {
	return store.NewSession{RefreshToken: refreshToken, IP: h.clientIP(r), UserAgent: r.UserAgent(), DeviceFingerprint: util.GenerateDeviceFingerprint(r),
		DeviceID: r.Header.Get("X-Device-ID"), ExpiresAt: time.Now().Add(time.Duration(seconds) * time.Second)}
}

// Used by first-run admin setup and signup, which log the new user straight in.
func (h *AuthHandler) issueSessionTokens(r *http.Request, u *models.User, expiresIn, refreshExpSec int64) (accessToken, refreshToken string, err error) {
	refreshToken, err = h.createRefreshToken(u.ID, u.Role, refreshExpSec)
	if err != nil {
		return "", "", err
	}
	signedIn, err := h.sessions.SignIn(r.Context(), u, h.newSession(r, refreshToken, refreshExpSec))
	if err != nil {
		return "", "", err
	}
	accessToken, err = h.createAccessToken(u.ID, u.Role, signedIn.Session.ID, expiresIn)
	if err != nil {
		return "", "", err
	}
	return accessToken, refreshToken, nil
}

// jti keeps refresh tokens unique; user_sessions.refresh_token is UNIQUE.
func (h *AuthHandler) createToken(userID, role string, expSec int64, sessionID, tokenType string) (string, error) {
	var jti [16]byte
	if _, err := rand.Read(jti[:]); err != nil {
		return "", err
	}
	claims := jwt.MapClaims{
		"sub":  userID,
		"role": role,
		"typ":  tokenType,
		"jti":  base64.RawURLEncoding.EncodeToString(jti[:]),
		"exp":  time.Now().Add(time.Duration(expSec) * time.Second).Unix(),
		"iat":  time.Now().Unix(),
	}
	if sessionID != "" {
		claims["sessionId"] = sessionID
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(h.cfg.JWTSecret))
}

// Profile handles GET /auth/profile.
func (h *AuthHandler) Profile(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth profile", err, "user_id", userID)
		return
	}
	if err != nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"user": h.buildUserResponse(r.Context(), user),
	})
}

// MeContext handles GET /me/context.
// Returns the authenticated user plus the current multi-context ("tenant") info,
// including the enabled modules list. The frontend uses this to feature-flag
// navigation items, settings panels, and buttons so that disabled features are
// hidden rather than clicking through to a 403.
//
// Response shape:
//
//	{
//	  "user":   { ...buildUserResponse... },
//	  "tenant": {
//	    "modules":  "core,patching,..."  |  "*"  (string; "*" means all modules),
//	    "host":     "customer.patchmon.cloud" | "" (empty in single-context mode),
//	    "slug":     "customer" | "" (empty in single-context mode),
//	    "multi_context": true|false
//	  }
//	}
//
// In single-context (self-hosted) mode, "modules" is "*" so every feature is allowed.
func (h *AuthHandler) MeContext(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth profile", err, "user_id", userID)
		return
	}
	if err != nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}

	// Resolve the multi-context entry (if any). Nil entry = single-context mode.
	entry := hostctx.EntryFromContext(r.Context())
	tenant := map[string]interface{}{
		"multi_context": entry != nil,
		"host":          "",
		"slug":          "",
		"modules":       "*", // default: single-context mode allows everything
	}
	if entry != nil {
		tenant["host"] = entry.Host
		tenant["slug"] = entry.Slug
		if entry.Modules != nil {
			mods := strings.TrimSpace(*entry.Modules)
			if mods == "" {
				mods = "*"
			}
			tenant["modules"] = mods
		}
	}

	// Surface the role permission flags that the frontend needs to feature-flag
	// nav items and buttons. Currently only can_manage_billing is exposed this way;
	// the broader permissions list is available at /permissions/user-permissions.
	// Keeping this a small, fixed set avoids accidentally leaking sensitive flags.
	resp := map[string]interface{}{
		"user":   h.buildUserResponse(r.Context(), user),
		"tenant": tenant,
	}
	if h.permissions != nil {
		canManageBilling := false
		if p, err := h.permissions.GetByRole(r.Context(), user.Role); err == nil && p != nil {
			canManageBilling = p.CanManageBilling
		} else if user.Role == "admin" || user.Role == "superadmin" {
			// Built-in admin roles default to full access even if the row is missing.
			canManageBilling = true
		}
		resp["permissions"] = map[string]bool{
			"can_manage_billing": canManageBilling,
		}
	}
	// Surface admin_mode so the frontend can double-gate the Billing nav item
	// alongside the can_manage_billing permission flag.
	resp["admin_mode"] = h.cfg != nil && h.cfg.AdminMode

	JSON(w, http.StatusOK, resp)
}

// UpdateProfile handles PUT /auth/profile (update own profile: username, email, first_name, last_name).
func (h *AuthHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil || user == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	// OIDC users cannot modify profile fields managed by IdP
	if user.OidcSub != nil || user.OidcProvider != nil {
		Error(w, http.StatusForbidden, "Profile information is managed by your OIDC provider and cannot be modified here")
		return
	}
	var req map[string]interface{}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	extractStr := func(keys ...string) *string {
		for _, k := range keys {
			if v, ok := req[k]; ok && v != nil {
				if s, ok := v.(string); ok {
					t := strings.TrimSpace(s)
					return &t
				}
			}
		}
		return nil
	}
	// For first_name/last_name: key present with empty string means clear
	extractName := func(keys ...string) *string {
		for _, k := range keys {
			if _, has := req[k]; has {
				if v, ok := req[k].(string); ok {
					t := strings.TrimSpace(v)
					if t == "" {
						return nil // explicit clear
					}
					return &t
				}
				return nil // null
			}
		}
		return nil
	}
	ch := store.ProfileChanges{Username: extractStr("username"), Email: extractStr("email")}
	if ch.Username != nil && len(*ch.Username) < 3 {
		Error(w, http.StatusBadRequest, "Username must be at least 3 characters")
		return
	}
	if ch.Username != nil && !sameUsername(*ch.Username, user.Username) && usernameHasAt(*ch.Username) {
		Error(w, http.StatusBadRequest, usernameAtMessage)
		return
	}
	if ch.Email != nil {
		lower := strings.ToLower(*ch.Email)
		if lower == "" {
			Error(w, http.StatusBadRequest, "Valid email is required")
			return
		}
		if emailChangeInvalid(lower, user.Email) {
			Error(w, http.StatusBadRequest, emailInvalidMessage)
			return
		}
		ch.Email = &lower
	}
	_, hasFirst := req["first_name"]
	_, hasFirstCamel := req["firstName"]
	if hasFirst || hasFirstCamel {
		ch.SetFirstName, ch.FirstName = true, extractName("first_name", "firstName")
	}
	_, hasLast := req["last_name"]
	_, hasLastCamel := req["lastName"]
	if hasLast || hasLastCamel {
		ch.SetLastName, ch.LastName = true, extractName("last_name", "lastName")
	}
	checkUsername, checkEmail := user.Username, user.Email
	if ch.Username != nil {
		checkUsername = *ch.Username
	}
	if ch.Email != nil {
		checkEmail = *ch.Email
	}
	exists, _ := h.users.ExistsByUsernameOrEmail(r.Context(), checkUsername, checkEmail, userID)
	if exists {
		Error(w, http.StatusConflict, "Username or email already exists")
		return
	}
	if err := h.users.UpdateProfile(r.Context(), userID, ch); err != nil {
		if errors.Is(err, store.ErrProfileManagedByOidc) {
			Error(w, http.StatusForbidden, "Profile information is managed by your OIDC provider and cannot be modified here")
			return
		}
		if errors.Is(err, store.ErrUserNotFound) {
			Error(w, http.StatusNotFound, "User not found")
			return
		}
		if errors.Is(err, store.ErrUsernameOrEmailTaken) {
			Error(w, http.StatusConflict, "Username or email already exists")
			return
		}
		if errors.Is(err, store.ErrLastWayIn) {
			Error(w, http.StatusConflict, msgKeepWayIn)
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to update profile")
		return
	}
	updated, _ := h.users.GetByID(r.Context(), userID)
	if updated == nil {
		updated = user
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Profile updated successfully",
		"user":    h.buildUserResponse(r.Context(), updated),
	})
}

// newsletterDisplayName builds the name passed to Listmonk: trimmed
// "first last" if either is set, otherwise the local-part of the email.
func newsletterDisplayName(u *models.User) string {
	first := ""
	last := ""
	if u.FirstName != nil {
		first = strings.TrimSpace(*u.FirstName)
	}
	if u.LastName != nil {
		last = strings.TrimSpace(*u.LastName)
	}
	combined := strings.TrimSpace(first + " " + last)
	if combined != "" {
		return combined
	}
	if at := strings.IndexByte(u.Email, '@'); at > 0 {
		return u.Email[:at]
	}
	return u.Email
}

// SubscribeNewsletter handles POST /auth/subscribe-newsletter.
// Subscribes the authenticated user to the marketing newsletter via the public
// Listmonk list, then stamps the local newsletter_subscribed flag on success.
func (h *AuthHandler) SubscribeNewsletter(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil || user == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}

	name := newsletterDisplayName(user)
	if err := SubscribeToList(r.Context(), name, user.Email); err != nil {
		if h.log != nil {
			h.log.Error("newsletter subscribe failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusBadGateway, "Failed to subscribe to newsletter")
		return
	}

	if err := h.users.SetNewsletterSubscribed(r.Context(), userID); err != nil {
		if h.log != nil {
			h.log.Error("newsletter flag update failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to record newsletter subscription")
		return
	}

	updated, err := h.users.GetByID(r.Context(), userID)
	if err != nil || updated == nil {
		updated = user
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"user": h.buildUserResponse(r.Context(), updated),
	})
}

// ChangePassword handles PUT /auth/change-password.
func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		Token           string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.CurrentPassword = strings.TrimSpace(req.CurrentPassword)
	req.NewPassword = strings.TrimSpace(req.NewPassword)
	if err := ValidatePasswordPolicy(h.resolvedFor(r.Context()), req.NewPassword); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	user, err := h.users.GetByID(r.Context(), userID)
	if err != nil || user == nil {
		Error(w, http.StatusNotFound, "User not found")
		return
	}
	if user.PasswordHash == nil {
		if hasOtherSignIn(user) {
			Error(w, http.StatusBadRequest, "Cannot change password for accounts that sign in with SSO or Discord")
			return
		}
		h.setFirstPassword(w, r, user, req.NewPassword, req.Token)
		return
	}
	if req.CurrentPassword == "" {
		Error(w, http.StatusBadRequest, "Current password is required")
		return
	}
	hash := strings.TrimSpace(*user.PasswordHash)
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.CurrentPassword)); err != nil {
		Error(w, http.StatusUnauthorized, "Current password is incorrect")
		return
	}
	if req.NewPassword == req.CurrentPassword {
		Error(w, http.StatusBadRequest, "New password must be different from the current password")
		return
	}
	if user.PasswordChangeRequired && user.PreviousPasswordHash != nil &&
		bcrypt.CompareHashAndPassword([]byte(strings.TrimSpace(*user.PreviousPasswordHash)), []byte(req.NewPassword)) == nil {
		Error(w, http.StatusBadRequest, "Choose a password you haven't used before")
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}
	currentSessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	revoke := store.AccessRevocation{Sessions: true, KeepSessionID: currentSessionID, TrustedDevices: true, MCP: mcpRevocation(r, "password_changed")}
	err = h.users.ChangeOwnPasswordRevoking(r.Context(), userID, currentSessionID, *user.PasswordHash, string(newHash), revoke)
	if errors.Is(err, store.ErrSessionEnded) {
		Error(w, http.StatusUnauthorized, "Session expired")
		return
	}
	if errors.Is(err, store.ErrPasswordChanged) {
		Error(w, http.StatusConflict, "Your password was changed in the meantime. Try again with the current one")
		return
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("change password failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to change password")
		return
	}
	h.terminals.CloseOtherSessions(r.Context(), userID, currentSessionID, TerminalCloseSessionEnded)
	clearDeviceTrustCookie(w, r)
	JSON(w, http.StatusOK, map[string]string{"message": "Password changed successfully"})
}

// setFirstPassword needs a session-bound access token that signed in recently: a stolen session must not add a lasting credential.
func (h *AuthHandler) setFirstPassword(w http.ResponseWriter, r *http.Request, user *models.User, newPassword, token string) {
	ctx := r.Context()
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	if sessionID == "" {
		Error(w, http.StatusForbidden, "Setting a first password needs a signed-in session")
		return
	}
	iat, _ := ctx.Value(middleware.TokenIssuedAtKey).(int64)
	issuedAt := time.Unix(iat, 0)
	if !h.writeFirstPasswordSessionError(w, user.ID, h.sessions.SessionReauthState(ctx, sessionID, user.ID, issuedAt)) {
		return
	}
	if user.TfaEnabled {
		token = strings.TrimSpace(token)
		if token == "" {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Enter the code from your authenticator app", "code": "tfa_required"})
			return
		}
		if h.tfaLockout != nil {
			if locked, _ := h.tfaLockout.IsTFALocked(ctx, user.ID); locked {
				Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
				return
			}
		}
		verified, err := verifyTfaCode(ctx, h.users, h.tfaReplay, user, token)
		if err != nil {
			Error(w, http.StatusInternalServerError, "Two-factor verification unavailable")
			return
		}
		if !verified {
			if h.tfaLockout != nil {
				if _, locked := h.tfaLockout.RecordFailedAttempt(ctx, user.ID); locked {
					Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
					return
				}
			}
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid verification code", "code": "invalid_tfa_code"})
			return
		}
		if h.tfaLockout != nil {
			h.tfaLockout.ClearFailedAttempts(ctx, user.ID)
		}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to hash password")
		return
	}
	audit := newAuditEntry(r, auditEventFirstPasswordSet, user.ID, user.ID, true, nil)
	revoke := store.AccessRevocation{Sessions: true, KeepSessionID: sessionID, TrustedDevices: true, MCP: mcpRevocation(r, "password_set")}
	err = h.users.SetFirstPasswordRevoking(ctx, user.ID, sessionID, issuedAt, string(hash), revoke, audit)
	if errors.Is(err, store.ErrPasswordAlreadySet) {
		Error(w, http.StatusConflict, "This account already has a password or signs in with SSO. Reload the page.")
		return
	}
	if !h.writeFirstPasswordSessionError(w, user.ID, err) {
		return
	}
	h.terminals.CloseOtherSessions(ctx, user.ID, sessionID, TerminalCloseSessionEnded)
	clearDeviceTrustCookie(w, r)
	if h.log != nil {
		h.log.Info("first password set", "user_id", user.ID)
	}
	JSON(w, http.StatusOK, map[string]string{"message": "Password set"})
}

func (h *AuthHandler) writeFirstPasswordSessionError(w http.ResponseWriter, userID string, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, store.ErrSessionEnded):
		Error(w, http.StatusUnauthorized, "Session expired")
	case errors.Is(err, store.ErrReauthRequired):
		JSON(w, http.StatusForbidden, map[string]string{"error": "Sign in again to set a password", "code": "reauth_required"})
	default:
		if h.log != nil {
			h.log.Error("set first password failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to set password")
	}
	return false
}

const auditEventFirstPasswordSet = "user_password_set"

// Logout handles POST /auth/logout.
// Revokes the current session server-side and clears auth cookies on the client.
// The patchmon_device_trust cookie is intentionally preserved — "remember this device"
// must survive logout (that is the whole point of the feature). Trust is killed only
// by explicit revocation, password change, TFA disable, or natural expiry.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	sessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path, "user_id", userID, "session_id", sessionID)
	}
	if sessionID == "" {
		userID, sessionID = h.sessionFromRefreshCookie(r)
	}
	if sessionID != "" && userID != "" && h.sessions != nil {
		if err := h.sessions.RevokeByID(r.Context(), sessionID, userID); err != nil && h.log != nil {
			h.log.Error("logout revoke session failed", "user_id", userID, "session_id", sessionID, "error", err)
		}
		h.terminals.CloseSession(r.Context(), userID, sessionID, TerminalCloseSessionEnded)
	}
	clearAuthCookies(w, r)
	JSON(w, http.StatusOK, map[string]string{"message": "Logged out"})
}

func (h *AuthHandler) sessionFromRefreshCookie(r *http.Request) (userID, sessionID string) {
	if h.sessions == nil || h.cfg == nil {
		return "", ""
	}
	c, err := r.Cookie("refresh_token")
	if err != nil || c.Value == "" {
		return "", ""
	}
	claims := jwt.MapClaims{}
	t, err := jwt.ParseWithClaims(c.Value, &claims, func(_ *jwt.Token) (interface{}, error) {
		return []byte(h.cfg.JWTSecret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !t.Valid {
		return "", ""
	}
	if typ, _ := claims["typ"].(string); typ != tokenTypeRefresh {
		return "", ""
	}
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return "", ""
	}
	sess, err := h.sessions.GetByRefreshToken(r.Context(), c.Value)
	if authfail.Outage(err) && !errors.Is(err, context.Canceled) && h.log != nil {
		h.log.Error("logout session lookup failed, session not revoked", "user_id", sub, "error", err)
	}
	if err != nil || sess == nil || sess.UserID != sub {
		return "", ""
	}
	return sess.UserID, sess.ID
}

// Heartbeat handles POST /auth/heartbeat. It exists purely so the UI has
// something cheap to call that carries X-User-Activity: the auth middleware does
// the session lookup, the inactivity check and the last_activity write, so this
// body has nothing left to do. Pages differ in what they poll, and some poll
// nothing at all, so without a dedicated beat a user reading a screen would be
// logged out mid-read on those pages.
func (h *AuthHandler) Heartbeat(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// Refresh handles POST /auth/refresh. It swaps the refresh_token cookie for a
// fresh access token on the same session.
//
// Without this the access token's lifetime was the real session length: it is
// absolute from login, no amount of use extended it, and any
// SESSION_INACTIVITY_TIMEOUT_MINUTES longer than JWT_EXPIRES_IN was unreachable.
//
// The refresh token is deliberately not rotated. It is bound to the session row,
// which several tabs share, and rotating it would make whichever tab lost the
// race log the user out.
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	deny := func(msg string) {
		clearAuthCookies(w, r)
		Error(w, http.StatusUnauthorized, msg)
	}

	c, err := r.Cookie("refresh_token")
	if err != nil || c.Value == "" {
		deny("Missing refresh token")
		return
	}

	claims := jwt.MapClaims{}
	t, err := jwt.ParseWithClaims(c.Value, &claims, func(_ *jwt.Token) (interface{}, error) {
		return []byte(h.cfg.JWTSecret), nil
	}, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !t.Valid {
		deny("Invalid refresh token")
		return
	}
	// An access token presented here would otherwise be accepted as a refresh
	// token, letting a leaked one outlive its own expiry.
	if typ, _ := claims["typ"].(string); typ != tokenTypeRefresh {
		deny("Invalid refresh token")
		return
	}
	userID, _ := claims["sub"].(string)
	if userID == "" {
		deny("Invalid refresh token")
		return
	}

	// GetByRefreshToken already filters on is_revoked and expires_at, so a logged
	// out or reaped session cannot be refreshed.
	sess, err := h.sessions.GetByRefreshToken(r.Context(), c.Value)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth refresh: session", err, "user_id", userID)
		return
	}
	if err != nil || sess == nil || sess.UserID != userID {
		deny("Session expired")
		return
	}

	// Same rule the middleware applies, for the same reason: a refresh is not user
	// activity, so it must not resurrect a session that has already gone idle.
	rc := h.resolvedFor(r.Context())
	if rc != nil && rc.SessionInactivityTimeoutMin > 0 &&
		time.Since(sess.LastActivity) > time.Duration(rc.SessionInactivityTimeoutMin)*time.Minute {
		if err := h.sessions.RevokeByID(r.Context(), sess.ID, sess.UserID); err != nil && h.log != nil {
			h.log.Error("refresh: failed to revoke inactive session", "session_id", sess.ID, "error", err)
		}
		deny("Session expired due to inactivity")
		return
	}

	user, err := h.users.GetByID(r.Context(), userID)
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth refresh: user", err, "user_id", userID)
		return
	}
	if err != nil || user == nil || !user.IsActive {
		deny("Session expired")
		return
	}

	expiresIn := h.getJwtExpiresInSeconds(r.Context())
	// Role comes from the database, not the refresh token, so a demotion takes
	// effect on the next refresh rather than at the end of the refresh window.
	accessToken, err := h.createAccessToken(user.ID, user.Role, sess.ID, expiresIn)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to refresh session")
		return
	}

	setAccessCookie(w, r, accessToken, expiresIn, h.cfg.Env, false, h.authBrowserSessionCookies(r.Context()))
	JSON(w, http.StatusOK, map[string]interface{}{
		"expires_at": time.Now().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339),
	})
}

// parseUserAgent extracts browser, OS, and device from user agent string.
func parseUserAgent(ua string) map[string]string {
	out := map[string]string{"browser": "Unknown", "os": "Unknown", "device": "Desktop"}
	if ua == "" {
		return out
	}
	lower := strings.ToLower(ua)
	if strings.Contains(lower, "chrome") && !strings.Contains(lower, "edg") {
		out["browser"] = "Chrome"
	} else if strings.Contains(lower, "firefox") {
		out["browser"] = "Firefox"
	} else if strings.Contains(lower, "safari") && !strings.Contains(lower, "chrome") {
		out["browser"] = "Safari"
	} else if strings.Contains(lower, "edg") {
		out["browser"] = "Edge"
	} else if strings.Contains(lower, "opera") {
		out["browser"] = "Opera"
	}
	if strings.Contains(lower, "windows") {
		out["os"] = "Windows"
	} else if strings.Contains(lower, "macintosh") || strings.Contains(lower, "mac os") {
		out["os"] = "macOS"
	} else if strings.Contains(lower, "linux") {
		out["os"] = "Linux"
	} else if strings.Contains(lower, "android") {
		out["os"] = "Android"
	} else if strings.Contains(lower, "iphone") || strings.Contains(lower, "ipad") {
		out["os"] = "iOS"
	}
	if strings.Contains(lower, "mobile") {
		out["device"] = "Mobile"
	} else if strings.Contains(lower, "tablet") || strings.Contains(lower, "ipad") {
		out["device"] = "Tablet"
	}
	return out
}

// getLocationFromIP returns basic location info (simplified; for local/private IPs returns "Local").
func getLocationFromIP(ip string) map[string]string {
	out := map[string]string{"country": "Unknown", "city": "Unknown"}
	if ip == "" {
		return out
	}
	if ip == "127.0.0.1" || ip == "::1" || strings.HasPrefix(ip, "192.168.") || strings.HasPrefix(ip, "10.") {
		out["country"] = "Local"
		out["city"] = "Local Network"
	}
	return out
}

// GetSessions handles GET /auth/sessions.
func (h *AuthHandler) GetSessions(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	sessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	sessions, err := h.sessions.ListByUserID(r.Context(), userID)
	if err != nil {
		if h.log != nil {
			h.log.Error("get sessions failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to fetch sessions")
		return
	}
	enhanced := make([]map[string]interface{}, 0, len(sessions))
	for _, s := range sessions {
		ua := ""
		if s.UserAgent != nil {
			ua = *s.UserAgent
		}
		ip := ""
		if s.IPAddress != nil {
			ip = *s.IPAddress
		}
		enhanced = append(enhanced, map[string]interface{}{
			"id":                 s.ID,
			"ip_address":         ip,
			"user_agent":         ua,
			"device_fingerprint": s.DeviceFingerprint,
			"last_activity":      s.LastActivity.Format(time.RFC3339),
			"created_at":         s.CreatedAt.Format(time.RFC3339),
			"expires_at":         s.ExpiresAt.Format(time.RFC3339),
			"tfa_remember_me":    s.TfaRememberMe,
			"tfa_bypass_until":   tfaBypassUntilToStr(s.TfaBypassUntil),
			"login_count":        s.LoginCount,
			"last_login_ip":      s.LastLoginIP,
			"is_current_session": s.ID == sessionID,
			"device_info":        parseUserAgent(ua),
			"location_info":      getLocationFromIP(ip),
		})
	}
	JSON(w, http.StatusOK, map[string]interface{}{"sessions": enhanced})
}

func tfaBypassUntilToStr(t *time.Time) interface{} {
	if t == nil {
		return nil
	}
	return t.Format(time.RFC3339)
}

// RevokeSession handles DELETE /auth/sessions/{sessionId}.
func (h *AuthHandler) RevokeSession(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	currentSessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	sessionIDParam := chi.URLParam(r, "sessionId")
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	if sessionIDParam == "" {
		Error(w, http.StatusBadRequest, "Session ID required")
		return
	}
	if sessionIDParam == currentSessionID {
		Error(w, http.StatusBadRequest, "Cannot revoke current session")
		return
	}
	if err := h.sessions.RevokeByID(r.Context(), sessionIDParam, userID); err != nil {
		Error(w, http.StatusNotFound, "Session not found")
		return
	}
	h.terminals.CloseSession(r.Context(), userID, sessionIDParam, TerminalCloseSessionEnded)
	JSON(w, http.StatusOK, map[string]string{"message": "Session revoked successfully"})
}

// RevokeAllSessions handles DELETE /auth/sessions (revoke all except current).
func (h *AuthHandler) RevokeAllSessions(w http.ResponseWriter, r *http.Request) {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	currentSessionID, _ := r.Context().Value(middleware.SessionIDKey).(string)
	if userID == "" {
		Error(w, http.StatusUnauthorized, "Unauthorized")
		return
	}
	revoke := store.AccessRevocation{Sessions: true, KeepSessionID: currentSessionID, MCP: mcpRevocation(r, "sessions_revoked")}
	if err := h.users.RevokeAccess(r.Context(), userID, revoke); err != nil {
		if h.log != nil {
			h.log.Error("revoke all sessions failed", "user_id", userID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to revoke sessions")
		return
	}
	h.terminals.CloseOtherSessions(r.Context(), userID, currentSessionID, TerminalCloseSessionEnded)
	JSON(w, http.StatusOK, map[string]string{"message": "All other sessions revoked successfully"})
}

// SignupEnabled handles GET /auth/signup-enabled.
func (h *AuthHandler) SignupEnabled(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	s, err := h.settings.GetFirst(r.Context())
	if err != nil {
		JSON(w, http.StatusOK, map[string]bool{"signupEnabled": false})
		return
	}
	JSON(w, http.StatusOK, map[string]bool{"signupEnabled": s.SignupEnabled})
}

const (
	auditEventFirstUserCreated = "first_user_created"
	setupCompletedMessage      = "Admin users already exist. This endpoint is only for first-time setup."
)

func (h *AuthHandler) emitFirstUserCreated(ctx context.Context, u *models.User, method string) {
	if (h.notify == nil && h.emitEvent == nil) || h.db == nil {
		return
	}
	d := h.db.DB(ctx)
	if d == nil {
		return
	}
	ev := notifications.Event{
		Type:          "user_created",
		Severity:      "warning",
		Title:         "First Superadmin Created",
		Message:       "User " + u.Username + " was created as the install's first superadmin.",
		ReferenceType: "user",
		ReferenceID:   u.ID,
		Metadata: map[string]interface{}{
			"user_id":  u.ID,
			"username": u.Username,
			"role":     u.Role,
			"method":   method,
		},
	}
	if h.emitEvent != nil {
		h.emitEvent(ctx, d, hostctx.TenantHostKey(ctx), ev)
		return
	}
	h.notify.EmitEvent(ctx, d, hostctx.TenantHostKey(ctx), ev)
}

// SetupAdmin handles POST /auth/setup-admin (first-time admin creation).
func (h *AuthHandler) SetupAdmin(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	if e := portalHandoffEntry(r.Context(), h.cfg); e != nil {
		if h.log != nil {
			h.log.Warn("setup-admin refused: the first administrator comes through the client portal", "host", e.Host, "ip", h.clientIP(r))
		}
		Error(w, http.StatusForbidden, portalMsgSetupOnly)
		return
	}
	var req struct {
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Username  string `json:"username"`
		Email     string `json:"email"`
		Password  string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Password = strings.TrimSpace(req.Password)
	if req.FirstName == "" || req.LastName == "" || req.Username == "" || req.Email == "" || req.Password == "" {
		Error(w, http.StatusBadRequest, "All fields are required")
		return
	}
	if usernameHasAt(req.Username) {
		Error(w, http.StatusBadRequest, usernameAtMessage)
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if !validEmail(req.Email) {
		Error(w, http.StatusBadRequest, emailInvalidMessage)
		return
	}
	if err := ValidatePasswordPolicy(h.resolvedFor(r.Context()), req.Password); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}

	if done, err := h.users.SetupCompleted(r.Context()); err != nil || done {
		Error(w, http.StatusBadRequest, setupCompletedMessage)
		return
	}

	exists, _ := h.users.ExistsByUsernameOrEmail(r.Context(), req.Username, req.Email, "")
	if exists {
		Error(w, http.StatusBadRequest, "Username or email already exists")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create admin")
		return
	}
	hashStr := string(hash)

	u := &models.User{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: &hashStr,
		Role:         "superadmin",
		IsActive:     true,
		FirstName:    &req.FirstName,
		LastName:     &req.LastName,
	}
	audit := newAuditEntry(r, auditEventFirstUserCreated, "", "", true, map[string]any{"method": "setup_admin", "username": u.Username, "email": u.Email})
	if err := h.users.CreateFirstAdmin(r.Context(), u, audit); err != nil {
		if errors.Is(err, store.ErrSetupCompleted) {
			Error(w, http.StatusBadRequest, setupCompletedMessage)
			return
		}
		if store.IsUserIdentityConflict(err) {
			Error(w, http.StatusBadRequest, "Username or email already exists")
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to create admin")
		return
	}
	if h.log != nil {
		h.log.Info("first-run setup created superadmin", "user_id", u.ID, "username", u.Username, "ip", h.clientIP(r))
	}
	h.emitFirstUserCreated(r.Context(), u, "setup_admin")
	AutoSubscribeIfHosted(r.Context(), h.cfg != nil && h.cfg.AdminMode, h.users, h.log, u)

	expiresIn := h.getJwtExpiresInSeconds(r.Context())
	accessToken, refreshToken, err := h.issueSessionTokens(r, u, expiresIn, 7*24*3600)
	if err != nil {
		if h.log != nil {
			h.log.Error("admin setup session creation failed", "user_id", u.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to create session")
		return
	}
	expiresAt := time.Now().Add(time.Duration(expiresIn) * time.Second).Format(time.RFC3339)

	setAuthCookiesWithRemember(w, r, accessToken, refreshToken, expiresIn, false, h.cfg.Env, false, h.authBrowserSessionCookies(r.Context()))

	JSON(w, http.StatusCreated, map[string]interface{}{
		"message":       "Admin user created successfully",
		"token":         accessToken,
		"refresh_token": refreshToken,
		"expires_at":    expiresAt,
		"user":          h.buildUserResponse(r.Context(), u),
	})
}

// Signup handles POST /auth/signup (public, when signup enabled).
func (h *AuthHandler) Signup(w http.ResponseWriter, r *http.Request) {
	if h.log != nil {
		h.log.Debug("auth request", "method", r.Method, "path", r.URL.Path)
	}
	if off, fallback := h.localAuthDecision(r.Context()); off || fallback != "" {
		Error(w, http.StatusForbidden, "Local authentication is disabled. Please use SSO.")
		return
	}
	s, err := h.settings.GetFirst(r.Context())
	if authfail.Outage(err) {
		authfail.WriteUnavailable(w, "auth signup: settings", err)
		return
	}
	if err != nil || s == nil || !s.SignupEnabled {
		Error(w, http.StatusForbidden, "User signup is currently disabled")
		return
	}

	var req struct {
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Username  string `json:"username"`
		Email     string `json:"email"`
		Password  string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	req.Password = strings.TrimSpace(req.Password)
	if req.FirstName == "" || req.LastName == "" || req.Username == "" || req.Email == "" || req.Password == "" {
		Error(w, http.StatusBadRequest, "All fields are required")
		return
	}
	if len(req.Username) < 3 {
		Error(w, http.StatusBadRequest, "Username must be at least 3 characters")
		return
	}
	if usernameHasAt(req.Username) {
		Error(w, http.StatusBadRequest, usernameAtMessage)
		return
	}
	req.Email = strings.TrimSpace(req.Email)
	if !validEmail(req.Email) {
		Error(w, http.StatusBadRequest, emailInvalidMessage)
		return
	}
	if err := ValidatePasswordPolicy(h.resolvedFor(r.Context()), req.Password); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}

	exists, _ := h.users.ExistsByUsernameOrEmail(r.Context(), req.Username, req.Email, "")
	if exists {
		Error(w, http.StatusConflict, "Username or email already exists")
		return
	}

	role := s.DefaultUserRole
	if role == "" && h.resolved != nil {
		role = h.resolvedFor(r.Context()).DefaultUserRole
	}
	if role == "" {
		role = "user"
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), 12)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create account")
		return
	}
	hashStr := string(hash)

	u := &models.User{
		Username:     req.Username,
		Email:        req.Email,
		PasswordHash: &hashStr,
		Role:         role,
		IsActive:     true,
		FirstName:    &req.FirstName,
		LastName:     &req.LastName,
	}
	if err := h.users.Create(r.Context(), u); err != nil {
		if store.IsUserIdentityConflict(err) {
			Error(w, http.StatusConflict, "Username or email already exists")
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to create account")
		return
	}
	AutoSubscribeIfHosted(r.Context(), h.cfg != nil && h.cfg.AdminMode, h.users, h.log, u)

	accessToken, _, err := h.issueSessionTokens(r, u, h.getJwtExpiresInSeconds(r.Context()), 7*24*3600)
	if err != nil {
		if h.log != nil {
			h.log.Error("signup session creation failed", "user_id", u.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Failed to create session")
		return
	}

	JSON(w, http.StatusCreated, map[string]interface{}{
		"message": "Account created successfully",
		"token":   accessToken,
		"user":    h.buildUserResponse(r.Context(), u),
	})
}

func userToResponse(u *models.User, acceptedVersions []string) map[string]interface{} {
	uiPrefs := parseUIPreferences(u.UIPreferences)
	res := map[string]interface{}{
		"id": u.ID, "username": u.Username, "email": u.Email, "role": u.Role,
		"is_active": u.IsActive, "theme_preference": strVal(u.ThemePreference, "dark"),
		"color_theme":              strVal(u.ColorTheme, "cyber_blue"),
		"ui_style":                 uiStyleFrom(uiPrefs),
		"reduce_motion":            reduceMotionFrom(uiPrefs),
		"updated_at":               u.UpdatedAt,
		"has_password":             u.PasswordHash != nil && *u.PasswordHash != "",
		"can_set_first_password":   canSetFirstPassword(u),
		"tfa_enrolment_required":   u.TfaEnrolmentPending(),
		"password_change_required": u.PasswordChangePending(),
	}
	if u.FirstName != nil {
		res["first_name"] = *u.FirstName
	}
	if u.LastName != nil {
		res["last_name"] = *u.LastName
	}
	if u.LastLogin != nil {
		res["last_login"] = u.LastLogin.Format(time.RFC3339)
	}
	if u.AvatarURL != nil {
		res["avatar_url"] = *u.AvatarURL
	}
	if u.OidcSub != nil {
		res["oidc_sub"] = *u.OidcSub
	}
	if u.OidcProvider != nil {
		res["oidc_provider"] = *u.OidcProvider
	}
	if u.DiscordID != nil {
		res["discord_id"] = *u.DiscordID
	}
	if u.DiscordUsername != nil {
		res["discord_username"] = *u.DiscordUsername
	}
	res["newsletter_subscribed"] = u.NewsletterSubscribed
	if u.NewsletterSubscribedAt != nil {
		res["newsletter_subscribed_at"] = u.NewsletterSubscribedAt.Format(time.RFC3339)
	}
	if acceptedVersions != nil {
		res["accepted_release_notes_versions"] = acceptedVersions
	}
	return res
}

func strVal(s *string, def string) string {
	if s != nil && *s != "" {
		return *s
	}
	return def
}

// buildUserResponse returns the signed-in user's own map for API responses, including accepted_release_notes_versions.
func (h *AuthHandler) buildUserResponse(ctx context.Context, u *models.User) map[string]interface{} {
	var accepted []string
	if h.releaseNotesAcceptance != nil {
		accepted, _ = h.releaseNotesAcceptance.GetAcceptedVersions(ctx, u.ID)
	}
	res := userToResponse(u, accepted)
	res["show_backup_password_reminder"] = h.showBackupPasswordReminder(ctx, u)
	return res
}
