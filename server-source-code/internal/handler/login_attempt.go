package handler

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// loginAttempt is one password check against the sign-in lockout. After reserve, exactly one of fail, release and succeed must
// settle it, or the attempt stays used up until the lockout time has passed.
type loginAttempt struct {
	h          *AuthHandler
	ctx        context.Context
	identifier string
	number     int
	refuse     func(w http.ResponseWriter, retryAfter int)
}

func (h *AuthHandler) loginAttempt(r *http.Request, username string) *loginAttempt {
	a := &loginAttempt{h: h, ctx: r.Context(), refuse: writeLoginLockedResponse}
	if h.loginLockout != nil {
		a.identifier = h.loginLockout.Identifier(h.clientIP(r), username)
	}
	return a
}

func ownPasswordKey(userID string) string { return "own-password|" + userID }

// clearOwnPasswordCount is only for an administrator who has just given another user a new password. Anything the user can do alone,
// such as ending sessions, must not clear the count, or a stolen session could start it again.
func (h *AuthHandler) clearOwnPasswordCount(ctx context.Context, userID string) {
	if h != nil && h.loginLockout != nil {
		countAttempt(ctx, func(ctx context.Context) { h.loginLockout.ClearLockout(ctx, ownPasswordKey(userID)) })
	}
}

// checkOwnPassword checks the password a signed-in user confirms an action with. When it could not check it, or this wrong one was the
// last allowed, it answers itself. The count is per user and apart from the sign-in count, so a stolen session cannot stop its
// owner from signing in.
func (h *AuthHandler) checkOwnPassword(w http.ResponseWriter, r *http.Request, user *models.User, password string) (right, answered bool) {
	a := &loginAttempt{h: h, ctx: r.Context(), refuse: writePasswordLockedResponse}
	if h != nil && h.loginLockout != nil {
		a.identifier = ownPasswordKey(user.ID)
	}
	if allowed, retryAfter := a.reserve(); !allowed {
		writePasswordLockedResponse(w, retryAfter)
		return false, true
	}
	err := loginBcrypt.compare(r.Context(), strings.TrimSpace(*user.PasswordHash), password)
	if errors.Is(err, errLoginBusy) {
		a.release()
		w.Header().Set("Retry-After", "5")
		Error(w, http.StatusServiceUnavailable, "The server is busy checking passwords. Try again shortly.")
		return false, true
	}
	if err != nil {
		if h != nil {
			h.logLoginFailure(r, "own_password_invalid", user.Username, user.ID)
		}
		return false, a.fail(w)
	}
	a.succeed()
	return true, false
}

func writePasswordLockedResponse(w http.ResponseWriter, retryAfter int) {
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	JSON(w, http.StatusTooManyRequests, map[string]any{"error": "Too many wrong passwords. Try again later.", "code": "password_locked", "remaining_seconds": retryAfter})
}

func (a *loginAttempt) lockedOut() (locked bool, retryAfter int) {
	if a.identifier == "" {
		return false, 0
	}
	return a.h.loginLockout.IsLocked(a.ctx, a.identifier)
}

// reserve must come before the password is checked. It is refused while the caller is locked out, and while the checks
// already running are all the attempts the caller has left.
func (a *loginAttempt) reserve() (allowed bool, retryAfter int) {
	if a.identifier == "" {
		return true, 0
	}
	countAttempt(a.ctx, func(ctx context.Context) { a.number, allowed = a.h.loginLockout.Reserve(ctx, a.identifier) })
	if !allowed {
		return false, a.h.lockoutRemaining(a.ctx, a.identifier)
	}
	return true, 0
}

// fail uses the attempt up. When it was the last one it answers 429 itself and reports true.
func (a *loginAttempt) fail(w http.ResponseWriter) (locked bool) {
	if a.identifier == "" {
		return false
	}
	countAttempt(a.ctx, func(ctx context.Context) { locked = a.h.loginLockout.Fail(ctx, a.identifier, a.number) })
	if locked {
		a.refuse(w, a.h.lockoutRemaining(a.ctx, a.identifier))
	}
	return locked
}

// release gives the attempt back when it was not a wrong guess.
func (a *loginAttempt) release() {
	if a.number > 0 {
		a.number = 0
		countAttempt(a.ctx, func(ctx context.Context) { a.h.loginLockout.Release(ctx, a.identifier) })
	}
}

func (a *loginAttempt) succeed() {
	if a.identifier != "" {
		countAttempt(a.ctx, func(ctx context.Context) { a.h.loginLockout.ClearLockout(ctx, a.identifier) })
	}
}
