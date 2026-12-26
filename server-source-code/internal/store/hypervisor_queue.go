package store

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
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
	inventoryHosts  = &hostTurns{until: map[hostTurn]time.Time{}}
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

// hostTurns lets each host send one guest list at a time, and the next one MinInventoryGap later whatever became of the
// last. Without it one host could hold every place in inventoryBodies.
type hostTurns struct {
	mu    sync.Mutex
	until map[hostTurn]time.Time
}

type hostTurn struct {
	db     *database.DB
	hostID string
}

// take returns false while the host has a turn, which has no end yet, or had one just now.
func (t *hostTurns) take(k hostTurn, now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if end, had := t.until[k]; had && (end.IsZero() || now.Before(end)) {
		return false
	}
	for other, end := range t.until {
		if !end.IsZero() && !now.Before(end) {
			delete(t.until, other)
		}
	}
	t.until[k] = time.Time{}
	return true
}

func (t *hostTurns) end(k hostTurn, next time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.until[k] = next
}

func (t *hostTurns) giveBack(k hostTurn) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.until, k)
}

// AdmitInventory waits for a place to read a host's guest list into memory. The caller gives it back with leave.
func (s *HypervisorsStore) AdmitInventory(ctx context.Context, hostID string, now time.Time) (leave func(), err error) {
	d := s.db.DB(ctx)
	k := hostTurn{d, hostID}
	if !inventoryHosts.take(k, now) {
		return nil, ErrInventoryTooSoon
	}
	leaveBody, err := inventoryBodies.enter(ctx, d)
	if err != nil {
		inventoryHosts.giveBack(k)
		return nil, err
	}
	return func() {
		leaveBody()
		inventoryHosts.end(k, now.Add(hypervisor.MinInventoryGap))
	}, nil
}
