package handler

import (
	"context"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
)

type tfaCheck struct {
	ok       bool
	refused  bool // the code was not checked: the user is locked out or every attempt is taken
	locked   bool // this wrong code was the last one allowed
	attempts int
}

// checkTfaCode is the only caller of verifyTfaCode: the attempt has to be reserved before the code is checked.
func checkTfaCode(ctx context.Context, users *store.UsersStore, replay *store.TfaReplayStore, lockout *store.TfaLockoutStore, user *models.User, token string) (tfaCheck, error) {
	if lockout == nil {
		ok, err := verifyTfaCode(ctx, users, replay, user, token)
		return tfaCheck{ok: ok}, err
	}
	attempt, allowed := lockout.Reserve(ctx, user.ID)
	if !allowed {
		return tfaCheck{refused: true}, nil
	}
	ok, err := verifyTfaCode(ctx, users, replay, user, token)
	after := context.WithoutCancel(ctx)
	switch {
	case err != nil:
		lockout.Release(after, user.ID)
		return tfaCheck{}, err
	case ok:
		lockout.ClearFailedAttempts(after, user.ID)
		return tfaCheck{ok: true}, nil
	}
	return tfaCheck{locked: lockout.Fail(after, user.ID, attempt), attempts: attempt}, nil
}

// verifyTfaCode accepts a TOTP code once per step or consumes a backup code atomically.
func verifyTfaCode(ctx context.Context, users *store.UsersStore, replay *store.TfaReplayStore, user *models.User, token string) (bool, error) {
	token = strings.ToUpper(strings.TrimSpace(token))
	if len(token) != 6 || !util.TokenRegex.MatchString(token) {
		return false, nil
	}
	if user.TfaSecret != nil {
		if step, ok := util.MatchTOTPStep(strings.TrimSpace(*user.TfaSecret), token, util.TOTPWindow, time.Now()); ok {
			return replay.MarkUsed(ctx, user.ID, step)
		}
	}
	codes := user.TfaBackupCodes
	for range 3 {
		if codes == nil {
			return false, nil
		}
		hashed := util.ParseBackupCodesJSON(codes)
		ok, idx := util.VerifyBackupCode(token, hashed)
		if !ok {
			return false, nil
		}
		remaining := util.EncodeBackupCodesJSON(append(hashed[:idx:idx], hashed[idx+1:]...))
		consumed, err := users.ConsumeTfaBackupCode(ctx, user.ID, *codes, remaining)
		if err != nil || consumed {
			return consumed, err
		}
		fresh, err := users.GetByID(ctx, user.ID)
		if err != nil {
			return false, err
		}
		codes = fresh.TfaBackupCodes
	}
	return false, nil
}

// WithTfaReplay wires single-use TOTP enforcement.
func (h *AuthHandler) WithTfaReplay(r *store.TfaReplayStore) *AuthHandler {
	h.tfaReplay = r
	return h
}
