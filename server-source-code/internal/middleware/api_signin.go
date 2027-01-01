package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	apiFailedWindow     = 5 * time.Minute
	apiFailedPerKey     = 60
	apiFailedPerAddress = 300
	// apiKnownFor is how long a credential that signed in from an address is not counted there.
	apiKnownFor = 24 * time.Hour
)

// signInLimit limits failed sign-ins of the scoped API per address and key, and per address. A sign-in is counted before the secret
// is checked and taken off again when it was right. While Redis is away the counts are kept in memory.
type signInLimit struct {
	redis *hostctx.RedisResolver
	local localCounts
}

// signInCounts is where the counts of a request are kept.
type signInCounts interface {
	add(ctx context.Context, key string) (int64, time.Duration, error)
	remove(ctx context.Context, key string) error
	mark(ctx context.Context, key string) error
	marked(ctx context.Context, key string) (bool, error)
}

type redisCounts struct{ c *redis.Client }

func (r redisCounts) add(ctx context.Context, key string) (int64, time.Duration, error) {
	return rateLimitHit(ctx, r.c, key, int(apiFailedWindow.Milliseconds()))
}

var uncountScript = redis.NewScript(`if redis.call('EXISTS', KEYS[1]) == 1 then return redis.call('DECR', KEYS[1]) end return 0`)

func (r redisCounts) remove(ctx context.Context, key string) error {
	return uncountScript.Run(ctx, r.c, []string{key}).Err()
}

func (r redisCounts) mark(ctx context.Context, key string) error {
	return r.c.Set(ctx, key, "1", apiKnownFor).Err()
}

func (r redisCounts) marked(ctx context.Context, key string) (bool, error) {
	n, err := r.c.Exists(ctx, key).Result()
	return n > 0, err
}

// localCounts is signInCounts in the memory of this process, apart for each context.
type localCounts struct {
	mu sync.Mutex
	of map[string]map[string]localCount
}

type localCount struct {
	n     int64
	until time.Time
}

// maxLocalCounts is the most entries of one context.
const maxLocalCounts = 5000

var errLocalCountsFull = errors.New("too many addresses failed to sign in")

// counts returns the live entries of ctx's context. The caller holds the lock.
func (l *localCounts) counts(ctx context.Context, room bool) map[string]localCount {
	name := hostctx.TenantHostKey(ctx)
	now := time.Now()
	if room {
		for other, counts := range l.of {
			for k, c := range counts {
				if now.After(c.until) {
					delete(counts, k)
				}
			}
			if len(counts) == 0 {
				delete(l.of, other)
			}
		}
	}
	if l.of == nil {
		l.of = map[string]map[string]localCount{}
	}
	if l.of[name] == nil {
		l.of[name] = map[string]localCount{}
	}
	return l.of[name]
}

func (l *localCounts) add(ctx context.Context, key string) (int64, time.Duration, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	counts := l.counts(ctx, false)
	c, ok := counts[key]
	if !ok || now.After(c.until) {
		if len(counts) >= maxLocalCounts {
			if counts = l.counts(ctx, true); len(counts) >= maxLocalCounts {
				return 0, 0, errLocalCountsFull
			}
		}
		c = localCount{until: now.Add(apiFailedWindow)}
	}
	c.n++
	counts[key] = c
	return c.n, time.Until(c.until), nil
}

func (l *localCounts) remove(ctx context.Context, key string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	counts := l.counts(ctx, false)
	if c, ok := counts[key]; ok {
		if c.n--; c.n <= 0 {
			delete(counts, key)
		} else {
			counts[key] = c
		}
	}
	return nil
}

func (l *localCounts) mark(ctx context.Context, key string) error {
	_, _, err := l.add(ctx, key)
	return err
}

func (l *localCounts) marked(ctx context.Context, key string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	c, ok := l.counts(ctx, false)[key]
	return ok && time.Now().Before(c.until), nil
}

// signInAddress is the address that failed sign-ins are counted for: one IPv4 address, or the /64 network of an IPv6 address.
func signInAddress(r *http.Request) string {
	ip := rateLimitClientIP(r)
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}
	network, err := addr.Prefix(64)
	if err != nil {
		return ip
	}
	return network.String()
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

// allow counts a sign-in before its secret is checked. It answers the request and returns nil when there were too many failed ones.
// The caller calls the function it returns when the credential may sign in, or when it could not be checked.
func (l *signInLimit) allow(w http.ResponseWriter, r *http.Request, key, secret string) (checked func(right bool)) {
	ctx := r.Context()
	address := signInAddress(r)
	name := func(kind, of string) string { return hostctx.TenantKey(ctx, "ratelimit:api-failed:"+kind+":"+of) }
	perKey, perAddress := name("key", address+":"+shortHash(key)), name("address", address)
	good := name("good", address+":"+shortHash(key+":"+secret))

	var counts signInCounts = &l.local
	if l.redis != nil && l.redis.RDB(ctx) != nil {
		counts = redisCounts{l.redis.RDB(ctx)}
	}
	known, err := counts.marked(ctx, good)
	if err != nil {
		counts = &l.local
		known, _ = counts.marked(ctx, good)
	}
	if known {
		return func(bool) {}
	}
	over, wait := false, time.Duration(0)
	var added []string
	// The address first: one that is over its limit gets no more entries for the keys it tries.
	for _, c := range []struct {
		key  string
		most int64
	}{{perAddress, apiFailedPerAddress}, {perKey, apiFailedPerKey}} {
		n, left, err := counts.add(ctx, c.key)
		if err != nil && counts != signInCounts(&l.local) {
			counts = &l.local
			n, left, err = counts.add(ctx, c.key)
		}
		if err == nil {
			added = append(added, c.key)
		}
		if err != nil || n > c.most {
			over, wait = true, left
			break
		}
	}
	uncount := func(ctx context.Context) {
		for _, key := range added {
			_ = counts.remove(ctx, key)
		}
	}
	checked = func(right bool) {
		done := context.WithoutCancel(ctx)
		if right {
			_ = counts.mark(done, good)
		}
		uncount(done)
	}
	if over {
		tooManyRequests(w, wait, apiFailedWindow)
		return nil
	}
	return checked
}
