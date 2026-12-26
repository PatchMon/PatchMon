package handler

import (
	"context"
	"errors"
	"math"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

var errServerBusy = errors.New("too many large requests at once")

// How many requests may wait for memory at the same time, for one context and on a server with a single context.
const (
	maxBodyWaiters       = 100
	maxBodyWaitersSingle = 1000
)

// bodyBudget bounds the memory that agent requests hold at once, for the process and for each context, so that one context can take half of it
// at most. A single request may take more, up to three quarters, when its context holds nothing else. Requests that do not fit wait their
// turn: the context that holds least goes first, and its oldest request.
type bodyBudget struct {
	limit int64
	// wait and slow replace agentBodyWait and agentBodySlow when they are set.
	wait, slow time.Duration

	mu       sync.Mutex
	used     int64
	contexts map[string]*bodyUse
	waiting  []*bodyWaiter
}

type bodyUse struct {
	used    int64
	waiting int
}

type bodyWaiter struct {
	key     string
	size    int64
	since   time.Time
	granted chan struct{}
}

func newBodyBudget(limit int64) *bodyBudget {
	return &bodyBudget{limit: limit, contexts: map[string]*bodyUse{}}
}

// memoryUnit is a sixteenth of GOMEMLIMIT, which counts as 256 MiB at least and 2 GiB at most.
func memoryUnit() int64 {
	limit := debug.SetMemoryLimit(-1)
	if limit == math.MaxInt64 {
		limit = 0
	}
	return min(max(limit, 256<<20), 2<<30) / 16
}

// share is what one context may hold. A server with a single context has no key and shares with nobody.
func (b *bodyBudget) share(key string) int64 {
	if key == "" {
		return b.limit
	}
	return b.limit / 2
}

func (b *bodyBudget) fitsShare(w *bodyWaiter) bool {
	used := b.contexts[w.key].used
	return used == 0 || used+w.size <= b.share(w.key)
}

// acquire waits until size bytes are free for the context, or returns errServerBusy when ctx ends first.
func (b *bodyBudget) acquire(ctx context.Context, key string, size int64) (release func(), err error) {
	w := &bodyWaiter{key: key, size: min(size, max(b.share(key), b.limit*3/4)), since: time.Now(), granted: make(chan struct{})}
	b.mu.Lock()
	use := b.contexts[key]
	if use == nil {
		use = &bodyUse{}
		b.contexts[key] = use
	}
	if use.waiting >= maxBodyWaiters && (key != "" || use.waiting >= maxBodyWaitersSingle) {
		b.mu.Unlock()
		return nil, errServerBusy
	}
	use.waiting++
	b.waiting = append(b.waiting, w)
	b.grant()
	b.mu.Unlock()

	release = sync.OnceFunc(func() { b.giveBack(w) })
	select {
	case <-w.granted:
		return release, nil
	default:
	}
	select {
	case <-w.granted:
		return release, nil
	case <-ctx.Done():
		release()
		return nil, errServerBusy
	}
}

func (b *bodyBudget) giveBack(w *bodyWaiter) {
	b.mu.Lock()
	defer b.mu.Unlock()
	use := b.contexts[w.key]
	select {
	case <-w.granted:
		b.used -= w.size
		use.used -= w.size
	default:
		use.waiting--
		b.waiting = slices.DeleteFunc(b.waiting, func(other *bodyWaiter) bool { return other == w })
	}
	if use.used == 0 && use.waiting == 0 {
		delete(b.contexts, w.key)
	}
	b.grant()
}

// grant lets waiting requests in. One that waits for its own context's share holds back only that context.
func (b *bodyBudget) grant() {
	for len(b.waiting) > 0 {
		next := -1
		var least int64
		seen := map[string]bool{}
		for i, w := range b.waiting {
			if seen[w.key] {
				continue
			}
			seen[w.key] = true
			if used := b.contexts[w.key].used; b.fitsShare(w) && (next < 0 || used < least) {
				next, least = i, used
			}
		}
		if next < 0 || b.used+b.waiting[next].size > b.limit {
			return
		}
		w := b.waiting[next]
		b.waiting = slices.Delete(b.waiting, next, next+1)
		use := b.contexts[w.key]
		b.used += w.size
		use.used += w.size
		use.waiting--
		close(w.granted)
	}
}

// wanted says whether a request that could use what the context holds has waited for that long already.
func (b *bodyBudget) wanted(key string, waited time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.ContainsFunc(b.waiting, func(w *bodyWaiter) bool {
		return time.Since(w.since) >= waited && (w.key == key || b.fitsShare(w))
	})
}

// giveWay calls cut once both the holder and a request that could use its place have taken that long. stop ends that and says whether cut
// was called.
func (b *bodyBudget) giveWay(key string, after time.Duration, cut func()) (stop func() bool) {
	var mu sync.Mutex
	var stopped, wasCut bool
	var t *time.Timer
	mu.Lock()
	defer mu.Unlock()
	t = time.AfterFunc(after, func() {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case stopped:
		case b.wanted(key, after):
			wasCut = true
			cut()
		default:
			t.Reset(100 * time.Millisecond)
		}
	})
	return func() bool {
		mu.Lock()
		defer mu.Unlock()
		stopped = true
		t.Stop()
		return wasCut
	}
}
