package accountlink

import (
	"sync"
	"time"
)

const (
	breakerFailures = 5
	breakerPause    = 30 * time.Second
)

type outcome int

const (
	outcomeAnswered outcome = iota
	outcomeFailed
	outcomeIgnored
)

type breaker struct {
	mu       sync.Mutex
	failures int
	until    time.Time
	probing  bool
	now      func() time.Time
}

func newBreaker() *breaker { return &breaker{now: time.Now} }

func (b *breaker) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures < breakerFailures {
		return true
	}
	if b.probing || b.now().Before(b.until) {
		return false
	}
	b.probing = true
	return true
}

func (b *breaker) done(o outcome) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probing = false
	switch o {
	case outcomeAnswered:
		b.failures = 0
	case outcomeFailed:
		b.failures++
		if b.failures >= breakerFailures {
			b.until = b.now().Add(breakerPause)
		}
	}
}
