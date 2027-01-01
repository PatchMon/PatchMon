package msp

import (
	"context"
	"sync"

	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
)

// A request holds one connection at most, so clientRunning and reportsRunning together must stay below clientPoolMaxConns to leave some for other clients.
const (
	clientRunning = 3
	clientWaiting = 20
)

// turns shares a pool fairly between clients.
type turns struct {
	mu      sync.Mutex
	clients map[string]*clientTurns
}

type clientTurns struct {
	running  chan struct{}
	requests int
}

func (t *turns) enter(ctx context.Context, clientID string) (leave func(), err error) {
	t.mu.Lock()
	c := t.clients[clientID]
	if c == nil {
		c = &clientTurns{running: make(chan struct{}, clientRunning)}
		if t.clients == nil {
			t.clients = map[string]*clientTurns{}
		}
		t.clients[clientID] = c
	}
	if c.requests >= clientRunning+clientWaiting {
		t.mu.Unlock()
		return nil, clientscope.ErrBusy
	}
	c.requests++
	t.mu.Unlock()

	gone := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if c.requests--; c.requests == 0 {
			delete(t.clients, clientID)
		}
	}
	select {
	case c.running <- struct{}{}:
		return func() { <-c.running; gone() }, nil
	case <-ctx.Done():
		gone()
		return nil, ctx.Err()
	}
}
