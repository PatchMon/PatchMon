package calendar

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrBusy = errors.New("calendar is busy, try again shortly")

const (
	ExpansionSlots           = 4
	ExpansionSlotsPerContext = 2
	BuildSlots               = 8
	BuildSlotsPerContext     = 4
	defaultExpansionWait     = time.Second
)

type gateWaiter struct {
	key     string
	ready   chan struct{}
	granted bool
}

type ExpansionGate struct {
	mu         sync.Mutex
	max, per   int
	total      int
	byContext  map[string]int
	queues     map[string][]*gateWaiter
	order      []string
	maxRunning int
}

func NewExpansionGate(max, perContext int) *ExpansionGate {
	return &ExpansionGate{max: max, per: perContext, byContext: map[string]int{}, queues: map[string][]*gateWaiter{}}
}

var (
	DefaultExpansionGate = NewExpansionGate(ExpansionSlots, ExpansionSlotsPerContext)
	DefaultBuildGate     = NewExpansionGate(BuildSlots, BuildSlotsPerContext)
)

func (g *ExpansionGate) grantLocked(key string) {
	g.total++
	g.byContext[key]++
	g.maxRunning = max(g.maxRunning, g.total)
}

func (g *ExpansionGate) releaser(key string) func() {
	var once sync.Once
	return func() { once.Do(func() { g.release(key) }) }
}

func (g *ExpansionGate) TryAcquire(contextKey string) (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.total < g.max && g.byContext[contextKey] < g.per && len(g.queues[contextKey]) == 0 {
		g.grantLocked(contextKey)
		return g.releaser(contextKey), true
	}
	return nil, false
}

func (g *ExpansionGate) Acquire(ctx context.Context, contextKey string, wait time.Duration) (func(), error) {
	if release, ok := g.TryAcquire(contextKey); ok {
		return release, nil
	}
	g.mu.Lock()
	w := &gateWaiter{key: contextKey, ready: make(chan struct{})}
	if len(g.queues[contextKey]) == 0 {
		g.order = append(g.order, contextKey)
	}
	g.queues[contextKey] = append(g.queues[contextKey], w)
	g.dispatchLocked()
	g.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	var err error
	select {
	case <-w.ready:
		return g.releaser(contextKey), nil
	case <-timer.C:
		err = ErrBusy
	case <-ctx.Done():
		err = ctx.Err()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if w.granted {
		g.releaseLocked(contextKey)
		return nil, err
	}
	g.removeLocked(w)
	return nil, err
}

func (g *ExpansionGate) removeLocked(w *gateWaiter) {
	q := g.queues[w.key]
	for i, x := range q {
		if x == w {
			q = append(q[:i], q[i+1:]...)
			break
		}
	}
	if len(q) == 0 {
		delete(g.queues, w.key)
		for i, k := range g.order {
			if k == w.key {
				g.order = append(g.order[:i], g.order[i+1:]...)
				break
			}
		}
		return
	}
	g.queues[w.key] = q
}

func (g *ExpansionGate) dispatchLocked() {
	for g.total < g.max {
		picked := -1
		for i, k := range g.order {
			if g.byContext[k] < g.per {
				picked = i
				break
			}
		}
		if picked < 0 {
			return
		}
		key := g.order[picked]
		w := g.queues[key][0]
		g.queues[key] = g.queues[key][1:]
		g.order = append(g.order[:picked], g.order[picked+1:]...)
		if len(g.queues[key]) == 0 {
			delete(g.queues, key)
		} else {
			g.order = append(g.order, key)
		}
		g.grantLocked(key)
		w.granted = true
		close(w.ready)
	}
}

func (g *ExpansionGate) release(contextKey string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.releaseLocked(contextKey)
}

func (g *ExpansionGate) releaseLocked(contextKey string) {
	g.total--
	if g.byContext[contextKey]--; g.byContext[contextKey] <= 0 {
		delete(g.byContext, contextKey)
	}
	g.dispatchLocked()
}

func (g *ExpansionGate) MaxRunning() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.maxRunning
}
