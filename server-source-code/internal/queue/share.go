package queue

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/hibiken/asynq"
)

const (
	// contextWorkers is how many workers of one pool a context may hold at a time.
	contextWorkers = 4
	// waitingPlaces is how many jobs a pool keeps at hand until a worker is free for them; contextPlaces of them are
	// for one context. They hold no worker.
	waitingPlaces = 400
	contextPlaces = 200
	// sparePlaces take jobs off the queue while every place is in use, so they cannot hide those behind them.
	sparePlaces = 10

	shortestAway = time.Second
	longestAway  = 30 * time.Second
)

// shareWait is how long a job waits at hand for its own context, poolWait for the others.
var (
	shareWait = 2 * time.Second
	poolWait  = 10 * time.Second
)

// waitError returns a job to its queue for a while without using up one of its tries.
type waitError struct {
	reason string
	after  time.Duration
}

func (e *waitError) Error() string { return e.reason + ": " + ErrRetryLater.Error() }
func (e *waitError) Unwrap() error { return ErrRetryLater }

// isFailure keeps a job from using up its tries while it waits for its turn or for the upgrade of its context's database.
func isFailure(err error) bool {
	var wait *waitError
	return err != nil && !errors.As(err, &wait) && !errors.Is(err, hostctx.ErrUpgrading)
}

// triesLeft reports whether a job may go back to its queue; asynq archives one that has none.
func triesLeft(ctx context.Context) bool {
	retried, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)
	return retried < maxRetry
}

type contextShare struct {
	limit, running, waiting int
	// moved is when a job of the context last started or ended, took how long one runs.
	moved time.Time
	took  time.Duration
	// back is when the last job sent away returns.
	back time.Time
}

func (s *contextShare) full() bool { return s.running >= s.limit }

// away gives each job sent away its own time to return, at twice the pace the context works at.
func (s *contextShare) away(now time.Time) time.Duration {
	if !s.full() {
		return shortestAway
	}
	pace := max(s.took, now.Sub(s.moved)) / time.Duration(s.limit)
	if first := now.Add(shortestAway); s.back.Before(first) {
		s.back = first
	}
	s.back = s.back.Add(pace / 2)
	if last := now.Add(longestAway); s.back.After(last) {
		s.back = last
	}
	return s.back.Sub(now)
}

type waitingJob struct {
	of      *contextShare
	started chan struct{}
}

// poolLine hands out a pool's workers in turn, at most contextWorkers of them to one context.
type poolLine struct {
	mu       sync.Mutex
	workers  int
	free     int
	contexts map[string]*contextShare
	line     []*waitingJob
	closing  chan struct{}
}

func newPoolLine(workers int, closing chan struct{}) *poolLine {
	return &poolLine{workers: workers, free: workers, contexts: map[string]*contextShare{}, closing: closing}
}

func (p *poolLine) start(s *contextShare, now time.Time) {
	p.free--
	s.running++
	s.moved = now
}

// enter returns the context's share once the job has a worker, or nil and how long the job stays away.
func (p *poolLine) enter(ctx context.Context, host string) (*contextShare, time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.contexts[host]
	if s == nil {
		s = &contextShare{limit: contextWorkers, moved: time.Now()}
		if host == "" {
			s.limit = p.workers
		}
		p.contexts[host] = s
	}
	now := time.Now()
	if p.free > 0 && s.waiting == 0 && !s.full() {
		p.start(s, now)
		return s, 0
	}
	stuck := s.full() && now.Sub(s.moved) > shareWait
	if stuck || s.waiting >= contextPlaces || len(p.line) >= waitingPlaces {
		return nil, s.away(now)
	}
	job := &waitingJob{of: s, started: make(chan struct{})}
	p.line = append(p.line, job)
	s.waiting++
	for came := now; ; {
		p.mu.Unlock()
		goOn := true
		select {
		case <-job.started:
		case <-time.After(shareWait):
		case <-ctx.Done():
			goOn = false
		case <-p.closing:
			goOn = false
		}
		p.mu.Lock()
		i := slices.Index(p.line, job)
		if i < 0 {
			return s, 0
		}
		now = time.Now()
		if goOn && !s.full() && now.Sub(came) < poolWait {
			continue
		}
		p.line = slices.Delete(p.line, i, i+1)
		s.waiting--
		return nil, s.away(now)
	}
}

func (p *poolLine) leave(s *contextShare, began time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	p.free++
	s.running--
	s.moved = now
	s.took = (3*s.took + now.Sub(began)) / 4
	for i := 0; i < len(p.line) && p.free > 0; {
		job := p.line[i]
		if job.of.full() {
			i++
			continue
		}
		p.line = slices.Delete(p.line, i, i+1)
		job.of.waiting--
		p.start(job.of, now)
		close(job.started)
	}
}

// shareWorkers gives every context its share of a pool's workers. A job on its last try runs over the share, because
// asynq would archive it instead of returning it to its queue.
func shareWorkers(p *poolLine, next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		if !multiContextEnabled() {
			return next.ProcessTask(ctx, t)
		}
		s, away := p.enter(ctx, tenantHostFromPayload(t.Payload()))
		switch {
		case s != nil:
			defer p.leave(s, time.Now())
		case ctx.Err() != nil:
			return ctx.Err()
		case triesLeft(ctx):
			return &waitError{reason: "waiting for other jobs to finish", after: away}
		}
		return next.ProcessTask(ctx, t)
	})
}
