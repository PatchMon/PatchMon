package store

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	TfaLockoutPrefix = "tfa:lockout:"
	TfaFailedPrefix  = "tfa:failed:"
)

var reserveAttemptScript = redis.NewScript(`
if redis.call('EXISTS', KEYS[2]) == 1 or tonumber(redis.call('GET', KEYS[1]) or '0') >= tonumber(ARGV[1]) then
	return 0
end
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) < 0 then
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return n
`)

var lockAtLimitScript = redis.NewScript(`
if tonumber(redis.call('GET', KEYS[1]) or '0') < tonumber(ARGV[1]) then
	return 0
end
redis.call('SET', KEYS[2], ARGV[3], 'PX', ARGV[2])
redis.call('DEL', KEYS[1])
return 1
`)

var releaseAttemptScript = redis.NewScript(`
if tonumber(redis.call('GET', KEYS[1]) or '0') > 0 then
	return redis.call('DECR', KEYS[1])
end
return 0
`)

// TfaLockoutStore manages TFA attempt tracking and lockout in Redis.
// Uses same keys as Node: tfa:lockout:{userID}, tfa:failed:{userID}.
type TfaLockoutStore struct {
	rdb             *hostctx.RedisResolver
	cfgResolver     *hostctx.ConfigResolver
	maxAttempts     int
	lockoutDuration time.Duration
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
	key := hostctx.TenantKey(ctx, TfaLockoutPrefix+userID)
	ttl, err := rdb.TTL(ctx, key).Result()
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
	n, err := reserveAttemptScript.Run(ctx, rdb, s.keys(ctx, userID), maxAttempts, lockoutDuration.Milliseconds()).Int()
	if err != nil {
		return 0, true
	}
	return n, n > 0
}

// Fail reports whether the reserved attempt was the last one allowed, and locks the user out when it was.
// It does not when a sign-in has cleared the count since, as when a right code is sent twice.
func (s *TfaLockoutStore) Fail(ctx context.Context, userID string, attempt int) (locked bool) {
	maxAttempts, lockoutDuration := s.limits(ctx)
	rdb := s.rdb.RDB(ctx)
	if rdb == nil || attempt < maxAttempts {
		return false
	}
	n, err := lockAtLimitScript.Run(ctx, rdb, s.keys(ctx, userID), maxAttempts, lockoutDuration.Milliseconds(), time.Now().UnixMilli()).Int()
	return err == nil && n == 1
}

// Release gives a reserved attempt back when its code could not be checked.
func (s *TfaLockoutStore) Release(ctx context.Context, userID string) {
	if rdb := s.rdb.RDB(ctx); rdb != nil {
		_ = releaseAttemptScript.Run(ctx, rdb, s.keys(ctx, userID)[:1]).Err()
	}
}

func (s *TfaLockoutStore) keys(ctx context.Context, userID string) []string {
	return []string{hostctx.TenantKey(ctx, TfaFailedPrefix+userID), hostctx.TenantKey(ctx, TfaLockoutPrefix+userID)}
}

// ClearLockout removes both the failed-attempt counter and any active lockout.
func (s *TfaLockoutStore) ClearLockout(ctx context.Context, userID string) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return
	}
	_ = rdb.Del(ctx, hostctx.TenantKey(ctx, TfaFailedPrefix+userID), hostctx.TenantKey(ctx, TfaLockoutPrefix+userID)).Err()
}
