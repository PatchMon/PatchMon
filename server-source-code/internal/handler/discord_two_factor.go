package handler

import (
	"net/http"
	"net/url"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const (
	pendingTfaCookie     = "patchmon_pending_tfa"
	pendingTfaCookiePath = "/api/v1/auth/verify-tfa"
)

// pendingTfaCookieName has the __Host- prefix on https, so a sibling subdomain cannot set the cookie. Browsers
// accept that prefix only with Secure, Path=/ and no Domain.
func pendingTfaCookieName(r *http.Request) string {
	if isSecureRequest(r) {
		return "__Host-" + pendingTfaCookie
	}
	return pendingTfaCookie
}

func setPendingTfaCookie(w http.ResponseWriter, r *http.Request, ticket string, maxAge int) {
	secure, path := isSecureRequest(r), pendingTfaCookiePath
	if secure {
		path = "/"
	}
	http.SetCookie(w, &http.Cookie{Name: pendingTfaCookieName(r), Value: ticket, Path: path, MaxAge: maxAge,
		HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode})
}

// CompleteDiscordLogin signs the user in after Discord has identified them, or sends them to the
// two-factor step when their account has it on and this device is not trusted.
func (h *AuthHandler) CompleteDiscordLogin(w http.ResponseWriter, r *http.Request, user *models.User, returnTo string) {
	if user.TfaEnabled {
		td := h.hasValidDeviceTrust(r, user.ID)
		if td == nil {
			h.startDiscordTfa(w, r, user, returnTo)
			return
		}
		if err := h.trustedDevices.TouchLastUsed(r.Context(), td.ID); err != nil && h.log != nil {
			h.log.Debug("trusted device touch failed", "id", td.ID, "error", err)
		}
	}
	if _, err := h.startSSOSession(w, r, user, store.PendingLoginDiscord); err != nil {
		http.Redirect(w, r, "/login?error=Authentication+failed", http.StatusFound)
		return
	}
	http.Redirect(w, r, loginRedirect(returnTo, "/?discord=success"), http.StatusFound)
}

func (h *AuthHandler) startDiscordTfa(w http.ResponseWriter, r *http.Request, user *models.User, returnTo string) {
	const failed = "/login?error=Unable+to+start+two-factor+verification"
	if h.pendingLogin == nil {
		if h.log != nil {
			h.log.Error("auth: pending-login store not configured, cannot start TFA")
		}
		http.Redirect(w, r, failed, http.StatusFound)
		return
	}
	ticket, err := h.pendingLogin.CreateDiscord(r.Context(), user)
	if err != nil {
		if h.log != nil {
			h.log.Error("auth: failed to issue pending-login ticket", "user_id", user.ID, "method", store.PendingLoginDiscord, "error", err)
		}
		http.Redirect(w, r, failed, http.StatusFound)
		return
	}
	if h.log != nil {
		h.log.Info("discord accepted, two-factor pending", h.loginAttrs(r, user)...)
	}
	setPendingTfaCookie(w, r, ticket, int(store.PendingLoginTTL.Seconds()))
	q := url.Values{"tfa": {store.PendingLoginDiscord}}
	if to := safeReturnTo(returnTo); to != "" {
		q.Set("return_to", to)
	}
	http.Redirect(w, r, "/login?"+q.Encode(), http.StatusFound)
}
