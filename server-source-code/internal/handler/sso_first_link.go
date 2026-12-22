package handler

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/auth/oidc"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	oidcConfirmLinkPath     = "/login/connect-sso"
	oidcRelinkUsedMarker    = "relink-allowance-used"
	oidcPendingLinkCookie   = "patchmon_sso_link"
	oidcPendingLinkPath     = "/api/v1/auth/oidc/link"
	oidcPendingLinkTTL      = 10 * time.Minute
	auditEventOidcLinkByPwd = "oidc_link_confirmed"
	auditEventOidcLinkWait  = "oidc_link_pending"
	auditEventOidcLinkFail  = "oidc_link_refused"
	auditEventOidcRelinkUse = "oidc_relink_allowance_used"
	pendingLinkGoneMessage  = "This SSO sign-in has expired. Sign in with SSO again."
	pendingLinkMethodOidc   = "oidc"
	pendingLinkMethodPortal = "portal"
)

// hasOwnCredential reports whether an account can sign in on its own, so an email match from SSO or Discord must not take it over.
func hasOwnCredential(u *models.User) bool {
	return u.PasswordHash != nil || u.TfaEnabled
}

// hasOtherSignIn reports an OIDC or Discord binding, which belongs to that provider and must not be taken over by a portal email match.
func hasOtherSignIn(u *models.User) bool {
	return u.OidcSub != nil || u.OidcProvider != nil || u.DiscordID != nil
}

func discordMayAdopt(u *models.User) bool {
	return !hasOwnCredential(u) && !hasOtherSignIn(u) && u.PortalSubject == nil && !portalRelinkPending(u) && !oidcRelinkOpen(u)
}

func pendingLinkMethod(p *store.OidcPendingLink) string {
	if p.Method == pendingLinkMethodPortal {
		return pendingLinkMethodPortal
	}
	return pendingLinkMethodOidc
}

func pendingLinkBound(u *models.User, p *store.OidcPendingLink) bool {
	if pendingLinkMethod(p) == pendingLinkMethodPortal {
		if u.PortalSubject != nil {
			return *u.PortalSubject != p.Sub
		}
		return hasOtherSignIn(u) || oidcRelinkOpen(u) || !portalRelinkOpen(u)
	}
	return u.OidcSub != nil || u.PortalSubject != nil
}

func pendingLinkRefusedEvent(p *store.OidcPendingLink) string {
	if pendingLinkMethod(p) == pendingLinkMethodPortal {
		return auditEventPortalLinkRefused
	}
	return auditEventOidcLinkFail
}

// WithPortalHandoff lets owner confirmations of portal sign-ins finish through the portal hand-off.
func (h *OidcHandler) WithPortalHandoff(p *PortalHandoffHandler) *OidcHandler {
	h.portal = p
	return h
}

func (h *OidcHandler) pendingLinkAvailable(r *http.Request, p *store.OidcPendingLink) bool {
	if pendingLinkMethod(p) == pendingLinkMethodPortal {
		return h.portal.signInAllowed(r.Context())
	}
	return h.entryFor(r.Context()).client != nil
}

func setPendingLinkCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: oidcPendingLinkCookie, Value: value, Path: oidcPendingLinkPath, MaxAge: maxAge,
		HttpOnly: true, Secure: isSecureRequest(r), SameSite: http.SameSiteStrictMode})
}

