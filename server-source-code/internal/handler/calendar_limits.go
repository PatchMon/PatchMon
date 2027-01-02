package handler

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/calendar"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/redis/go-redis/v9"
)

const (
	expansionsPerContextMinute = 600
	expansionCountTimeout      = 500 * time.Millisecond
	expansionCountMaxInFlight  = 16
	expansionRedisBackoff      = 5 * time.Second
	calendarWriteSlots         = 32
	calendarWriteSlotsReserve  = 4
	calendarWriteSlotsPerCtx   = 8
	calendarWriteSlotsPerKey   = 2
	writeProgressTimeout       = 5 * time.Second
	writeProgressChunk         = 16 << 10
)

func (h *CalendarHandler) admitExpansion(ctx context.Context) error {
	key := hostctx.TenantKey(ctx, "ratelimit:context:calendar-expansion")
	n := localExpansions.hit(key, time.Now(), time.Minute)
	if rdb := hostctx.RedisFromContext(ctx); rdb != nil {
		if shared, ok := sharedExpansionCount(ctx, rdb, key); ok {
			n = max(n, shared)
		}
	}
	if n > expansionsPerContextMinute {
		return calendar.ErrBusy
	}
	return nil
}

var (
	expansionCountsInFlight atomic.Int64
	expansionRedisFailedAt  atomic.Int64
)

func sharedExpansionCount(ctx context.Context, rdb *redis.Client, key string) (int64, bool) {
	if since := time.Now().UnixNano() - expansionRedisFailedAt.Load(); since >= 0 && since < int64(expansionRedisBackoff) {
		return 0, false
	}
	if expansionCountsInFlight.Add(1) > expansionCountMaxInFlight {
		expansionCountsInFlight.Add(-1)
		return 0, false
	}
	type result struct {
		n   int64
		err error
	}
	ch := make(chan result, 1)
	go func() {
		defer expansionCountsInFlight.Add(-1)
		n, err := middleware.RateLimitHit(context.WithoutCancel(ctx), rdb, key, time.Minute)
		ch <- result{n, err}
	}()
	t := time.NewTimer(expansionCountTimeout)
	defer t.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			expansionRedisFailedAt.Store(time.Now().UnixNano())
		}
		return r.n, r.err == nil
	case <-t.C:
		expansionRedisFailedAt.Store(time.Now().UnixNano())
		return 0, false
	}
}

var localExpansions = newWindowCounter(time.Minute)

type windowCount struct {
	start time.Time
	n     int64
}

type windowCounter struct {
	mu    sync.Mutex
	m     map[string]*windowCount
	prune sync.Once
	every time.Duration
}

func newWindowCounter(every time.Duration) *windowCounter {
	return &windowCounter{m: map[string]*windowCount{}, every: every}
}

func (c *windowCounter) hit(key string, now time.Time, window time.Duration) int64 {
	c.prune.Do(func() {
		go func() {
			t := time.NewTicker(c.every)
			defer t.Stop()
			for range t.C {
				c.pruneBefore(time.Now().Add(-window))
			}
		}()
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.m[key]
	if w == nil || now.Sub(w.start) >= window {
		w = &windowCount{start: now}
		c.m[key] = w
	}
	w.n++
	return w.n
}

func (c *windowCounter) pruneBefore(cutoff time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.m {
		if !v.start.After(cutoff) {
			delete(c.m, k)
		}
	}
}

var responseWrites = newWriteSlots(calendarWriteSlots, calendarWriteSlotsReserve, calendarWriteSlotsPerCtx, calendarWriteSlotsPerKey)

type writeSlots struct {
	mu                             sync.Mutex
	total, reserve, perCtx, perKey int
	inUse                          int
	held                           map[string]int
	keys                           map[string]int
}

func newWriteSlots(total, reserve, perCtx, perKey int) *writeSlots {
	return &writeSlots{total: total, reserve: reserve, perCtx: perCtx, perKey: perKey, held: map[string]int{}, keys: map[string]int{}}
}

func (s *writeSlots) tryAcquire(ctxKey, key string) (func(), bool) {
	key = ctxKey + "|" + key
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.inUse >= s.total, s.held[ctxKey] >= s.perCtx, s.keys[key] >= s.perKey:
		return nil, false
	case s.inUse >= s.total-s.reserve && s.held[ctxKey] >= 2:
		return nil, false
	}
	s.inUse++
	s.held[ctxKey]++
	s.keys[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.inUse--
			if s.held[ctxKey]--; s.held[ctxKey] <= 0 {
				delete(s.held, ctxKey)
			}
			if s.keys[key]--; s.keys[key] <= 0 {
				delete(s.keys, key)
			}
		})
	}, true
}

type progressWriter struct {
	http.ResponseWriter
	rc       *http.ResponseController
	deadline time.Time
	armed    bool
}

func (h *CalendarHandler) progressWriter(w http.ResponseWriter, events int) (http.ResponseWriter, func()) {
	limit := h.writeTimeout + time.Duration(events*approxEventBytes/writeBytesPerSecond)*time.Second
	pw := &progressWriter{ResponseWriter: w, rc: http.NewResponseController(w), deadline: time.Now().Add(min(limit, maxCalendarWriteTimeout))}
	pw.arm()
	return pw, func() {
		if pw.armed {
			_ = pw.rc.SetWriteDeadline(time.Time{})
		}
	}
}

func (p *progressWriter) arm() {
	d := time.Now().Add(writeProgressTimeout)
	if d.After(p.deadline) {
		d = p.deadline
	}
	p.armed = p.rc.SetWriteDeadline(d) == nil
}

func (p *progressWriter) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		chunk := b[:min(len(b), writeProgressChunk)]
		if p.armed {
			p.arm()
		}
		n, err := p.ResponseWriter.Write(chunk)
		written += n
		if err != nil {
			return written, err
		}
		b = b[n:]
	}
	return written, nil
}

func (p *progressWriter) Unwrap() http.ResponseWriter { return p.ResponseWriter }
