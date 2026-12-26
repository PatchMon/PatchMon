package commands

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"
)

// Limits for Linux, FreeBSD and macOS patch runs. A run is stopped when the
// package manager has been silent for patchIdleTimeout, or when it has run for
// patchMaxDuration. Windows runs use packages.WindowsRunLimit instead.
var (
	patchIdleTimeout = 30 * time.Minute
	patchMaxDuration = 6 * time.Hour
	patchLockMargin  = 10 * time.Minute
	patchWatchEvery  = 30 * time.Second
	patchWatchNow    = time.Now
)

// patchTimeoutError is the reason the agent stopped a patch run on its own.
type patchTimeoutError struct{ msg string }

func (e *patchTimeoutError) Error() string { return e.msg }

// patchIdleLimit is the silence allowed for a run that may first wait lockWait for the apt lock.
func patchIdleLimit(lockWait time.Duration) time.Duration {
	return max(patchIdleTimeout, lockWait+patchLockMargin)
}

// patchWatchdog ends a patch run's context when the run goes quiet for too long or runs too long.
type patchWatchdog struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	last   atomic.Int64
	exited chan struct{}
}

func newPatchWatchdog(idle, ceiling time.Duration) *patchWatchdog {
	ctx, cancel := context.WithCancelCause(context.Background())
	w := &patchWatchdog{ctx: ctx, cancel: cancel, exited: make(chan struct{})}
	w.Touch()
	every := min(patchWatchEvery, max(idle/10, 10*time.Millisecond))
	go w.watch(idle, ceiling, every)
	return w
}

func (w *patchWatchdog) watch(idle, ceiling, every time.Duration) {
	defer close(w.exited)
	tick := time.NewTicker(every)
	defer tick.Stop()
	hard := time.NewTimer(ceiling)
	defer hard.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-hard.C:
			w.cancel(&patchTimeoutError{fmt.Sprintf("Stopped by the agent: the patch run reached its %s limit", humanDuration(ceiling))})
			return
		case <-tick.C:
			if patchWatchNow().Sub(time.Unix(0, w.last.Load())) >= idle {
				w.cancel(&patchTimeoutError{fmt.Sprintf("Stopped by the agent: the package manager produced no output for %s", humanDuration(idle))})
				return
			}
		}
	}
}

// Touch records output from the run.
func (w *patchWatchdog) Touch() { w.last.Store(patchWatchNow().UnixNano()) }

// Running reports whether the run has not been stopped yet.
func (w *patchWatchdog) Running() bool { return w.ctx.Err() == nil }

// Interrupt ends the run's context without a timeout reason, as a user stop does.
func (w *patchWatchdog) Interrupt() { w.cancel(nil) }

// Stop releases the watchdog and waits for its goroutine to exit.
func (w *patchWatchdog) Stop() {
	w.cancel(nil)
	<-w.exited
}

// TimeoutErr returns the reason the watchdog stopped the run, or nil.
func (w *patchWatchdog) TimeoutErr() error {
	var te *patchTimeoutError
	if errors.As(context.Cause(w.ctx), &te) {
		return te
	}
	return nil
}

func humanDuration(d time.Duration) string {
	switch {
	case d >= time.Hour && d%time.Hour == 0:
		return plural(int(d/time.Hour), "hour")
	case d >= time.Minute && d%time.Minute == 0:
		return plural(int(d/time.Minute), "minute")
	}
	return d.String()
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
