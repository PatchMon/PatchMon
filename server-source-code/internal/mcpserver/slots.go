package mcpserver

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
)

const (
	slotWait        = 8 * time.Second
	maxContextCalls = 10
	maxUserQueue    = 20
	maxContextQueue = 50
)

var errBusy = errors.New("PatchMon is busy with other assistant calls. This call did nothing; wait a few seconds and try again, with fewer calls at the same time")

// callSlots limits the tool calls that run at the same time. Each holds at most one database connection.
type callSlots struct {
	wait     time.Duration
	limits   func(connections int) (all, perUser int)
	mu       sync.Mutex
	contexts map[string]*contextSlots
}

type contextSlots struct {
	held  int
	all   *semaphore.Weighted
	users map[string]*userSlots
}

type userSlots struct {
	held int
	own  *semaphore.Weighted
}

// slotLimits leaves half of a context's connections, and at least two if it has them, to everything else.
func slotLimits(connections int) (all, perUser int) {
	all = min(max(connections-max(connections/2, 2), 1), maxContextCalls)
	return all, (all + 1) / 2
}

// enter waits for a place in ctx's context and returns the function that gives it back.
func (s *callSlots) enter(ctx context.Context, connections int, userID string) (func(), error) {
	key := hostctx.TenantHostKey(ctx)
	all, perUser := s.limits(connections)
	s.mu.Lock()
	c := s.contexts[key]
	if c == nil {
		c = &contextSlots{all: semaphore.NewWeighted(int64(all)), users: map[string]*userSlots{}}
		if s.contexts == nil {
			s.contexts = map[string]*contextSlots{}
		}
		s.contexts[key] = c
	}
	u := c.users[userID]
	if u == nil {
		u = &userSlots{own: semaphore.NewWeighted(int64(perUser))}
	}
	if c.held >= all+maxContextQueue || u.held >= perUser+maxUserQueue {
		s.mu.Unlock()
		return nil, errBusy
	}
	c.users[userID] = u
	c.held++
	u.held++
	s.mu.Unlock()

	forget := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if u.held--; u.held == 0 {
			delete(c.users, userID)
		}
		if c.held--; c.held == 0 {
			delete(s.contexts, key)
		}
	}
	waitCtx, cancel := context.WithTimeout(ctx, s.wait)
	defer cancel()
	if u.own.Acquire(waitCtx, 1) != nil {
		forget()
		return nil, errBusy
	}
	if c.all.Acquire(waitCtx, 1) != nil {
		u.own.Release(1)
		forget()
		return nil, errBusy
	}
	return func() {
		c.all.Release(1)
		u.own.Release(1)
		forget()
	}, nil
}
