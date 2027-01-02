package store

import (
	"context"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	TfaLockoutPrefix = "tfa:lockout:"
	TfaFailedPrefix  = "tfa:failed:"
)

// TfaLockoutStore manages TFA attempt tracking and lockout in Redis.
// Uses same keys as Node: tfa:lockout:{userID}, tfa:failed:{userID}.
type TfaLockoutStore struct {
	rdb             *hostctx.RedisResolver
	cfgResolver     *hostctx.ConfigResolver
	maxAttempts     int
	lockoutDuration time.Duration
	apart           string
}

// Apart counts under a key of its own with the same limits, so that wrong codes there do not lock the sign-in.
func (s *TfaLockoutStore) Apart(name string) *TfaLockoutStore {
	if s == nil {
		return nil
	}
	own := *s
	own.apart = name + "|"
	return &own
}

// NewTfaLockoutStore creates a TFA lockout store. cfgResolver supplies the
// calling context's thresholds; the passed values are the fallback.
func NewTfaLockoutStore(rdb *hostctx.RedisResolver, cfgResolver *hostctx.ConfigResolver, maxAttempts int, lockoutDurationMinutes int) *TfaLockoutStore {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if lockoutDurationMinutes <= 0 {
		lockoutDurationMinutes = 30
	}
	return &TfaLockoutStore{
		rdb:             rdb,
		cfgResolver:     cfgResolver,
		maxAttempts:     maxAttempts,
		lockoutDuration: time.Duration(lockoutDurationMinutes) * time.Minute,
	}
}

func (s *TfaLockoutStore) limits(ctx context.Context) (int, time.Duration) {
	if rc := s.cfgResolver.Resolve(ctx); rc != nil {
		dur := time.Duration(rc.TfaLockoutDurationMin) * time.Minute
		if rc.MaxTfaAttempts > 0 && dur > 0 {
			return rc.MaxTfaAttempts, dur
		}
	}
	return s.maxAttempts, s.lockoutDuration
}

// IsTFALocked returns whether the user is locked and remaining seconds.
func (s *TfaLockoutStore) IsTFALocked(ctx context.Context, userID string) (locked bool, remainingSec int) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return false, 0
	}
	ttl, err := rdb.TTL(ctx, s.keys(ctx, userID)[1]).Result()
	if err != nil || ttl <= 0 {
		return false, 0
	}
	return true, int(ttl.Seconds())
}

// Reserve counts an attempt before its code is checked, so parallel requests cannot pass the limit together.
// It is refused while the user is locked out or every attempt is taken. Without Redis it is allowed, as attempt 0.
func (s *TfaLockoutStore) Reserve(ctx context.Context, userID string) (attempt int, allowed bool) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return 0, true
	}
	maxAttempts, lockoutDuration := s.limits(ctx)
	return reserveAttempt(ctx, rdb, s.keys(ctx, userID), maxAttempts, lockoutDuration)
}

// Fail reports whether the reserved attempt was the last one allowed, and locks the user out when it was.
// It does not when a sign-in has cleared the count since, as when a right code is sent twice.
func (s *TfaLockoutStore) Fail(ctx context.Context, userID string, attempt int) (locked bool) {
	maxAttempts, lockoutDuration := s.limits(ctx)
	rdb := s.rdb.RDB(ctx)
	return rdb != nil && failAttempt(ctx, rdb, s.keys(ctx, userID), attempt, maxAttempts, lockoutDuration)
}

// Release gives a reserved attempt back when its code could not be checked.
func (s *TfaLockoutStore) Release(ctx context.Context, userID string) {
	if rdb := s.rdb.RDB(ctx); rdb != nil {
		releaseAttempt(ctx, rdb, s.keys(ctx, userID))
	}
}

func (s *TfaLockoutStore) keys(ctx context.Context, userID string) []string {
	userID = s.apart + userID
	return []string{hostctx.TenantKey(ctx, TfaFailedPrefix+userID), hostctx.TenantKey(ctx, TfaLockoutPrefix+userID)}
}

// ClearLockout removes both the failed-attempt counter and any active lockout.
func (s *TfaLockoutStore) ClearLockout(ctx context.Context, userID string) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return
	}
	_ = rdb.Del(ctx, s.keys(ctx, userID)...).Err()
}
