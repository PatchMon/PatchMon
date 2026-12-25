package handler

import (
	"context"
	"net/http"
)

// loginAttempt is one password check against the sign-in lockout. After reserve, exactly one of fail, release and succeed must
// settle it, or the attempt stays used up until the lockout time has passed.
type loginAttempt struct {
	h          *AuthHandler
	ctx        context.Context
	identifier string
	number     int
}

func (h *AuthHandler) loginAttempt(r *http.Request, username string) *loginAttempt {
	a := &loginAttempt{h: h, ctx: r.Context()}
	if h.loginLockout != nil {
		a.identifier = h.loginLockout.Identifier(h.clientIP(r), username)
	}
	return a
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
		writeLoginLockedResponse(w, a.h.lockoutRemaining(a.ctx, a.identifier))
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
