package queue

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/hibiken/asynq"
)

const (
	// contextWorkers is how many workers of one pool a context may hold at a time, lastTryWorkers how many more its jobs
	// without a try left may.
	contextWorkers = 4
	lastTryWorkers = 2
	// waitingPlaces is how many jobs a pool keeps at hand until a worker is free for them; contextPlaces of them are
	// for one context. They hold no worker.
	waitingPlaces = 400
	contextPlaces = 200
	// sparePlaces take jobs off the queue while every place is in use, so they cannot hide those behind them.
	sparePlaces = 10

	shortestAway = time.Second
	longestAway  = 30 * time.Second
)

// shareWait is how long a job waits at hand for its own context, poolWait for the others. A job without a try left waits
// until it has a worker.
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

type job struct {
	host, queue string
	// key is the same for copies of a job that is queued again and again and gets one try each time.
	key string
	// canReturn is false on the last try: asynq would archive the job instead of returning it to its queue.
	canReturn bool

	of      *contextShare
	started chan struct{}
}

func newJob(ctx context.Context, t *asynq.Task) *job {
	j := &job{host: tenantHostFromPayload(t.Payload()), canReturn: triesLeft(ctx), started: make(chan struct{})}
	j.queue, _ = asynq.GetQueueName(ctx)
	if maxRetry, ok := asynq.GetMaxRetry(ctx); ok && maxRetry == 0 {
		j.key = t.Type() + " " + string(t.Payload())
	}
	return j
}

func (j *job) mayStart() bool {
	if j.canReturn {
		return !j.of.full()
	}
	return j.of.running < j.of.limit+lastTryWorkers
}

var (
	errSameJobWaits = errors.New("a copy of the job already waits")
	errStopping     = errors.New("the server is stopping")
)

// poolLine hands out a pool's workers in turn, at most contextWorkers of them to one context. No job runs without one.
type poolLine struct {
	mu       sync.Mutex
	workers  int
	free     int
	weights  map[string]int
	contexts map[string]*contextShare
	line     []*job
	closing  chan struct{}
}

func newPoolLine(workers int, weights map[string]int, closing chan struct{}) *poolLine {
	return &poolLine{workers: workers, free: workers, weights: weights, contexts: map[string]*contextShare{}, closing: closing}
}

func (p *poolLine) stopping() bool {
	select {
	case <-p.closing:
		return true
	default:
		return false
	}
}

func (p *poolLine) start(j *job, now time.Time) {
	p.free--
	j.of.running++
	j.of.moved = now
}

// enter returns nil once the job has a worker, and otherwise why it is not to run.
func (p *poolLine) enter(ctx context.Context, j *job) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.contexts[j.host]
	if s == nil {
		s = &contextShare{limit: contextWorkers, moved: time.Now()}
		if j.host == "" {
			s.limit = p.workers
		}
		p.contexts[j.host] = s
	}
	j.of = s
	now := time.Now()
	if p.free > 0 && j.mayStart() && !p.stopping() {
		p.start(j, now)
		return nil
	}
	busy := func() error { return &waitError{reason: "waiting for other jobs to finish", after: s.away(now)} }
	if j.canReturn {
		stuck := s.full() && now.Sub(s.moved) > shareWait
		if stuck || s.waiting >= contextPlaces || len(p.line) >= waitingPlaces {
			return busy()
		}
	} else if j.key != "" && slices.ContainsFunc(p.line, func(other *job) bool { return other.key == j.key }) {
		return errSameJobWaits
	}
	p.line = append(p.line, j)
	s.waiting++
	for came := now; ; {
		p.mu.Unlock()
		err := p.wait(ctx, j)
		p.mu.Lock()
		i := slices.Index(p.line, j)
		if i < 0 {
			return nil
		}
		now = time.Now()
		if err == nil && (!j.canReturn || !s.full() && now.Sub(came) < poolWait) {
			continue
		}
		p.line = slices.Delete(p.line, i, i+1)
		s.waiting--
		if j.canReturn {
			return busy()
		}
		return err
	}
}

// wait ends without an error when the job was started or it is time to look again. While the server stops, a job that
// cannot return to its queue is held until asynq puts it back, which does not use up its try.
func (p *poolLine) wait(ctx context.Context, j *job) error {
	select {
	case <-j.started:
		return nil
	case <-time.After(shareWait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-p.closing:
	}
	if !j.canReturn {
		select {
		case <-j.started:
			return nil
		case <-ctx.Done():
		}
	}
	return errStopping
}

// next picks the first job of a queue that may start, and among the queues by their weight, as asynq does.
func (p *poolLine) next() int {
	pick, total := -1, 0
	seen := map[string]bool{}
	for i, j := range p.line {
		if seen[j.queue] || !j.mayStart() {
			continue
		}
		seen[j.queue] = true
		weight := max(p.weights[j.queue], 1)
		total += weight
		if rand.IntN(total) < weight {
			pick = i
		}
	}
	return pick
}

func (p *poolLine) leave(j *job, began time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	s := j.of
	p.free++
	s.running--
	s.moved = now
	s.took = (3*s.took + now.Sub(began)) / 4
	for p.free > 0 && !p.stopping() {
		i := p.next()
		if i < 0 {
			return
		}
		started := p.line[i]
		p.line = slices.Delete(p.line, i, i+1)
		started.of.waiting--
		p.start(started, now)
		close(started.started)
	}
}

// shareWorkers gives every context its share of a pool's workers.
func shareWorkers(p *poolLine, next asynq.Handler) asynq.Handler {
	return asynq.HandlerFunc(func(ctx context.Context, t *asynq.Task) error {
		if !multiContextEnabled() {
			return next.ProcessTask(ctx, t)
		}
		j := newJob(ctx, t)
		if err := p.enter(ctx, j); errors.Is(err, errSameJobWaits) {
			return nil
		} else if err != nil {
			return err
		}
		defer p.leave(j, time.Now())
		if err := ctx.Err(); err != nil {
			return err
		}
		return next.ProcessTask(ctx, t)
	})
}
