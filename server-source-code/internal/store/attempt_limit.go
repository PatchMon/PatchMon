package store

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// The scripts take the failed-attempt counter as KEYS[1] and the lockout as KEYS[2].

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

func reserveAttempt(ctx context.Context, rdb *redis.Client, keys []string, maxAttempts int, window time.Duration) (attempt int, allowed bool) {
	n, err := reserveAttemptScript.Run(ctx, rdb, keys, maxAttempts, window.Milliseconds()).Int()
	if err != nil {
		return 0, true
	}
	return n, n > 0
}

func failAttempt(ctx context.Context, rdb *redis.Client, keys []string, attempt, maxAttempts int, lockout time.Duration) (locked bool) {
	if attempt < maxAttempts {
		return false
	}
	n, err := lockAtLimitScript.Run(ctx, rdb, keys, maxAttempts, lockout.Milliseconds(), time.Now().UnixMilli()).Int()
	return err == nil && n == 1
}

func releaseAttempt(ctx context.Context, rdb *redis.Client, keys []string) {
	_ = releaseAttemptScript.Run(ctx, rdb, keys[:1]).Err()
}
