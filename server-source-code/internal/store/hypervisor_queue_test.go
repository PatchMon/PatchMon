package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
)

func TestMatchingQueuesKeepContextsApart(t *testing.T) {
	m := &matchingQueues{queues: map[*database.DB]*matchingQueue{}, atOnce: 1, limit: 2}
	a, b := &database.DB{}, &database.DB{}
	ctx := context.Background()
	leaveA, err := m.enter(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if _, err := m.enter(short, a); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second request of the same context: %v", err)
	}
	leaveB, err := m.enter(ctx, b)
	if err != nil {
		t.Fatalf("another context had to wait: %v", err)
	}
	got := make(chan error, 1)
	go func() {
		leave, err := m.enter(ctx, a)
		if err == nil {
			leave()
		}
		got <- err
	}()
	for full := false; !full; {
		m.mu.Lock()
		full = m.queues[a].in == 2
		m.mu.Unlock()
	}
	if _, err := m.enter(ctx, a); !errors.Is(err, ErrMatchingBusy) {
		t.Errorf("a full queue: %v", err)
	}
	leaveA()
	if err := <-got; err != nil {
		t.Errorf("the one that waited: %v", err)
	}
	leaveB()
	if len(m.queues) != 0 {
		t.Errorf("%d queues left with nobody in them", len(m.queues))
	}
}
