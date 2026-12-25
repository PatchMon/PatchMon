package store

import (
	"context"
	"errors"
	"sync"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

// ErrMatchingBusy is returned when guest lists or link changes of one context cannot get their turn in time.
var ErrMatchingBusy = errors.New("hypervisor matching is busy")

const (
	maxMatchingWaiting    = 256
	inventoryBodiesAtOnce = 8
)

// matchingQueues lets a few requests per context at a time do one kind of work on guests and links. The rest wait here, before they take
// a connection, so a burst of guest lists leaves the context's pool free. A queue exists only while someone is in it.
type matchingQueues struct {
	mu     sync.Mutex
	queues map[*database.DB]*matchingQueue
	atOnce int
	limit  int
}

type matchingQueue struct {
	turn chan struct{}
	in   int
}

// Keyed by the context's own database, which every alias of the context shares and no other context does.
var (
	linkQueues      = newMatchingQueues(1)
	inventoryQueues = newMatchingQueues(1)
	// Holds back the guest lists themselves: each can be 1 MiB, and is read only once it has a place here.
	inventoryBodies = newMatchingQueues(inventoryBodiesAtOnce)
)

func newMatchingQueues(atOnce int) *matchingQueues {
	return &matchingQueues{queues: map[*database.DB]*matchingQueue{}, atOnce: atOnce, limit: maxMatchingWaiting}
}

func (m *matchingQueues) enter(ctx context.Context, d *database.DB) (leave func(), err error) {
	m.mu.Lock()
	q := m.queues[d]
	if q == nil {
		q = &matchingQueue{turn: make(chan struct{}, m.atOnce)}
		m.queues[d] = q
	}
	if q.in >= m.limit {
		m.mu.Unlock()
		return nil, ErrMatchingBusy
	}
	q.in++
	m.mu.Unlock()
	out := func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if q.in--; q.in == 0 {
			delete(m.queues, d)
		}
	}
	select {
	case q.turn <- struct{}{}:
		return func() {
			<-q.turn
			out()
		}, nil
	case <-ctx.Done():
		out()
		return nil, ctx.Err()
	}
}

// AdmitInventory waits for a place to read a guest list into memory. The caller gives it back with leave.
func (s *HypervisorsStore) AdmitInventory(ctx context.Context) (leave func(), err error) {
	return inventoryBodies.enter(ctx, s.db.DB(ctx))
}
