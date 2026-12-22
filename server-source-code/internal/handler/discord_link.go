package handler

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const auditEventDiscordLinked = "user_discord_linked"

func linkRefused(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]string{"error": message, "code": code})
}

// mayLink lets a user add Discord, a lasting way in, only after a recent sign-in and with their 2FA code or password if they have one.
// It answers the request itself when they may not.
func (h *DiscordHandler) mayLink(w http.ResponseWriter, r *http.Request, userID string) bool {
	ctx := r.Context()
	sessionID, _ := ctx.Value(middleware.SessionIDKey).(string)
	iat, _ := ctx.Value(middleware.TokenIssuedAtKey).(int64)
	err := store.ErrSessionEnded
	if sessionID != "" {
		err = h.auth.sessions.SessionReauthState(ctx, sessionID, userID, time.Unix(iat, 0))
	}
	switch {
	case errors.Is(err, store.ErrSessionEnded):
		linkRefused(w, http.StatusUnauthorized, "session_ended", "Your session has ended. Sign in again.")
		return false
	case errors.Is(err, store.ErrReauthRequired):
		linkRefused(w, http.StatusForbidden, "reauth_required", "Sign in again to link Discord")
		return false
	case err != nil:
		h.linkUnavailable(w, err)
		return false
	}
	user, err := h.users.GetByID(ctx, userID)
	if err != nil {
		h.linkUnavailable(w, err)
		return false
	}
	if user.DiscordID != nil && *user.DiscordID != "" {
		linkRefused(w, http.StatusConflict, "discord_linked", "Unlink the current Discord account first")
		return false
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		Token           string `json:"token"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &req); err != nil {
			Error(w, http.StatusBadRequest, "Invalid request body")
			return false
		}
	}
	if user.TfaEnabled {
		return h.linkCodeFits(w, r, user, strings.TrimSpace(req.Token))
	}
	return user.PasswordHash == nil || h.linkPasswordFits(w, r, user, strings.TrimSpace(req.CurrentPassword))
}

func (h *DiscordHandler) linkUnavailable(w http.ResponseWriter, err error) {
	if h.log != nil {
		h.log.Error("discord link check failed", "error", err)
	}
	linkRefused(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Discord cannot be linked at the moment. Try again shortly.")
}

func (h *DiscordHandler) linkCodeFits(w http.ResponseWriter, r *http.Request, user *models.User, code string) bool {
	ctx, a := r.Context(), h.auth
	if code == "" {
		linkRefused(w, http.StatusBadRequest, "tfa_required", "Enter the code from your authenticator app")
		return false
	}
	const locked = "Too many failed TFA attempts. Please try again later."
	if a.tfaLockout != nil {
		if is, _ := a.tfaLockout.IsTFALocked(ctx, user.ID); is {
			linkRefused(w, http.StatusTooManyRequests, "rate_limited", locked)
			return false
		}
	}
	ok, err := verifyTfaCode(ctx, a.users, a.tfaReplay, user, code)
	if err != nil {
		h.linkUnavailable(w, err)
		return false
	}
	if ok {
		if a.tfaLockout != nil {
			a.tfaLockout.ClearFailedAttempts(ctx, user.ID)
		}
		return true
	}
	a.logLoginFailure(r, "discord_link_invalid_tfa_code", user.Username, user.ID)
	if a.tfaLockout != nil {
		if _, is := a.tfaLockout.RecordFailedAttempt(ctx, user.ID); is {
			linkRefused(w, http.StatusTooManyRequests, "rate_limited", locked)
			return false
		}
	}
	linkRefused(w, http.StatusBadRequest, "invalid_tfa_code", "Invalid verification code")
	return false
}

func (h *DiscordHandler) linkPasswordFits(w http.ResponseWriter, r *http.Request, user *models.User, password string) bool {
	ctx, a := r.Context(), h.auth
	if password == "" {
		linkRefused(w, http.StatusBadRequest, "password_required", "Enter your current password")
		return false
	}
	who := ""
	if a.loginLockout != nil {
		who = a.loginLockout.Identifier(a.clientIP(r), user.Username)
		if locked, secs := a.loginLockout.IsLocked(ctx, who); locked {
			writeLoginLockedResponse(w, secs)
			return false
		}
	}
	err := loginBcrypt.compare(ctx, strings.TrimSpace(*user.PasswordHash), password)
	if errors.Is(err, errLoginBusy) {
		a.writeLoginBusy(w, r, user.Username)
		return false
	}
	if err == nil {
		if who != "" {
			a.loginLockout.ClearFailedAttempts(ctx, who)
		}
		return true
	}
	a.logLoginFailure(r, "discord_link_invalid_password", user.Username, user.ID)
	if who != "" {
		if _, locked := a.loginLockout.RecordFailedAttempt(ctx, who); locked {
			writeLoginLockedResponse(w, a.lockoutRemaining(ctx, who))
			return false
		}
	}
	linkRefused(w, http.StatusBadRequest, "invalid_password", "Current password is incorrect")
	return false
}

// linkResult is where the browser goes after Discord.
func (h *DiscordHandler) linkResult(err error) string {
	const failed = "/settings/profile?discord_linked=false"
	switch {
	case err == nil:
		return "/settings/profile?discord_linked=true"
	case errors.Is(err, store.ErrDiscordTaken):
		return failed + "&error=already_linked"
	case errors.Is(err, store.ErrDiscordLinked):
		return failed + "&error=unlink_first"
	case errors.Is(err, store.ErrSessionEnded):
		return failed + "&error=session_ended"
	}
	if h.log != nil {
		h.log.Error("discord link failed", "error", err)
	}
	return failed
}