// startPendingLink parks a verified SSO sign-in whose email matches an account with its own credential until the owner confirms it.
func (h *OidcHandler) startPendingLink(w http.ResponseWriter, r *http.Request, user *models.User, info *oidc.UserInfo, returnTo string) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil || h.oidcStore == nil {
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	pending := &store.OidcPendingLink{UserID: user.ID, Email: user.Email, Sub: info.Sub, Issuer: info.Issuer, Groups: info.Groups,
		Picture: info.Picture, GivenName: info.GivenName, FamilyName: info.FamilyName, IDToken: info.IDToken, ReturnTo: returnTo,
		EmailVerified: info.EmailVerified && strings.EqualFold(info.Email, user.Email)}
	if err := h.oidcStore.StorePendingLink(r.Context(), token, pending, oidcPendingLinkTTL); err != nil {
		if h.log != nil {
			h.log.Error("oidc pending link store failed", "user_id", user.ID, "error", err)
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	h.auth.recordAuditAsync(r, auditEventOidcLinkWait, user, true, map[string]any{"issuer": info.Issuer, "sub": info.Sub})
	setPendingLinkCookie(w, r, token, int(oidcPendingLinkTTL.Seconds()))
	http.Redirect(w, r, oidcConfirmLinkPath, http.StatusFound)
}

func (h *OidcHandler) loadPendingLink(r *http.Request) (string, *store.OidcPendingLink, *models.User) {
	c, err := r.Cookie(oidcPendingLinkCookie)
	if err != nil || c.Value == "" || h.oidcStore == nil {
		return "", nil, nil
	}
	pending, err := h.oidcStore.GetPendingLink(r.Context(), c.Value)
	if err != nil || pending == nil {
		return c.Value, nil, nil
	}
	user, err := h.users.GetByID(r.Context(), pending.UserID)
	if err != nil || user == nil || pendingLinkBound(user, pending) || !strings.EqualFold(user.Email, pending.Email) || !hasOwnCredential(user) {
		return c.Value, nil, nil
	}
	return c.Value, pending, user
}

func (h *OidcHandler) pendingLinkGone(w http.ResponseWriter, r *http.Request, token string) {
	if token != "" && h.oidcStore != nil {
		_, _ = h.oidcStore.ConsumePendingLink(r.Context(), token)
	}
	setPendingLinkCookie(w, r, "", -1)
	Error(w, http.StatusGone, pendingLinkGoneMessage)
}

// PendingLink handles GET /auth/oidc/link: what the confirm page needs to ask for.
func (h *OidcHandler) PendingLink(w http.ResponseWriter, r *http.Request) {
	token, pending, user := h.loadPendingLink(r)
	if pending == nil {
		h.pendingLinkGone(w, r, token)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"username":         user.Username,
		"email":            pending.Email,
		"requiresPassword": user.PasswordHash != nil,
		"requiresTfa":      user.TfaEnabled,
		"expiresAt":        pending.ExpiresAt,
		"method":           pendingLinkMethod(pending),
	})
}

// ConfirmPendingLink handles POST /auth/oidc/link: the account owner proves ownership once, then the SSO identity is linked and signed in.
func (h *OidcHandler) ConfirmPendingLink(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	token, pending, user := h.loadPendingLink(r)
	if pending == nil || !h.pendingLinkAvailable(r, pending) {
		h.pendingLinkGone(w, r, token)
		return
	}
	a := h.auth
	ctx := r.Context()
	identifier := ""
	if a.loginLockout != nil {
		identifier = a.loginLockout.Identifier(a.clientIP(r), user.Username)
		if locked, remaining := a.loginLockout.IsLocked(ctx, identifier); locked {
			a.logLoginFailure(r, "sso_link_locked_out", user.Username, user.ID)
			writeLoginLockedResponse(w, remaining)
			return
		}
	}
	if user.PasswordHash != nil {
		password := strings.TrimSpace(req.Password)
		if password == "" {
			Error(w, http.StatusBadRequest, "Enter your PatchMon password")
			return
		}
		if err := loginBcrypt.compare(ctx, strings.TrimSpace(*user.PasswordHash), password); err != nil {
			if errors.Is(err, errLoginBusy) {
				a.writeLoginBusy(w, r, user.Username)
				return
			}
			a.recordAuditAsync(r, pendingLinkRefusedEvent(pending), user, false, map[string]any{"reason": "invalid_password", "issuer": pending.Issuer, "sub": pending.Sub})
			if identifier != "" {
				if _, locked := a.loginLockout.RecordFailedAttempt(ctx, identifier); locked {
					a.emitLinkFailure(r, user, "account_locked")
					a.logLoginFailure(r, "sso_link_invalid_password", user.Username, user.ID, "locked", true)
					writeLoginLockedResponse(w, a.lockoutRemaining(ctx, identifier))
					return
				}
			}
			a.emitLinkFailure(r, user, "user_login_failed")
			a.logLoginFailure(r, "sso_link_invalid_password", user.Username, user.ID)
			Error(w, http.StatusUnauthorized, "Incorrect password")
			return
		}
	}
	if user.TfaEnabled {
		if a.tfaLockout != nil {
			if locked, _ := a.tfaLockout.IsTFALocked(ctx, user.ID); locked {
				a.logLoginFailure(r, "sso_link_tfa_locked_out", user.Username, user.ID)
				Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
				return
			}
		}
		verified, err := verifyTfaCode(ctx, a.users, a.tfaReplay, user, req.Token)
		if err != nil {
			Error(w, http.StatusInternalServerError, "Two-factor verification unavailable")
			return
		}
		if !verified {
			a.recordAuditAsync(r, pendingLinkRefusedEvent(pending), user, false, map[string]any{"reason": "invalid_tfa_code", "issuer": pending.Issuer, "sub": pending.Sub})
			if a.tfaLockout != nil {
				if _, locked := a.tfaLockout.RecordFailedAttempt(ctx, user.ID); locked {
					a.logLoginFailure(r, "sso_link_invalid_tfa_code", user.Username, user.ID, "locked", true)
					Error(w, http.StatusTooManyRequests, "Too many failed TFA attempts. Please try again later.")
					return
				}
			}
			a.logLoginFailure(r, "sso_link_invalid_tfa_code", user.Username, user.ID)
			Error(w, http.StatusUnauthorized, "Invalid verification code")
			return
		}
		if a.tfaLockout != nil {
			a.tfaLockout.ClearFailedAttempts(ctx, user.ID)
		}
	}
	if identifier != "" {
		a.loginLockout.ClearFailedAttempts(ctx, identifier)
	}
	if !user.IsActive {
		a.logLoginFailure(r, "sso_link_account_disabled", user.Username, user.ID)
		Error(w, http.StatusUnauthorized, "Account is disabled")
		return
	}
	if pendingLinkMethod(pending) == pendingLinkMethodPortal {
		h.portal.confirmPendingLink(w, r, token, pending, user)
		return
	}
	if !h.linkPending(w, r, token, pending, user) {
		return
	}
	info := &oidc.UserInfo{Sub: pending.Sub, Issuer: pending.Issuer, Email: pending.Email, EmailVerified: pending.EmailVerified, Groups: pending.Groups,
		Picture: pending.Picture, GivenName: pending.GivenName, FamilyName: pending.FamilyName, IDToken: pending.IDToken}
	if failURL := h.finishOidcSignIn(r, user, info); failURL != "" {
		if a.log != nil {
			a.log.Warn("oidc sign-in after a confirmed link failed", "user_id", user.ID, "fail_url", failURL)
		}
		Error(w, http.StatusForbidden, "Your SSO sign-in is connected, but signing in failed. Sign in with SSO again.")
		return
	}
	err := a.startOidcSession(w, r, user)
	if errors.Is(err, store.ErrSignInChanged) {
		Error(w, http.StatusUnauthorized, signInChangedMessage)
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Your SSO sign-in is connected, but signing in failed. Sign in with SSO again.")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"redirect": loginRedirect(pending.ReturnTo, "/?oidc=success")})
}

// linkPending consumes the pending link and links the SSO identity, answering the request itself when it cannot.
func (h *OidcHandler) linkPending(w http.ResponseWriter, r *http.Request, token string, pending *store.OidcPendingLink, user *models.User) bool {
	ctx := r.Context()
	won, err := h.oidcStore.ConsumePendingLink(ctx, token)
	setPendingLinkCookie(w, r, "", -1)
	if err != nil || !won {
		Error(w, http.StatusGone, pendingLinkGoneMessage)
		return false
	}
	linked, err := h.users.LinkOidcConfirmed(ctx, user, pending.Sub, pending.Issuer, strPtr(pending.Picture))
	if errors.Is(err, store.ErrOidcSubjectTaken) {
		h.auth.logLoginFailure(r, "sso_link_sub_taken", user.Username, user.ID)
		Error(w, http.StatusConflict, "This SSO identity is already connected to another PatchMon account.")
		return false
	}
	if errors.Is(err, store.ErrSignInChanged) {
		h.auth.recordAuditAsync(r, auditEventOidcLinkFail, user, false, map[string]any{"reason": "account_changed", "issuer": pending.Issuer, "sub": pending.Sub})
		Error(w, http.StatusConflict, "This account changed while you were confirming. Start again from the sign-in page.")
		return false
	}
	if err != nil {
		if h.log != nil {
			h.log.Error("oidc confirmed link failed", "user_id", user.ID, "error", err)
		}
		Error(w, http.StatusInternalServerError, "Your SSO sign-in could not be connected. Sign in with SSO again.")
		return false
	}
	if !linked {
		if h.log != nil {
			h.log.Warn("oidc confirmed link not written", "user_id", user.ID)
		}
		Error(w, http.StatusConflict, "This account is already connected to an SSO identity. Sign in with SSO again.")
		return false
	}
	h.auth.recordAuditAsync(r, auditEventOidcLinkByPwd, user, true, map[string]any{"issuer": pending.Issuer, "sub": pending.Sub})
	if h.log != nil {
		h.log.Info("oidc identity linked after the account owner confirmed it", "user_id", user.ID, "issuer", pending.Issuer)
	}
	sub, issuer := pending.Sub, pending.Issuer
	user.OidcSub, user.OidcProvider = &sub, &issuer
	return true
}

func (h *AuthHandler) emitLinkFailure(r *http.Request, user *models.User, eventType string) {
	title, severity, msg := "Failed Login Attempt", "warning", "Failed attempt to connect an SSO sign-in to user "+user.Username+"."
	if eventType == "account_locked" {
		title, severity, msg = "Account Locked", "error", "Account locked after failed attempts to connect an SSO sign-in to user "+user.Username+"."
	}
	h.emitEventAsync(r, notifications.Event{
		Type: eventType, Severity: severity, Title: title, Message: msg, ReferenceType: "user", ReferenceID: user.ID,
		Metadata: map[string]interface{}{"user_id": user.ID, "username": user.Username, "ip_address": h.clientIP(r),
			"user_agent": r.UserAgent(), "reason": "sso_link_invalid_password"},
	})
}
