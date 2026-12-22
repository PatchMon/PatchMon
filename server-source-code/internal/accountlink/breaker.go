package accountlink

import (
	"sync"
	"time"
)

const (
	breakerFailures = 5
	breakerPause    = 30 * time.Second
	breakerContexts = 3
	breakerIdle     = time.Hour
)

type outcome int

const (
	outcomeAnswered outcome = iota
	outcomeServerError
	outcomeFailed
	outcomeIgnored
)

type breaker struct {
	failures int
	open     bool
	probing  bool
	until    time.Time
	last     time.Time
}

func (b *breaker) blocked(now time.Time) bool {
	return b.open && (b.probing || now.Before(b.until))
}

func (b *breaker) trip(now time.Time) {
	b.open, b.until = true, now.Add(breakerPause)
}

// breakers holds one breaker per failing context and one for the process, which no single customer can open unless it is the only one.
type breakers struct {
	mu       sync.Mutex
	shared   breaker
	failing  map[string]struct{}
	contexts map[string]*breaker
	count    func() int
	now      func() time.Time
}

func newBreakers(count func() int) *breakers {
	return &breakers{failing: map[string]struct{}{}, contexts: map[string]*breaker{}, count: count, now: time.Now}
}

// allow reports whether a call may start. ownBreaker is false for calls made for the whole process.
func (b *breakers) allow(host string, ownBreaker bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	var own *breaker
	if ownBreaker {
		own = b.contexts[host]
	}
	if b.shared.open && !now.Before(b.shared.until) {
		b.resetShared()
	}
	if b.shared.open || (own != nil && own.blocked(now)) {
		return false
	}
	if own != nil {
		own.probing = own.open
	}
	return true
}

func (b *breakers) resetShared() {
	b.shared = breaker{}
	clear(b.failing)
}

func (b *breakers) done(host string, ownBreaker bool, o outcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	own := b.contexts[host]
	if own != nil && ownBreaker {
		own.probing = false
	}
	switch o {
	case outcomeIgnored:
		return
	case outcomeFailed:
		b.shared.failures++
		if len(b.failing) < breakerContexts {
			b.failing[host] = struct{}{}
		}
		if !b.shared.open && b.shared.failures >= breakerFailures && (len(b.failing) >= breakerContexts || (b.count != nil && b.count() == 1)) {
			b.shared.trip(now)
		}
	default:
		b.resetShared()
	}
	if !ownBreaker {
		return
	}
	if o == outcomeAnswered {
		delete(b.contexts, host)
		return
	}
	if own == nil {
		for h, c := range b.contexts {
			if now.Sub(c.last) > breakerIdle {
				delete(b.contexts, h)
			}
		}
		own = &breaker{}
		b.contexts[host] = own
	}
	own.failures++
	own.last = now
	if own.failures >= breakerFailures {
		own.trip(now)
	}
}
