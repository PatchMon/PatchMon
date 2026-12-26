package handler

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	portalStateCookie = "pm_portal_state"
	portalCookiePath  = "/api/v1/auth/portal"
	portalStateTTL    = 20 * time.Minute
	portalBodyLimit   = 16 << 10
	portalButtonText  = "Continue with your PatchMon account"
	portalSuccessPath = "/?portal=success"

	auditEventPortalLogin          = "portal_login"
	auditEventPortalLoginRefused   = "portal_login_refused"
	auditEventPortalTfaRequired    = "portal_login_tfa_required"
	auditEventPortalLinked         = "portal_link_created"
	auditEventPortalLinkPending    = "portal_link_pending"
	auditEventPortalLinkConfirmed  = "portal_link_confirmed"
	auditEventPortalLinkRefused    = "portal_link_refused"
	auditEventPortalSettingChanged = "portal_signin_setting_changed"

	portalBlockTurnedOff = "turned_off"
	portalBlockLocalAuth = "local_auth_disabled"

	portalMsgFailed      = "Sign-in through the client portal failed. Start again from the sign-in page."
	portalMsgExpired     = "This sign-in has expired. Start again from the sign-in page."
	portalMsgUnavailable = "Sign-in through the client portal is temporarily unavailable."
	portalMsgNoAccount   = "Unable to sign in with this account. Ask an administrator of this PatchMon instance to add you."
	msgKeepWayIn         = "This change would leave no active superadmin who can sign in with a PatchMon password, through the client portal or with SSO. Give another superadmin a way in first."
	portalMsgLastWayIn   = "Sign-in through the client portal cannot be turned off while no active superadmin could sign in another way. Connect a superadmin to SSO first, or set a PatchMon password for one if local authentication is not disabled."
	portalMsgSetupOnly   = "This PatchMon instance is set up through the client portal. Use \"" + portalButtonText + "\" on the sign-in page."
)

var portalBlockMessages = map[string]string{
	portalBlockTurnedOff: "Sign-in through the client portal is turned off for this PatchMon instance.",
	portalBlockLocalAuth: "This PatchMon instance only allows sign-in through its own SSO provider.",
}

// portalHandoffEntry returns the request's registry entry when the portal hand-off applies to it, else nil.
func portalHandoffEntry(ctx context.Context, cfg *config.Config) *hostctx.Entry {
	if cfg == nil || !cfg.PortalHandoffConfigured() {
		return nil
	}
	e := hostctx.EntryFromContext(ctx)
	if e == nil || e.Slug == "" || e.Host == "" {
		return nil
	}
	return e
}

// PortalHandoffHandler serves sign-in to a registry context through the client portal.
type PortalHandoffHandler struct {
	cfg       *config.Config
	resolved  *config.ResolvedConfig
	verifier  *portalhandoff.Verifier
	portalURL string
	handoff   *store.PortalHandoffStore
	links     *store.OidcSessionStore
	users     *store.UsersStore
	settings  *store.SettingsStore
	auth      *AuthHandler
	log       *slog.Logger

	accountLink *AccountLinkHandler
}

// NewPortalHandoffHandler builds the handler; without PORTAL_HANDOFF_* it answers 404 everywhere.
func NewPortalHandoffHandler(cfg *config.Config, resolved *config.ResolvedConfig, handoff *store.PortalHandoffStore, links *store.OidcSessionStore,
	users *store.UsersStore, settings *store.SettingsStore, auth *AuthHandler, log *slog.Logger) *PortalHandoffHandler {
	return &PortalHandoffHandler{
		cfg: cfg, resolved: resolved,
		verifier:  portalhandoff.NewVerifier(cfg.PortalHandoffKeys(), cfg.PortalHandoffIssuer),
		portalURL: cfg.PortalHandoffURL,
		handoff:   handoff, links: links, users: users, settings: settings, auth: auth, log: log,
	}
}

// audience is this context's registry slug, or "" when the hand-off is not available here.
func (h *PortalHandoffHandler) audience(ctx context.Context) string {
	if h == nil || h.verifier == nil || h.portalURL == "" {
		return ""
	}
	if e := portalHandoffEntry(ctx, h.cfg); e != nil {
		return e.Slug
	}
	return ""
}

