package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	LoginLockoutPrefix = "login:lockout:"
	LoginFailedPrefix  = "login:failed:"
)

// LoginLockoutStore manages login attempt tracking and lockout in Redis.
// Uses identifier = IP + username to avoid cross-user lockout while still
// limiting by IP for distributed attacks.
type LoginLockoutStore struct {
	rdb             *hostctx.RedisResolver
	cfgResolver     *hostctx.ConfigResolver
	maxAttempts     int
	lockoutDuration time.Duration
}

// NewLoginLockoutStore creates a login lockout store. cfgResolver supplies the
// calling context's thresholds; the passed values are the fallback.
func NewLoginLockoutStore(rdb *hostctx.RedisResolver, cfgResolver *hostctx.ConfigResolver, maxAttempts int, lockoutDurationMinutes int) *LoginLockoutStore {
	if maxAttempts <= 0 {
		maxAttempts = 5
	}
	if lockoutDurationMinutes <= 0 {
		lockoutDurationMinutes = 15
	}
	return &LoginLockoutStore{
		rdb:             rdb,
		cfgResolver:     cfgResolver,
		maxAttempts:     maxAttempts,
		lockoutDuration: time.Duration(lockoutDurationMinutes) * time.Minute,
	}
}

func (s *LoginLockoutStore) limits(ctx context.Context) (int, time.Duration) {
	if rc := s.cfgResolver.Resolve(ctx); rc != nil {
		dur := time.Duration(rc.LockoutDurationMin) * time.Minute
		if rc.MaxLoginAttempts > 0 && dur > 0 {
			return rc.MaxLoginAttempts, dur
		}
	}
	return s.maxAttempts, s.lockoutDuration
}

// Identifier returns the lockout key identifier (IP + hashed username).
//
// The username is hashed rather than embedded, because a failed attempt for a
// username that does not exist still creates a Redis key: interpolating the raw
// value would let an unauthenticated caller store a key as large as the request
// body limit allows. It is lowercased and trimmed first because the user lookup
// matches with LOWER(), so admin/Admin/ADMIN are one account and must share one
// counter rather than getting a fresh allowance each.
func (s *LoginLockoutStore) Identifier(clientIP, username string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	return clientIP + "|" + hex.EncodeToString(sum[:16])
}

// IsLocked returns whether the identifier is locked and remaining seconds.
func (s *LoginLockoutStore) IsLocked(ctx context.Context, identifier string) (locked bool, remainingSec int) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return false, 0
	}
	key := hostctx.TenantKey(ctx, LoginLockoutPrefix+identifier)
	ttl, err := rdb.TTL(ctx, key).Result()
	if err != nil || ttl <= 0 {
		return false, 0
	}
	return true, int(ttl.Seconds())
}

// Reserve counts an attempt before its password is checked, so parallel requests cannot pass the limit together.
// It is refused while the identifier is locked out or every attempt is taken. Without Redis it is allowed, as attempt 0.
func (s *LoginLockoutStore) Reserve(ctx context.Context, identifier string) (attempt int, allowed bool) {
	rdb := s.rdb.RDB(ctx)
	if rdb == nil {
		return 0, true
	}
	maxAttempts, lockoutDuration := s.limits(ctx)
	return reserveAttempt(ctx, rdb, s.keys(ctx, identifier), maxAttempts, lockoutDuration)
}

// Fail reports whether the reserved attempt was the last one allowed, and locks the identifier out when it was.
// It does not when a sign-in has cleared the count since, as when a right password is sent twice.
func (s *LoginLockoutStore) Fail(ctx context.Context, identifier string, attempt int) (locked bool) {
	maxAttempts, lockoutDuration := s.limits(ctx)
	rdb := s.rdb.RDB(ctx)
	return rdb != nil && failAttempt(ctx, rdb, s.keys(ctx, identifier), attempt, maxAttempts, lockoutDuration)
}

// Release gives a reserved attempt back when it did not guess a password wrongly.
func (s *LoginLockoutStore) Release(ctx context.Context, identifier string) {
	if rdb := s.rdb.RDB(ctx); rdb != nil {
		releaseAttempt(ctx, rdb, s.keys(ctx, identifier))
	}
}

// ClearLockout removes the failed-attempt counter and any lockout, once the password is proven.
func (s *LoginLockoutStore) ClearLockout(ctx context.Context, identifier string) {
	if rdb := s.rdb.RDB(ctx); rdb != nil {
		_ = rdb.Del(ctx, s.keys(ctx, identifier)...).Err()
	}
}

func (s *LoginLockoutStore) keys(ctx context.Context, identifier string) []string {
	return []string{hostctx.TenantKey(ctx, LoginFailedPrefix+identifier), hostctx.TenantKey(ctx, LoginLockoutPrefix+identifier)}
}
