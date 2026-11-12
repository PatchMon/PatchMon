// Package procgroup tracks commands that run in their own process group, which
// launchd does not kill with the agent, so the agent's stop path can kill them.
package procgroup

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Tracker holds the cancel func of every command that is still running.
type Tracker struct {
	mu       sync.Mutex
	stopping bool
	next     int
	cancels  map[int]context.CancelFunc
}

// NewTracker returns an empty Tracker.
func NewTracker() *Tracker {
	return &Tracker{cancels: map[int]context.CancelFunc{}}
}

// ErrStopping is returned by work abandoned because the agent is stopping.
var ErrStopping = errors.New("the agent is stopping")

// Default is the tracker the agent's stop hook stops.
var Default = NewTracker()

// Track returns a context for one command, cancelled by Stop, and a release
// func the caller runs once the command has been waited on. After Stop the
// context is already cancelled, so the command is refused.
func (t *Tracker) Track(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	t.mu.Lock()
	if t.stopping {
		t.mu.Unlock()
		cancel()
		return ctx, func() {}
	}
	id := t.next
	t.next++
	t.cancels[id] = cancel
	t.mu.Unlock()
	release := func() {
		t.mu.Lock()
		delete(t.cancels, id)
		t.mu.Unlock()
		cancel()
	}
	context.AfterFunc(ctx, release)
	return ctx, release
}

// Len reports how many commands are tracked.
func (t *Tracker) Len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.cancels)
}

// Stop cancels every tracked command, refuses new ones, and waits grace when
// any were running so their Cancel funcs can kill the groups.
func (t *Tracker) Stop(grace time.Duration) {
	t.mu.Lock()
	t.stopping = true
	cancels := make([]context.CancelFunc, 0, len(t.cancels))
	for _, c := range t.cancels {
		cancels = append(cancels, c)
	}
	t.mu.Unlock()
	if len(cancels) == 0 {
		return
	}
	for _, c := range cancels {
		c()
	}
	time.Sleep(grace)
}

// Stopping reports whether Stop has run.
func (t *Tracker) Stopping() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopping
}

// StopAll stops Default. The agent calls it when it is stopped.
func StopAll() { Default.Stop(500 * time.Millisecond) }

// Stopping reports whether StopAll has run, so a caller that replaced Cancel
// can kill instead of interrupt.
func Stopping() bool { return Default.Stopping() }
