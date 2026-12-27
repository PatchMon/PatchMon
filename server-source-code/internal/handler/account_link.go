package handler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/accountlink"
	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/portalhandoff"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
)

const (
	accountLinkCookie     = "pm_account_link_state"
	accountLinkCookiePath = "/api/v1/account-link/cloud"
	accountLinkStateTTL   = 20 * time.Minute
	accountLinkEmailMax   = 254
)

var accountLinkReturnPaths = map[string]bool{"/settings/billing": true, "/settings/support": true, "/settings/licence": true}

type accountLinkService interface {
	Served(ctx context.Context) bool
	Unavailable(ctx context.Context) (string, error)
	Status(ctx context.Context, v accountlink.Viewer) (accountlink.Status, error)
	Billing(ctx context.Context, who accountlink.Person, page int) (*accountlink.BillingView, error)
	RecordBillingViewed(ctx context.Context, userID, ip, userAgent string)
	Cover(ctx context.Context) (*accountlink.CoverView, error)
	Tickets(ctx context.Context, who accountlink.Person, q accountlink.TicketQuery) (*accountlink.TicketList, error)
	Ticket(ctx context.Context, who accountlink.Person, reference string) (*accountlink.TicketDetail, error)
	BeginTransfer(ctx context.Context, userID string, interrupt func()) (*accountlink.Transfer, error)
	CreateTicket(t *accountlink.Transfer, who accountlink.Actor, key string, form *accountlink.Form) (*accountlink.CreatedTicket, error)
	ReplyToTicket(t *accountlink.Transfer, who accountlink.Actor, reference, key string, form *accountlink.Form) (*accountlink.CreatedReply, error)
	Attachment(t *accountlink.Transfer, who accountlink.Person, reference, id string) (*accountlink.Attachment, error)
	NeedsLink(ctx context.Context, userID string, uses accountlink.Uses) (bool, error)
	Link(ctx context.Context, req accountlink.LinkRequest) error
	portalLinkService
	CheckBrowser(ctx context.Context, userID, cookie string) (accountlink.Person, error)
	StillKnown(ctx context.Context, who accountlink.Person) error
	Connect(ctx context.Context, req accountlink.LinkRequest, cookie string) (proof string, err error)
	ProveAtSignIn(ctx context.Context, userID, contact, current string) (proof, newKey string, err error)
	enrolmentService
}

type accountLinkUsers interface {
	GetByID(ctx context.Context, id string) (*models.User, error)
	GetByPortalSubject(ctx context.Context, subject string) (*models.User, error)
	EmailHeldByAnother(ctx context.Context, userID, email string) (bool, error)
}

type accountLinkSessions interface {
	GetAuthState(ctx context.Context, id, userID string) (*store.SessionAuthState, error)
}

type accountLinkPermissions interface {
	GetByRole(ctx context.Context, role string) (*models.RolePermission, error)
}

type accountLinkAudit interface {
	Record(ctx context.Context, e store.AuditEntry) error
}

type AccountLinkHandler struct {
	links       accountLinkService
	portal      *PortalHandoffHandler
	states      *store.PortalHandoffStore
	users       accountLinkUsers
	sessions    accountLinkSessions
	permissions accountLinkPermissions
	audit       accountLinkAudit
	multi       bool
	log         *slog.Logger
}

// NewAccountLinkHandler creates the handler. multi is whether the process serves registry contexts.
func NewAccountLinkHandler(links accountLinkService, portal *PortalHandoffHandler, states *store.PortalHandoffStore, users accountLinkUsers,
	sessions accountLinkSessions, permissions accountLinkPermissions, audit accountLinkAudit, multi bool, log *slog.Logger) *AccountLinkHandler {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &AccountLinkHandler{links: links, portal: portal, states: states, users: users, sessions: sessions, permissions: permissions, audit: audit, multi: multi, log: log}
}

func linkError(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]string{"error": message, "code": code})
}

func linkNotFound(w http.ResponseWriter) { linkError(w, http.StatusNotFound, "not_found", "Not found") }

func (h *AccountLinkHandler) warn(ctx context.Context, msg string, err error) {
	h.log.Warn(msg, "host", hostctx.TenantHostKey(ctx), "error", err)
}