func (h *PortalHandoffHandler) signInBlock(ctx context.Context) (string, error) {
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		return "", err
	}
	if !s.PortalSigninEnabled {
		return portalBlockTurnedOff, nil
	}
	if h.auth != nil {
		if off, fallback := h.auth.localAuthDecision(ctx); off || fallback != "" {
			return portalBlockLocalAuth, nil
		}
	}
	return "", nil
}

// settingUp lets a hand-off start although portal sign-in is blocked. Callback then admits the owner who sets the context up, nobody else.
func (h *PortalHandoffHandler) settingUp(ctx context.Context) bool {
	done, err := h.users.SetupCompleted(ctx)
	return err == nil && !done
}

func (h *PortalHandoffHandler) signInAllowed(ctx context.Context) bool {
	if h.audience(ctx) == "" {
		return false
	}
	block, err := h.signInBlock(ctx)
	return err == nil && block == ""
}

func (h *PortalHandoffHandler) Config(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	enabled, setupViaPortal := false, false
	if h.audience(ctx) != "" {
		setupViaPortal = h.settingUp(ctx)
		enabled = setupViaPortal || h.signInAllowed(ctx)
	}
	JSON(w, http.StatusOK, map[string]any{"enabled": enabled, "buttonText": portalButtonText, "setupViaPortal": setupViaPortal})
}

func (h *PortalHandoffHandler) insecure(r *http.Request) bool {
	if h.cfg.Env != "production" || r.TLS != nil {
		return false
	}
	return h.resolved == nil || !h.resolved.TrustProxy || r.Header.Get("X-Forwarded-Proto") != "https"
}

func (h *PortalHandoffHandler) Login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.audience(ctx) == "" {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if h.insecure(r) {
		Error(w, http.StatusForbidden, "HTTPS required for authentication")
		return
	}
	block, err := h.signInBlock(ctx)
	if err != nil {
		h.logError("portal sign-in settings read failed", err)
		http.Redirect(w, r, "/login?error="+url.QueryEscape(portalMsgUnavailable), http.StatusFound)
		return
	}
	if block != "" && !h.settingUp(ctx) {
		http.Redirect(w, r, "/login?error="+url.QueryEscape(portalBlockMessages[block]), http.StatusFound)
		return
	}
	state := generateState()
	target, err := h.handoffURL(ctx, state)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	if err := h.handoff.CreateState(ctx, state, portalStateTTL); err != nil {
		h.logError("portal state store failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: portalStateCookie, Value: state, Path: portalCookiePath, MaxAge: int(portalStateTTL.Seconds()),
		HttpOnly: true, Secure: isSecureRequest(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, target, http.StatusFound)
}

func clearPortalStateCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: portalStateCookie, Value: "", Path: portalCookiePath, MaxAge: -1,
		HttpOnly: true, Secure: isSecureRequest(r), SameSite: http.SameSiteLaxMode})
}

