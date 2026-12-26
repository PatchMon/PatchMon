package queue

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/hibiken/asynq"
)

const (
	// contextWorkers is how many workers of one pool a context may hold at a time.
	contextWorkers   = 4
	contextSlotWait  = 100 * time.Millisecond
	contextBusyDelay = time.Second
)

// errContextBusy returns a job to its queue without using up one of its tries.
var errContextBusy = fmt.Errorf("waiting for other jobs to finish: %w", ErrRetryLater)

// isFailure keeps a job from using up its retries while it waits for its context's share of the workers or for the upgrade
// of its context's database.
func isFailure(err error) bool {
	return err != nil && !errors.Is(err, errContextBusy) && !errors.Is(err, hostctx.ErrUpgrading)
}

type contextShare struct {
	slots chan struct{}
	mu    sync.Mutex
	moved time.Time
}

func (s *contextShare) move() {
	s.mu.Lock()
	s.moved = time.Now()
	s.mu.Unlock()
}

// take waits for a slot only while the context's jobs keep moving, so jobs behind stuck ones are passed over at once.
func (s *contextShare) take() bool {
	select {
	case s.slots <- struct{}{}:
		s.move()
		return true
	default:
	}
	s.mu.Lock()
	wait := contextSlotWait - time.Since(s.moved)
	s.mu.Unlock()
	if wait <= 0 {
		return false
	}
	select {
	case s.slots <- struct{}{}:
		s.move()
		return true
	case <-time.After(wait):
		return false
	}
}

func (s *contextShare) give() {
	<-s.slots
	s.move()
}

// shareWorkers gives every context its share of a pool's workers. A job over the share goes back to its queue; one on
// its last try runs, because asynq would archive it instead.
func shareWorkers(next asynq.Handler) asynq.Handler {
	var mu sync.Mutex
	shares := map[string]*contextShare{}
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		host := tenantHostFromPayload(t.Payload())
		if host == "" {
			return next.ProcessTask(ctx, t)
		}
		mu.Lock()
		s := shares[host]
		if s == nil {
			s = &contextShare{slots: make(chan struct{}, contextWorkers)}
			shares[host] = s
		}
		mu.Unlock()
		if s.take() {
			defer s.give()
			return next.ProcessTask(ctx, t)
		}
		retried, _ := asynq.GetRetryCount(ctx)
		if maxRetry, _ := asynq.GetMaxRetry(ctx); retried < maxRetry {
			return errContextBusy
		}
		return next.ProcessTask(ctx, t)
	})
}
