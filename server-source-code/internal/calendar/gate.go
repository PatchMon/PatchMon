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

type ExpansionGate struct {
	mu         sync.Mutex
	max, per   int
	total      int
	byContext  map[string]int
	changed    chan struct{}
	maxRunning int
}

func NewExpansionGate(max, perContext int) *ExpansionGate {
	return &ExpansionGate{max: max, per: perContext, byContext: map[string]int{}, changed: make(chan struct{})}
}

var (
	DefaultExpansionGate = NewExpansionGate(ExpansionSlots, ExpansionSlotsPerContext)
	DefaultBuildGate     = NewExpansionGate(BuildSlots, BuildSlotsPerContext)
)

func (g *ExpansionGate) Acquire(ctx context.Context, contextKey string, wait time.Duration) (func(), error) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		g.mu.Lock()
		if g.total < g.max && g.byContext[contextKey] < g.per {
			g.total++
			g.byContext[contextKey]++
			g.maxRunning = max(g.maxRunning, g.total)
			g.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { g.release(contextKey) }) }, nil
		}
		changed := g.changed
		g.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
			return nil, ErrBusy
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (g *ExpansionGate) release(contextKey string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.total--
	if g.byContext[contextKey]--; g.byContext[contextKey] <= 0 {
		delete(g.byContext, contextKey)
	}
	close(g.changed)
	g.changed = make(chan struct{})
}

func (g *ExpansionGate) MaxRunning() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.maxRunning
}