// Callback handles POST /api/v1/auth/portal/callback with {"assertion": "<jwt>"}.
func (h *PortalHandoffHandler) Callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	aud := h.audience(ctx)
	if aud == "" {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if h.insecure(r) {
		Error(w, http.StatusForbidden, "HTTPS required for authentication")
		return
	}
	clearPortalStateCookie(w, r)
	block, err := h.signInBlock(ctx)
	if err != nil {
		h.logError("portal sign-in settings read failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	if block != "" && !h.settingUp(ctx) {
		h.logRefusal(r, block, nil)
		Error(w, http.StatusForbidden, portalBlockMessages[block])
		return
	}
	var req struct {
		Assertion string `json:"assertion"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, portalBodyLimit)
	if err := decodeJSON(r, &req); err != nil || req.Assertion == "" {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	cookie, err := r.Cookie(portalStateCookie)
	if err != nil || cookie.Value == "" {
		h.logRefusal(r, "missing_state_cookie", nil)
		Error(w, http.StatusBadRequest, portalMsgFailed)
		return
	}
	issued, err := h.handoff.ConsumeState(ctx, cookie.Value)
	if err != nil {
		h.logError("portal state lookup failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	if !issued {
		h.logRefusal(r, "unknown_state", nil)
		Error(w, http.StatusBadRequest, portalMsgExpired)
		return
	}
	claims, err := h.verifier.Verify(req.Assertion, portalhandoff.Expect{Audience: aud, Nonce: cookie.Value})
	if err != nil {
		h.refuseAssertion(r, err)
		Error(w, http.StatusUnauthorized, portalMsgFailed)
		return
	}
	first, err := h.handoff.ConsumeJTI(ctx, claims.ID, claims.ReplayWindow(time.Now()))
	if err != nil {
		h.logError("portal assertion id store failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	if !first {
		h.refuse(r, claims, "", "replayed")
		Error(w, http.StatusUnauthorized, portalMsgFailed)
		return
	}

	var user *models.User
	var outcome portalOutcome
	var reason string
	switch {
	case block == "":
		user, outcome, reason, err = h.resolveUser(r, claims)
	case claims.Owner:
		if user, outcome, _, err = h.createOwner(r, claims); outcome != portalOwnerCreated {
			reason = block
		}
	default:
		reason = "no_matching_user"
	}
	if err != nil {
		h.logError("portal user lookup failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	switch {
	case reason != "":
		uid := ""
		if user != nil {
			uid = user.ID
		}
		h.refuse(r, claims, uid, reason)
		if reason == "account_disabled" {
			Error(w, http.StatusForbidden, "Account is disabled")
			return
		}
		msg := portalMsgNoAccount
		if reason == block {
			msg = portalBlockMessages[block]
		}
		Error(w, http.StatusForbidden, msg)
		return
	case outcome == portalReconfirm:
		h.refuse(r, claims, user.ID, "email_mismatch")
		h.startPendingLink(w, r, user, claims)
		return
	case outcome == portalNeedsConfirmation:
		h.startPendingLink(w, r, user, claims)
		return
	}
	h.finishSignIn(w, r, user, claims, req.Assertion)
}

type portalOutcome int

const (
	portalSignIn portalOutcome = iota + 1
	portalLinkedNow
	portalNeedsConfirmation
	portalReconfirm
	portalOwnerCreated
)

// resolveUser: the user bound to the subject while its email still matches; else an active user with the same email, bound now
// only without a password or 2FA; else, for the owner before setup, the first superadmin. Never creates any other user.
func (h *PortalHandoffHandler) resolveUser(r *http.Request, c *portalhandoff.Claims) (*models.User, portalOutcome, string, error) {
	ctx := r.Context()
	user, err := h.users.GetByPortalSubject(ctx, c.Subject)
	switch {
	case err == nil:
		if !user.IsActive {
			return user, 0, "account_disabled", nil
		}
		if portalEmailsMatch(user.Email, c.Email) {
			return user, portalSignIn, "", nil
		}
		if hasOwnCredential(user) {
			return user, portalReconfirm, "", nil
		}
		return user, 0, "email_mismatch", nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, 0, "", err
	}
	user, err = h.users.GetByEmail(ctx, c.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		if c.Owner {
			return h.createOwner(r, c)
		}
		return nil, 0, "no_matching_user", nil
	}
	if err != nil {
		return nil, 0, "", err
	}
	if !portalEmailsMatch(user.Email, c.Email) {
		return nil, 0, "no_matching_user", nil
	}
	if !user.IsActive {
		return user, 0, "account_disabled", nil
	}
	if user.PortalSubject != nil {
		if *user.PortalSubject == c.Subject {
			return user, portalSignIn, "", nil
		}
		return user, 0, "linked_to_different_subject", nil
	}
	if hasOtherSignIn(user) || oidcRelinkOpen(user) {
		return user, 0, "bound_to_other_sign_in", nil
	}
	if !portalRelinkOpen(user) {
		return user, 0, "relink_window_expired", nil
	}
	if hasOwnCredential(user) {
		return user, portalNeedsConfirmation, "", nil
	}
	audit := newAuditEntry(r, auditEventPortalLinked, user.ID, user.ID, true, portalAuditMeta(c, "linked_without_credential"))
	linked, err := h.users.LinkPortalWithoutCredential(ctx, user.ID, c.Subject, &audit)
	if errors.Is(err, store.ErrPortalSubjectTaken) {
		return user, 0, "subject_taken", nil
	}
	if err != nil {
		return nil, 0, "", err
	}
	if !linked {
		if bound, err := h.users.GetByPortalSubject(ctx, c.Subject); err == nil && bound.ID == user.ID && bound.IsActive {
			return bound, portalSignIn, "", nil
		}
		return user, 0, "account_changed", nil
	}
	sub := c.Subject
	user.PortalSubject = &sub
	return user, portalLinkedNow, "", nil
}

// createOwner makes the owner the first superadmin under the first-run latch; after setup the owner claim gives nothing.
func (h *PortalHandoffHandler) createOwner(r *http.Request, c *portalhandoff.Claims) (*models.User, portalOutcome, string, error) {
	ctx := r.Context()
	done, err := h.users.SetupCompleted(ctx)
	if err != nil {
		return nil, 0, "", err
	}
	if !done {
		email := c.Email
		if isASCII(email) {
			email = strings.ToLower(email)
		}
		u := &models.User{
			ID:        uuid.New().String(),
			Username:  portalUsername(c.Email),
			Email:     email,
			Role:      "superadmin",
			IsActive:  true,
			FirstName: strPtr(c.GivenName),
			LastName:  strPtr(c.FamilyName),
		}
		audit := newAuditEntry(r, auditEventFirstUserCreated, "", "", true,
			map[string]any{"method": "portal", "username": u.Username, "email": u.Email, "sub": c.Subject, "issuer": c.Issuer})
		err = h.users.CreateFirstPortalUser(ctx, u, c.Subject, audit)
		if err == nil {
			if h.log != nil {
				h.log.Info("portal hand-off created the first superadmin", "user_id", u.ID, "sub", c.Subject, "host", hostctx.TenantHostKey(ctx))
			}
			h.auth.emitFirstUserCreated(ctx, u, "portal")
			AutoSubscribeIfHosted(ctx, h.cfg.AdminMode, h.users, h.log, u)
			return u, portalOwnerCreated, "", nil
		}
		if !errors.Is(err, store.ErrSetupCompleted) {
			return nil, 0, "", err
		}
	}
	if bound, err := h.users.GetByPortalSubject(ctx, c.Subject); err == nil && bound.IsActive && portalEmailsMatch(bound.Email, c.Email) {
		return bound, portalSignIn, "", nil
	}
	return nil, 0, "no_matching_user", nil
}

// portalEmailsMatch folds case only for ASCII addresses: the portal and Postgres lower-case non-ASCII differently.
func portalEmailsMatch(a, b string) bool {
	return store.PortalEmailsMatch(a, b)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func portalRelinkPending(u *models.User) bool {
	return u.PortalRelinkUntil != nil && time.Now().Before(*u.PortalRelinkUntil)
}

func oidcRelinkOpen(u *models.User) bool {
	return u.OidcRelinkUntil != nil && time.Now().Before(*u.OidcRelinkUntil)
}

func portalRelinkOpen(u *models.User) bool {
	if u.PortalRelinkUntil == nil {
		return true
	}
	return time.Now().Before(*u.PortalRelinkUntil) && u.PortalRelinkEmail != nil && *u.PortalRelinkEmail == u.Email
}

func portalUsername(email string) string {
	base := usernameSanitize.ReplaceAllString(strings.Split(email, "@")[0], "")
	if len(base) < 3 {
		base = "admin"
	}
	if len(base) > 32 {
		base = base[:32]
	}
	return base
}

func (h *PortalHandoffHandler) finishSignIn(w http.ResponseWriter, r *http.Request, user *models.User, c *portalhandoff.Claims, assertion string) {
	ctx := r.Context()
	if user.TfaEnabled {
		if td := h.auth.hasValidDeviceTrust(r, user.ID); td != nil {
			if err := h.auth.trustedDevices.TouchLastUsed(ctx, td.ID); err != nil && h.log != nil {
				h.log.Debug("trusted device touch failed", "id", td.ID, "error", err)
			}
		} else {
			if h.auth.pendingLogin == nil {
				Error(w, http.StatusInternalServerError, "Unable to start two-factor verification")
				return
			}
			ticket, err := h.auth.pendingLogin.Create(ctx, user)
			if err != nil {
				h.logError("portal pending-login ticket failed", err)
				Error(w, http.StatusInternalServerError, "Unable to start two-factor verification")
				return
			}
			h.auth.recordAuditAsyncFor(r, auditEventPortalTfaRequired, user.ID, true, portalAuditMeta(c, ""))
			JSON(w, http.StatusOK, map[string]any{"requiresTfa": true, "username": user.Username, "tfaTicket": ticket})
			return
		}
	}
	sessionID, status, msg := h.startSession(w, r, user)
	if status != 0 {
		Error(w, status, msg)
		return
	}
	h.auth.recordAuditAsyncFor(r, auditEventPortalLogin, user.ID, true, portalAuditMeta(c, ""))
	h.accountLink.AfterSignIn(w, r, user, sessionID, c.Subject, assertion)
	JSON(w, http.StatusOK, map[string]any{"redirect": portalSuccessPath})
}

func (h *PortalHandoffHandler) startSession(w http.ResponseWriter, r *http.Request, user *models.User) (sessionID string, status int, msg string) {
	res, err := h.users.RecordOidcLoginKeepRole(r.Context(), user.ID, store.OidcLoginProfile{})
	if err != nil {
		h.logError("portal login record failed", err)
		return "", http.StatusInternalServerError, portalMsgFailed
	}
	if !res.IsActive {
		return "", http.StatusForbidden, "Account is disabled"
	}
	user.Role = res.Role
	sessionID, err = h.auth.startSSOSession(w, r, user, pendingLinkMethodPortal)
	if errors.Is(err, store.ErrSignInChanged) {
		return "", http.StatusUnauthorized, signInChangedMessage
	}
	if err != nil {
		return "", http.StatusInternalServerError, portalMsgFailed
	}
	return sessionID, 0, ""
}

func (h *PortalHandoffHandler) startPendingLink(w http.ResponseWriter, r *http.Request, user *models.User, c *portalhandoff.Claims) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		Error(w, http.StatusInternalServerError, portalMsgFailed)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	pending := &store.OidcPendingLink{Method: pendingLinkMethodPortal, UserID: user.ID, Email: user.Email, Sub: c.Subject, Issuer: c.Issuer}
	if err := h.links.StorePendingLink(r.Context(), token, pending, oidcPendingLinkTTL); err != nil {
		h.logError("portal pending link store failed", err)
		Error(w, http.StatusServiceUnavailable, portalMsgUnavailable)
		return
	}
	h.auth.recordAuditAsyncFor(r, auditEventPortalLinkPending, user.ID, true, portalAuditMeta(c, ""))
	setPendingLinkCookie(w, r, token, int(oidcPendingLinkTTL.Seconds()))
	JSON(w, http.StatusOK, map[string]any{"redirect": oidcConfirmLinkPath, "confirmLink": true})
}

// confirmPendingLink runs after ConfirmPendingLink has checked the owner's password and 2FA.
func (h *PortalHandoffHandler) confirmPendingLink(w http.ResponseWriter, r *http.Request, token string, pending *store.OidcPendingLink, user *models.User) {
	ctx := r.Context()
	won, err := h.links.ConsumePendingLink(ctx, token)
	setPendingLinkCookie(w, r, "", -1)
	if err != nil || !won {
		Error(w, http.StatusGone, pendingLinkGoneMessage)
		return
	}
	method := "owner_confirmed"
	if user.PortalSubject != nil && *user.PortalSubject == pending.Sub {
		method = "owner_reconfirmed"
	} else {
		audit := newAuditEntry(r, auditEventPortalLinkConfirmed, user.ID, user.ID, true, map[string]any{"sub": pending.Sub, "issuer": pending.Issuer})
		linked, err := h.users.LinkPortalConfirmed(ctx, user, pending.Sub, &audit)
		if errors.Is(err, store.ErrPortalSubjectTaken) {
			h.auth.recordAuditAsyncFor(r, auditEventPortalLinkRefused, user.ID, false, map[string]any{"reason": "subject_taken", "sub": pending.Sub})
			Error(w, http.StatusConflict, "This client portal account is already connected to another PatchMon account.")
			return
		}
		if err != nil && !errors.Is(err, store.ErrSignInChanged) {
			h.logError("portal confirmed link failed", err)
			Error(w, http.StatusInternalServerError, portalMsgFailed)
			return
		}
		if err != nil || !linked {
			reason, msg := "account_changed", "This account changed while you were confirming. Start again from the sign-in page."
			if fresh, ferr := h.users.GetByID(ctx, user.ID); ferr == nil && fresh.PortalSubject != nil {
				reason, msg = "already_linked", "This account is already connected to a client portal account. Start again from the sign-in page."
			}
			h.auth.recordAuditAsyncFor(r, auditEventPortalLinkRefused, user.ID, false, map[string]any{"reason": reason, "sub": pending.Sub})
			Error(w, http.StatusConflict, msg)
			return
		}
		sub := pending.Sub
		user.PortalSubject = &sub
	}
	sessionID, status, msg := h.startSession(w, r, user)
	if status != 0 {
		Error(w, status, msg)
		return
	}
	h.auth.recordAuditAsyncFor(r, auditEventPortalLogin, user.ID, true, map[string]any{"sub": pending.Sub, "issuer": pending.Issuer, "method": method})
	h.accountLink.AfterSignIn(w, r, user, sessionID, pending.Sub, "")
	JSON(w, http.StatusOK, map[string]any{"redirect": portalSuccessPath})
}

func portalAuditMeta(c *portalhandoff.Claims, method string) map[string]any {
	m := map[string]any{"sub": c.Subject, "issuer": c.Issuer, "jti": c.ID}
	if method != "" {
		m["method"] = method
	}
	return m
}

func (h *PortalHandoffHandler) refuse(r *http.Request, c *portalhandoff.Claims, userID, reason string) {
	m := portalAuditMeta(c, "")
	m["reason"] = reason
	m["email"] = c.Email
	h.auth.recordAuditAsyncFor(r, auditEventPortalLoginRefused, userID, false, m)
	h.logRefusal(r, reason, c)
}

func (h *PortalHandoffHandler) refuseAssertion(r *http.Request, err error) {
	var e *portalhandoff.Error
	if !errors.As(err, &e) {
		h.logRefusal(r, "invalid_assertion", nil)
		return
	}
	if e.Signed {
		h.auth.recordAuditAsyncFor(r, auditEventPortalLoginRefused, "", false, map[string]any{"reason": e.Code, "sub": e.Subject})
	}
	h.logRefusal(r, e.Code, nil)
}

func (h *PortalHandoffHandler) logRefusal(r *http.Request, reason string, c *portalhandoff.Claims) {
	if h.log == nil {
		return
	}
	attrs := []any{"reason", reason, "ip", requestClientIP(r)}
	if host := hostctx.TenantHostKey(r.Context()); host != "" {
		attrs = append(attrs, "host", host)
	}
	if c != nil {
		attrs = append(attrs, "sub", c.Subject)
	}
	h.log.Warn("portal sign-in refused", attrs...)
}

func (h *PortalHandoffHandler) logError(msg string, err error) {
	if h.log != nil {
		h.log.Error(msg, "error", err)
	}
}

// callerIsSuperadmin reads the caller's row rather than trusting the role in the access token.
func (h *PortalHandoffHandler) callerIsSuperadmin(ctx context.Context) bool {
	id, _ := ctx.Value(middleware.UserIDKey).(string)
	if id == "" {
		return false
	}
	u, err := h.users.GetByID(ctx, id)
	return err == nil && u != nil && u.IsActive && u.Role == "superadmin"
}

func (h *PortalHandoffHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.audience(ctx) == "" {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"portal_signin_enabled": s.PortalSigninEnabled, "can_change": h.callerIsSuperadmin(ctx)})
}

func (h *PortalHandoffHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.audience(ctx) == "" {
		Error(w, http.StatusNotFound, "Not found")
		return
	}
	if !h.callerIsSuperadmin(ctx) {
		Error(w, http.StatusForbidden, "Only a superadmin can turn sign-in through the client portal on or off")
		return
	}
	var req struct {
		Enabled *bool `json:"portal_signin_enabled"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Enabled == nil {
		Error(w, http.StatusBadRequest, "portal_signin_enabled (true or false) is required")
		return
	}
	s, err := h.settings.GetFirst(ctx)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load settings")
		return
	}
	if s.PortalSigninEnabled != *req.Enabled {
		actor, _ := ctx.Value(middleware.UserIDKey).(string)
		entry := newAuditEntry(r, auditEventPortalSettingChanged, actor, "", true, map[string]any{"from": s.PortalSigninEnabled, "to": *req.Enabled})
		err := h.settings.SetPortalSigninEnabled(ctx, s.ID, *req.Enabled, entry)
		if errors.Is(err, store.ErrLastWayIn) {
			Error(w, http.StatusConflict, portalMsgLastWayIn)
			return
		}
		if err != nil {
			h.logError("portal setting update failed", err)
			Error(w, http.StatusInternalServerError, "Failed to update settings")
			return
		}
	}
	JSON(w, http.StatusOK, map[string]any{"portal_signin_enabled": *req.Enabled, "can_change": true})
}
