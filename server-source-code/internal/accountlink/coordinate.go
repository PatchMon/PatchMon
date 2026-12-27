package accountlink

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/redis/go-redis/v9"
)

const (
	keyDisabled   = "acctlink:disabled"
	keyRegister   = "acctlink:wait:register"
	keyReregister = "acctlink:reregistered"
	keyProve      = "acctlink:wait:prove"
	keyLockServer = "acctlink:lock:server"
	keyLockUser   = "acctlink:lock:user:"
	keyLockRead   = "acctlink:lock:billing:"
	keyGrant      = "acctlink:wait:grant:"

	lockTTL  = 30 * time.Second
	lockPoll = 100 * time.Millisecond

	defaultHoldBack = 30 * time.Second
)

// shared runs fn once per context and key, detached from the caller so a closed browser does not end it for the others.
// A caller waits at most wait and holds no database connection meanwhile.
func shared[T any](ctx context.Context, s *Service, key string, wait time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	ch := s.flight.DoChan(hostctx.TenantHostKey(ctx)+"|"+hostctx.Identity(ctx)+"|"+key, func() (v any, err error) {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workLimit)
		defer cancel()
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("account link: panic: %v", p)
				s.log.Error("account link work panicked", "work", key, "panic", p)
			}
		}()
		return fn(wctx)
	})
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case r := <-ch:
		v, _ := r.Val.(T)
		return v, r.Err
	case <-t.C:
		return zero, ErrUnavailable
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

var unlockScript = redis.NewScript(`if redis.call("GET", KEYS[1]) == ARGV[1] then return redis.call("DEL", KEYS[1]) end return 0`)

func (s *Service) lock(ctx context.Context, key string) (func(), error) {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return nil, ErrUnavailable
	}
	key = hostctx.TenantKey(ctx, key)
	owner := rand.Text()
	deadline := time.Now().Add(waitLimit)
	for {
		ok, err := rdb.SetNX(ctx, key, owner, lockTTL).Result()
		if err != nil {
			return nil, ErrUnavailable
		}
		if ok {
			return func() {
				uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer cancel()
				unlockScript.Run(uctx, rdb, []string{key}, owner)
			}, nil
		}
		if time.Now().After(deadline) {
			return nil, ErrUnavailable
		}
		select {
		case <-ctx.Done():
			return nil, ErrUnavailable
		case <-time.After(lockPoll):
		}
	}
}

// claim takes a one-off marker and reports whether this caller got it. Without Redis nobody does.
func (s *Service) claim(ctx context.Context, key string, ttl time.Duration) bool {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return false
	}
	ok, err := rdb.SetNX(ctx, hostctx.TenantKey(ctx, key), "1", ttl).Result()
	return err == nil && ok
}

func (s *Service) paused(ctx context.Context, key string) bool {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return true
	}
	n, err := rdb.Exists(ctx, hostctx.TenantKey(ctx, key)).Result()
	return err != nil || n > 0
}

func (s *Service) pause(ctx context.Context, key string, d time.Duration) {
	if rdb := s.rdb(ctx); rdb != nil {
		rdb.Set(context.WithoutCancel(ctx), hostctx.TenantKey(ctx, key), "1", d)
	}
}

// heldBack returns the portal's earlier refusal while the time it asked this grant to wait has not passed.
func (s *Service) heldBack(ctx context.Context, grantID string) error {
	rdb := s.rdb(ctx)
	if rdb == nil {
		return nil
	}
	key := hostctx.TenantKey(ctx, keyGrant+grantID)
	code, err := rdb.Get(ctx, key).Result()
	if err != nil {
		return nil
	}
	left, err := rdb.PTTL(ctx, key).Result()
	if err != nil || left <= 0 {
		return nil
	}
	return &APIError{Status: http.StatusTooManyRequests, Code: code, RetryAfter: left}
}

func (s *Service) holdBack(ctx context.Context, grantID string, err error) {
	var ae *APIError
	if !errors.As(err, &ae) || (ae.Code != codeRateLimited && ae.Code != codeTemporarilyUnavail) {
		return
	}
	d := ae.RetryAfter
	if d <= 0 {
		d = defaultHoldBack
	}
	if rdb := s.rdb(ctx); rdb != nil {
		rdb.Set(context.WithoutCancel(ctx), hostctx.TenantKey(ctx, keyGrant+grantID), ae.Code, d)
	}
}

// metaCache holds the portal's /meta answer for the whole process; it says nothing about a customer.
type metaCache struct {
	mu    sync.Mutex
	value metaAnswer
	known bool
	next  time.Time
}

func (s *Service) recheckMeta() {
	s.meta.mu.Lock()
	defer s.meta.mu.Unlock()
	s.meta.next = time.Time{}
}

func (s *Service) portalMeta(ctx context.Context) (metaAnswer, bool) {
	return s.portalMetaWithin(ctx, metaWaitLimit)
}

func (s *Service) portalMetaWithin(ctx context.Context, wait time.Duration) (metaAnswer, bool) {
	s.meta.mu.Lock()
	value, known, due := s.meta.value, s.meta.known, !s.now().Before(s.meta.next)
	s.meta.mu.Unlock()
	if !due {
		return value, known
	}
	ch := s.flight.DoChan("meta", func() (any, error) {
		mctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
		defer cancel()
		m, err := s.client.meta(mctx)
		if hasCode(err, codeLinkDisabled) {
			m, err = metaAnswer{}, nil
		}
		s.meta.mu.Lock()
		defer s.meta.mu.Unlock()
		if err != nil {
			s.meta.next = s.now().Add(metaRetry)
			return nil, err
		}
		s.meta.value, s.meta.known, s.meta.next = m, true, s.now().Add(metaFresh)
		return nil, nil
	})
	if known {
		return value, true
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
	}
	s.meta.mu.Lock()
	defer s.meta.mu.Unlock()
	return s.meta.value, s.meta.known
}
