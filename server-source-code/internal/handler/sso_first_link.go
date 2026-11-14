package handler

import (
	"context"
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
	oidcPendingLinkCookie   = "patchmon_sso_link"
	oidcPendingLinkPath     = "/api/v1/auth/oidc/link"
	oidcPendingLinkTTL      = 10 * time.Minute
	auditEventOidcLinkByPwd = "oidc_link_confirmed"
	auditEventOidcLinkWait  = "oidc_link_pending"
	auditEventOidcLinkFail  = "oidc_link_refused"
	auditEventOidcRelinkUse = "oidc_relink_allowance_used"
	pendingLinkGoneMessage  = "This SSO sign-in has expired. Sign in with SSO again."
)

// hasOwnCredential reports whether an account can sign in on its own, so an email match from SSO or Discord must not take it over.
func hasOwnCredential(u *models.User) bool {
	return u.PasswordHash != nil || u.TfaEnabled
}

func (h *OidcHandler) setPendingLinkCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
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
		Picture: info.Picture, GivenName: info.GivenName, FamilyName: info.FamilyName, IDToken: info.IDToken, ReturnTo: returnTo}
	if err := h.oidcStore.StorePendingLink(r.Context(), token, pending, oidcPendingLinkTTL); err != nil {
		if h.log != nil {
			h.log.Error("oidc pending link store failed", "user_id", user.ID, "error", err)
		}
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	h.auth.recordAuditAsync(r, auditEventOidcLinkWait, user, true, map[string]any{"issuer": info.Issuer, "sub": info.Sub})
	h.setPendingLinkCookie(w, r, token, int(oidcPendingLinkTTL.Seconds()))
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
	if err != nil || user == nil || user.OidcSub != nil || !strings.EqualFold(user.Email, pending.Email) || !hasOwnCredential(user) {
		return c.Value, nil, nil
	}
	return c.Value, pending, user
}

func (h *OidcHandler) pendingLinkGone(w http.ResponseWriter, r *http.Request, token string) {
	if token != "" && h.oidcStore != nil {
		_, _ = h.oidcStore.ConsumePendingLink(r.Context(), token)
	}
	h.setPendingLinkCookie(w, r, "", -1)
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
	if pending == nil || h.entryFor(r.Context()).client == nil {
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
			a.recordAuditAsync(r, auditEventOidcLinkFail, user, false, map[string]any{"reason": "invalid_password", "issuer": pending.Issuer, "sub": pending.Sub})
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
			a.recordAuditAsync(r, auditEventOidcLinkFail, user, false, map[string]any{"reason": "invalid_tfa_code", "issuer": pending.Issuer, "sub": pending.Sub})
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
	if !h.linkPending(w, r, token, pending, user) {
		return
	}
	info := &oidc.UserInfo{Sub: pending.Sub, Issuer: pending.Issuer, Email: pending.Email, EmailVerified: true, Groups: pending.Groups,
		Picture: pending.Picture, GivenName: pending.GivenName, FamilyName: pending.FamilyName, IDToken: pending.IDToken}
	if failURL := h.finishOidcSignIn(r, user, info); failURL != "" {
		if a.log != nil {
			a.log.Warn("oidc sign-in after a confirmed link failed", "user_id", user.ID, "fail_url", failURL)
		}
		Error(w, http.StatusForbidden, "Your SSO sign-in is connected, but signing in failed. Sign in with SSO again.")
		return
	}
	if !a.startOidcSession(w, r, user) {
		Error(w, http.StatusInternalServerError, "Your SSO sign-in is connected, but signing in failed. Sign in with SSO again.")
		return
	}
	JSON(w, http.StatusOK, map[string]any{"redirect": loginRedirect(pending.ReturnTo, "/?oidc=success")})
}

// linkPending consumes the pending link and links the SSO identity, answering the request itself when it cannot.
func (h *OidcHandler) linkPending(w http.ResponseWriter, r *http.Request, token string, pending *store.OidcPendingLink, user *models.User) bool {
	ctx := r.Context()
	won, err := h.oidcStore.ConsumePendingLink(ctx, token)
	h.setPendingLinkCookie(w, r, "", -1)
	if err != nil || !won {
		Error(w, http.StatusGone, pendingLinkGoneMessage)
		return false
	}
	if existing, _ := h.users.GetByOidcSub(ctx, pending.Sub); existing != nil && existing.ID != user.ID {
		h.auth.logLoginFailure(r, "sso_link_sub_taken", user.Username, user.ID)
		Error(w, http.StatusConflict, "This SSO identity is already connected to another PatchMon account.")
		return false
	}
	linked, err := h.users.LinkOidcIfUnlinked(ctx, user.ID, pending.Sub, pending.Issuer, strPtr(pending.Picture))
	if err != nil || !linked {
		if h.log != nil {
			h.log.Warn("oidc confirmed link not written", "user_id", user.ID, "error", err)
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

func (h *OidcHandler) auditRelinkUsed(ctx context.Context, user *models.User, info *oidc.UserInfo) {
	if h.auth == nil || h.auth.audit == nil {
		return
	}
	entry := store.AuditEntry{Event: auditEventOidcRelinkUse, ActorUserID: user.ID, TargetUserID: user.ID, RequestID: requestIDFrom(ctx), Success: true,
		Metadata: map[string]any{"issuer": info.Issuer, "sub": info.Sub}}
	if err := h.auth.audit.Record(context.WithoutCancel(ctx), entry); err != nil && h.log != nil {
		h.log.Error("oidc relink audit write failed", "user_id", user.ID, "error", err)
	}
}
