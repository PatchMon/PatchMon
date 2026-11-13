package mcpserver

import (
	"context"
	"errors"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"golang.org/x/sync/singleflight"
)

const (
	cimdNegativeTTL   = 5 * time.Minute
	cimdFetchBudget   = 30
	cimdContextBudget = 10
	cimdBudgetWindow  = time.Minute
	cimdFailurePrune  = 256
	errBudgetExceeded = "client metadata fetch budget exhausted"
)

type cimdFailure struct {
	err   error
	until time.Time
}

type cimdWindow struct {
	start time.Time
	spent int
}

func (w *cimdWindow) available(now time.Time, limit int) bool {
	if now.Sub(w.start) >= cimdBudgetWindow {
		w.start, w.spent = now, 0
	}
	return w.spent < limit
}

type cimdCache struct {
	mu       sync.Mutex
	failures map[string]cimdFailure
	global   cimdWindow
	contexts map[string]*cimdWindow
	group    singleflight.Group
}

type cimdFetched struct {
	client Client
	ttl    time.Duration
}

func (c *cimdCache) failure(id string, now time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f, ok := c.failures[id]; ok && now.Before(f.until) {
		return f.err
	}
	return nil
}

func (c *cimdCache) remember(id string, err error, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures == nil {
		c.failures = map[string]cimdFailure{}
	}
	if len(c.failures) >= cimdFailurePrune {
		for k, f := range c.failures {
			if !now.Before(f.until) {
				delete(c.failures, k)
			}
		}
	}
	c.failures[id] = cimdFailure{err: err, until: now.Add(cimdNegativeTTL)}
}

func (c *cimdCache) spend(contextKey string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.contexts == nil {
		c.contexts = map[string]*cimdWindow{}
	}
	w := c.contexts[contextKey]
	if w == nil {
		w = &cimdWindow{}
		c.contexts[contextKey] = w
	}
	if !w.available(now, cimdContextBudget) || !c.global.available(now, cimdFetchBudget) {
		return false
	}
	w.spent++
	c.global.spent++
	return true
}

func (s *Server) cachedClientMetadata(ctx context.Context, id string) (Client, time.Duration, error) {
	if err := s.cimdCache.failure(id, time.Now()); err != nil {
		return Client{}, 0, err
	}
	v, err, _ := s.cimdCache.group.Do(id, func() (any, error) {
		if err := s.cimdCache.failure(id, time.Now()); err != nil {
			return nil, err
		}
		if !s.cimdCache.spend(hostctx.TenantHostKey(ctx), time.Now()) {
			return nil, transient(errors.New(errBudgetExceeded))
		}
		c, ttl, err := s.fetchClientMetadata(context.WithoutCancel(ctx), id)
		if err != nil {
			s.cimdCache.remember(id, err, time.Now())
			return nil, err
		}
		return cimdFetched{client: c, ttl: ttl}, nil
	})
	if err != nil {
		return Client{}, 0, err
	}
	f := v.(cimdFetched)
	return f.client, f.ttl, nil
}
