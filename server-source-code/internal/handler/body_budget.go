package handler

import (
	"context"
	"errors"
	"math"
	"runtime/debug"
	"sync"
)

var errServerBusy = errors.New("too many large requests at once")

// How many requests may wait for memory at the same time, for one context and on a server with a single context.
const (
	maxBodyWaiters       = 100
	maxBodyWaitersSingle = 1000
)

// bodyBudget bounds the memory that agent requests hold at once, for the process and for each context, so that one context can take half of it
// at most. Requests that do not fit wait their turn, oldest first.
type bodyBudget struct {
	limit int64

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
	granted chan struct{}
}

func newBodyBudget(limit int64) *bodyBudget {
	return &bodyBudget{limit: limit, contexts: map[string]*bodyUse{}}
}

// memoryShare is one part of GOMEMLIMIT within low and high, or low without a GOMEMLIMIT.
func memoryShare(part, low, high int64) int64 {
	limit := debug.SetMemoryLimit(-1)
	if limit == math.MaxInt64 {
		return low
	}
	return min(max(limit/part, low), high)
}

// share is what one context may hold. A server with a single context has no key and shares with nobody.
func (b *bodyBudget) share(key string) int64 {
	if key == "" {
		return b.limit
	}
	return b.limit / 2
}

// acquire waits until size bytes are free for the context, or returns errServerBusy when ctx ends first.
func (b *bodyBudget) acquire(ctx context.Context, key string, size int64) (release func(), err error) {
	w := &bodyWaiter{key: key, size: min(size, b.share(key)), granted: make(chan struct{})}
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
		for i := range b.waiting {
			if b.waiting[i] == w {
				b.waiting = append(b.waiting[:i], b.waiting[i+1:]...)
				break
			}
		}
	}
	if use.used == 0 && use.waiting == 0 {
		delete(b.contexts, w.key)
	}
	b.grant()
}

// grant lets waiting requests in, oldest first. One that waits for its own context's share holds back only that context.
func (b *bodyBudget) grant() {
	kept := b.waiting[:0]
	full := false
	var held map[string]bool
	for _, w := range b.waiting {
		use := b.contexts[w.key]
		switch {
		case full || held[w.key]:
			kept = append(kept, w)
		case use.used+w.size > b.share(w.key):
			if held == nil {
				held = map[string]bool{}
			}
			held[w.key] = true
			kept = append(kept, w)
		case b.used+w.size > b.limit:
			full = true
			kept = append(kept, w)
		default:
			b.used += w.size
			use.used += w.size
			use.waiting--
			close(w.granted)
		}
	}
	clear(b.waiting[len(kept):])
	b.waiting = kept
}