func (h *AccountLinkHandler) unavailable(w http.ResponseWriter, r *http.Request, err error) {
	h.warn(r.Context(), "account link request failed", err)
	linkError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Your PatchMon account cannot be reached at the moment. Try again shortly.")
}

// RequireServed answers 404 wherever the account link does not run.
func (h *AccountLinkHandler) RequireServed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.links.Served(r.Context()) {
			linkNotFound(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireSession refuses a sign-in token without a session: it outlives every reset.
func (h *AccountLinkHandler) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sessionID, _ := r.Context().Value(middleware.SessionIDKey).(string); sessionID == "" {
			linkError(w, http.StatusUnauthorized, "session_ended", "Your session has ended. Sign in again.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *AccountLinkHandler) Status(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.multi && hostctx.TenantHostKey(ctx) == "" || inWorkspace(ctx) {
		linkNotFound(w)
		return
	}
	p, err := h.callerPermissions(ctx)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	v := accountlink.Viewer{UserID: userID, Uses: usesOf(p), Licence: p.CanManageLicense, NeedsHTTPS: h.portal != nil && h.portal.insecure(r)}
	if h.links.Served(ctx) {
		v.Browser, v.MainURL = browserCookie(r, userID), mainURL(ctx)
	}
	st, err := h.links.Status(ctx, v)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, st)
}

func (h *AccountLinkHandler) callerPermissions(ctx context.Context) (*models.RolePermission, error) {
	role, _ := ctx.Value(middleware.UserRoleKey).(string)
	p, err := h.permissions.GetByRole(ctx, role)
	if errors.Is(err, pgx.ErrNoRows) {
		return &models.RolePermission{}, nil
	}
	return p, err
}

func usesOf(p *models.RolePermission) accountlink.Uses {
	return accountlink.Uses{Billing: p.CanManageBilling, Support: p.CanUseSupport}
}

var accountLinkReasons = map[string]string{
	accountlink.ReasonNoLicence:      "This PatchMon instance has no licence yet.",
	accountlink.ReasonOfflineLicence: "This PatchMon instance uses an offline licence, so it cannot connect to your PatchMon account.",
	accountlink.ReasonPortalOff:      "Connecting to your PatchMon account is not available at the moment.",
	accountlink.ReasonWeakKey:        "Set AI_ENCRYPTION_KEY or SESSION_SECRET to a long random value first.",
	accountlink.ReasonNeedsHTTPS:     "HTTPS is required to connect your PatchMon account.",
}

func (h *AccountLinkHandler) ready(w http.ResponseWriter, r *http.Request) bool {
	reason, err := h.links.Unavailable(r.Context())
	if err != nil {
		h.unavailable(w, r, err)
		return false
	}
	if reason == "" && h.portal.insecure(r) {
		reason = accountlink.ReasonNeedsHTTPS
	}
	if reason != "" {
		linkError(w, http.StatusConflict, reason, accountLinkReasons[reason])
		return false
	}
	return true
}

// accountLinkCookieName gives every attempt a cookie of its own, so that two tabs do not take each other's.
func accountLinkCookieName(state string) string {
	sum := sha256.Sum256([]byte(state))
	return accountLinkCookie + "_" + hex.EncodeToString(sum[:8])
}

func setAccountLinkCookie(w http.ResponseWriter, state, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: accountLinkCookieName(state), Value: value, Path: accountLinkCookiePath, MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func validConfirmEmail(v string) bool {
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v && len(v) <= accountLinkEmailMax
}

func (h *AccountLinkHandler) CloudStart(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if address := mainURL(ctx); address != "" {
		JSON(w, http.StatusConflict, map[string]string{"error": "Open PatchMon at its main address to connect your account.", "code": "use_primary_host", "address": address})
		return
	}
	if !h.ready(w, r) {
		return
	}
	var req struct {
		ReturnPath   string  `json:"return_path"`
		ConfirmEmail *string `json:"confirm_email"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, portalBodyLimit)
	if err := decodeJSON(r, &req); err != nil || !accountLinkReturnPaths[req.ReturnPath] || (req.ConfirmEmail != nil && !validConfirmEmail(*req.ConfirmEmail)) {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid request")
		return
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	if userID == "" || sessionID == "" {
		linkError(w, http.StatusUnauthorized, "session_ended", "Sign in again to connect your account.")
		return
	}
	p, err := h.callerPermissions(ctx)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	st, err := h.links.Status(ctx, accountlink.Viewer{UserID: userID, Uses: usesOf(p)})
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	if st.Server.Status == store.AccountLinkCopied {
		h.linkFailed(w, r, accountlink.ErrCopied)
		return
	}
	state := generateState()
	target, err := h.portal.handoffURL(ctx, state)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	pending := store.AccountLinkState{UserID: userID, SessionID: sessionID, ReturnPath: req.ReturnPath}
	if req.ConfirmEmail != nil {
		pending.ConfirmEmail = *req.ConfirmEmail
	}
	if err := h.states.CreateAccountLinkState(ctx, state, pending, accountLinkStateTTL); err != nil {
		h.unavailable(w, r, err)
		return
	}
	setAccountLinkCookie(w, state, state, int(accountLinkStateTTL.Seconds()))
	JSON(w, http.StatusOK, map[string]string{"url": target})
}

func (h *AccountLinkHandler) refuse(r *http.Request, userID, reason string) {
	if err := h.audit.Record(r.Context(), newAuditEntry(r, accountlink.EventUserRefused, userID, userID, false, map[string]any{"reason": reason})); err != nil {
		h.warn(r.Context(), "account link audit not written", err)
	}
}

const accountLinkStartAgain = "This connection attempt has expired. Start again."

// CloudComplete handles POST /account-link/cloud/complete. It never touches the session, the user or their portal sign-in.
func (h *AccountLinkHandler) CloudComplete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !h.ready(w, r) {
		return
	}
	var req struct {
		Assertion string `json:"assertion"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, portalBodyLimit)
	if err := decodeJSON(r, &req); err != nil || req.Assertion == "" {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid request")
		return
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	state := portalhandoff.PeekNonce(req.Assertion)
	cookie, err := r.Cookie(accountLinkCookieName(state))
	if err != nil || state == "" || cookie.Value != state {
		h.refuse(r, userID, "missing_state_cookie")
		linkError(w, http.StatusBadRequest, "state_invalid", accountLinkStartAgain)
		return
	}
	setAccountLinkCookie(w, state, "", -1)
	pending, err := h.states.ConsumeAccountLinkState(ctx, state)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	if pending == nil || userID == "" || sessionID == "" || pending.UserID != userID || pending.SessionID != sessionID {
		reason := "unknown_state"
		if pending != nil {
			reason = "another_session"
		}
		h.refuse(r, userID, reason)
		linkError(w, http.StatusBadRequest, "state_invalid", accountLinkStartAgain)
		return
	}
	claims, err := h.portal.verifier.Verify(req.Assertion, portalhandoff.Expect{Audience: h.portal.audience(ctx), Nonce: state})
	if err != nil {
		reason := "invalid_assertion"
		var e *portalhandoff.Error
		if errors.As(err, &e) {
			reason = e.Code
		}
		h.refuse(r, userID, reason)
		linkError(w, http.StatusBadRequest, "assertion_invalid", accountLinkStartAgain)
		return
	}
	first, err := h.states.ConsumeJTI(ctx, claims.ID, claims.ReplayWindow(time.Now()))
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	if !first {
		h.refuse(r, userID, "replayed")
		linkError(w, http.StatusBadRequest, "assertion_invalid", accountLinkStartAgain)
		return
	}
	user, err := h.users.GetByID(ctx, userID)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	code, err := h.checkPerson(ctx, user, claims, pending.ConfirmEmail)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	switch code {
	case "":
	case "confirm_person":
		JSON(w, http.StatusConflict, map[string]string{"error": "Confirm which PatchMon account to connect.", "code": code, "email": claims.Email})
		return
	default:
		h.refuse(r, userID, code)
		linkError(w, http.StatusConflict, code, differentPerson)
		return
	}
	p, err := h.callerPermissions(ctx)
	if err != nil {
		h.unavailable(w, r, err)
		return
	}
	proof, err := h.links.Connect(ctx, accountlink.LinkRequest{UserID: user.ID, Uses: usesOf(p), SessionID: sessionID, Email: user.Email, PortalSubject: user.PortalSubject,
		Contact: claims.Subject, Assertion: req.Assertion, IPAddress: requestClientIP(r), UserAgent: truncateForLog(r.UserAgent(), 512)}, browserCookie(r, user.ID))
	if err != nil {
		h.linkFailed(w, r, err)
		return
	}
	setBrowserCookie(w, r, user.ID, proof)
	JSON(w, http.StatusOK, map[string]string{"return_path": pending.ReturnPath})
}

const differentPerson = "That PatchMon account belongs to a different person here. Sign out of the client portal and connect with your own account."

// checkPerson decides whether the portal person may be connected to user; the first rule that fits wins.
func (h *AccountLinkHandler) checkPerson(ctx context.Context, user *models.User, c *portalhandoff.Claims, confirmed string) (string, error) {
	if user.PortalSubject != nil {
		if *user.PortalSubject == c.Subject {
			return "", nil
		}
		return "different_person", nil
	}
	if _, err := h.users.GetByPortalSubject(ctx, c.Subject); err == nil {
		return "different_person", nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	held, err := h.users.EmailHeldByAnother(ctx, user.ID, c.Email)
	if err != nil {
		return "", err
	}
	if held {
		return "different_person", nil
	}
	if portalEmailsMatch(user.Email, c.Email) || (confirmed != "" && portalEmailsMatch(confirmed, c.Email)) {
		return "", nil
	}
	return "confirm_person", nil
}

func (h *AccountLinkHandler) Billing(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	who, ok := h.knownBrowser(w, r, h.linkFailed)
	if !ok {
		return
	}
	page, ok := pageQuery(r, "page", 1, accountlink.MaxBillingPage)
	if !ok {
		linkError(w, http.StatusBadRequest, "invalid_request", "Invalid page")
		return
	}
	v, err := h.links.Billing(ctx, who, page)
	if err != nil {
		h.linkFailed(w, r, err)
		return
	}
	if !h.stillKnown(w, r, who, h.linkFailed) {
		return
	}
	h.links.RecordBillingViewed(ctx, who.UserID, requestClientIP(r), truncateForLog(r.UserAgent(), 512))
	w.Header().Set("Cache-Control", "no-store")
	JSON(w, http.StatusOK, v)
}

func (h *AccountLinkHandler) linkFailed(w http.ResponseWriter, r *http.Request, err error) {
	const connect = "Connect your PatchMon account to see this."
	var ae *accountlink.APIError
	switch {
	case errors.Is(err, store.ErrAccountLinkSession):
		linkError(w, http.StatusUnauthorized, "session_ended", "Your session has ended. Sign in again.")
	case errors.Is(err, store.ErrAccountLinkUserChanged):
		linkError(w, http.StatusConflict, "different_person", "Your PatchMon user changed while connecting. Start again.")
	case errors.Is(err, accountlink.ErrBrowserUnknown):
		linkError(w, http.StatusForbidden, "browser_unknown", "Show that it is you to see this in this browser.")
	case errors.Is(err, accountlink.ErrNotLinked):
		linkError(w, http.StatusConflict, "not_linked", connect)
	case errors.Is(err, accountlink.ErrReconnect):
		linkError(w, http.StatusConflict, "reconnect", "The connection to your PatchMon account has ended. Connect again.")
	case errors.Is(err, accountlink.ErrNeedsScope):
		linkError(w, http.StatusConflict, "insufficient_scope", connect)
	case errors.Is(err, accountlink.ErrBillingRole):
		linkError(w, http.StatusForbidden, "billing_role_required", "Ask your company's main contact for access to billing.")
	case errors.Is(err, accountlink.ErrDisabled):
		linkError(w, http.StatusConflict, accountlink.ReasonPortalOff, accountLinkReasons[accountlink.ReasonPortalOff])
	case errors.Is(err, accountlink.ErrCopied):
		linkError(w, http.StatusConflict, "copied", "This looks like a copy of another PatchMon server, so it cannot connect.")
	case errors.As(err, &ae) && ae.Code == "invalid_grant":
		linkError(w, http.StatusBadRequest, "assertion_invalid", accountLinkStartAgain)
	case errors.As(err, &ae) && ae.Code == "access_denied":
		linkError(w, http.StatusForbidden, "access_denied", "The client portal did not allow this account to be connected.")
	case errors.As(err, &ae) && ae.Code == "rate_limited":
		secs := max(int(ae.RetryAfter.Seconds()), 1)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		JSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many attempts. Try again later.", "code": "rate_limited", "retry_after": secs})
	default:
		h.unavailable(w, r, err)
	}
}

const markLimit = 500 * time.Millisecond

// AfterSignIn runs once a portal sign-in has given the user a session: it marks the browser, so it must come before the answer is
// written, and links the user in the background when there is an assertion to do it with. It never affects the sign-in.
func (h *AccountLinkHandler) AfterSignIn(w http.ResponseWriter, r *http.Request, user *models.User, sessionID, contact, assertion string) {
	if h == nil || sessionID == "" || !h.links.Served(r.Context()) {
		return
	}
	newKey := h.markAtSignIn(w, r, user, sessionID, contact, assertion != "")
	if assertion == "" {
		return
	}
	ctx := r.Context()
	req := accountlink.LinkRequest{UserID: user.ID, SessionID: sessionID, Email: user.Email, PortalSubject: user.PortalSubject,
		Contact: contact, BrowserKey: newKey, Assertion: assertion, IPAddress: requestClientIP(r), UserAgent: truncateForLog(r.UserAgent(), 512)}
	who := *user
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), accountlink.LinkLimit)
		defer cancel()
		defer h.recovered(ctx)
		if err := h.linkAfterSignIn(ctx, &who, req); err != nil {
			h.warn(ctx, "account link after sign-in failed", err)
		}
	}()
}

func (h *AccountLinkHandler) recovered(ctx context.Context) {
	if p := recover(); p != nil {
		h.log.Error("account link after sign-in panicked", "host", hostctx.TenantHostKey(ctx), "panic", p)
	}
}

// markAtSignIn sets the browser cookie, or leaves the browser unknown when anything goes wrong. newKey is for a link still to be made.
func (h *AccountLinkHandler) markAtSignIn(w http.ResponseWriter, r *http.Request, user *models.User, sessionID, contact string, linking bool) (newKey string) {
	ctx, cancel := context.WithTimeout(r.Context(), markLimit)
	defer cancel()
	defer h.recovered(ctx)
	uses, err := h.usesAfterSignIn(ctx, user, sessionID)
	if err != nil {
		h.warn(ctx, "browser not remembered at sign-in", err)
		return ""
	}
	if !uses.Billing && !uses.Support {
		return ""
	}
	proof, key, err := h.links.ProveAtSignIn(ctx, user.ID, contact, browserCookie(r, user.ID))
	if errors.Is(err, accountlink.ErrNotLinked) {
		return ""
	}
	if err != nil {
		h.warn(ctx, "browser not remembered at sign-in", err)
		return ""
	}
	if mainURL(ctx) == "" && (key == "" || linking) {
		setBrowserCookie(w, r, user.ID, proof)
	}
	return key
}

// usesAfterSignIn returns nothing for a session that still has to set up 2FA or a password.
func (h *AccountLinkHandler) usesAfterSignIn(ctx context.Context, user *models.User, sessionID string) (accountlink.Uses, error) {
	st, err := h.sessions.GetAuthState(ctx, sessionID, user.ID)
	if err != nil || st == nil || st.TfaEnrolmentPending || st.PasswordChangePending {
		return accountlink.Uses{}, err
	}
	p, err := h.permissions.GetByRole(ctx, user.Role)
	if err != nil {
		return accountlink.Uses{}, err
	}
	return usesOf(p), nil
}

func (h *AccountLinkHandler) linkAfterSignIn(ctx context.Context, user *models.User, req accountlink.LinkRequest) error {
	uses, err := h.usesAfterSignIn(ctx, user, req.SessionID)
	if err != nil || (!uses.Billing && !uses.Support) {
		return err
	}
	req.Uses = uses
	needed, err := h.links.NeedsLink(ctx, req.UserID, req.Uses)
	if err != nil || !needed {
		return err
	}
	return h.links.Link(ctx, req)
}

func (h *PortalHandoffHandler) handoffURL(ctx context.Context, state string) (string, error) {
	aud := h.audience(ctx)
	if aud == "" {
		return "", errors.New("portal hand-off is not available in this context")
	}
	target, err := url.Parse(h.portalURL)
	if err != nil {
		return "", err
	}
	q := target.Query()
	q.Set("ctx", aud)
	q.Set("state", state)
	target.RawQuery = q.Encode()
	return target.String(), nil
}

func (h *PortalHandoffHandler) WithAccountLink(l *AccountLinkHandler) *PortalHandoffHandler {
	h.accountLink = l
	return h
}
