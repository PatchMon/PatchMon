package commands

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func setWatchEvery(t *testing.T, d time.Duration) {
	t.Helper()
	old := patchWatchEvery
	patchWatchEvery = d
	t.Cleanup(func() { patchWatchEvery = old })
}

func TestPatchWatchdogStopsASilentRun(t *testing.T) {
	setWatchEvery(t, 5*time.Millisecond)
	wd := newPatchWatchdog(50*time.Millisecond, time.Hour)
	defer wd.Stop()
	select {
	case <-wd.ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("silent run was not stopped")
	}
	err := wd.TimeoutErr()
	if err == nil || !strings.Contains(err.Error(), "no output for 50ms") {
		t.Fatalf("TimeoutErr = %v", err)
	}
}

func TestPatchWatchdogLetsAnActiveRunOutliveTheIdleLimit(t *testing.T) {
	setWatchEvery(t, 5*time.Millisecond)
	wd := newPatchWatchdog(60*time.Millisecond, time.Hour)
	defer wd.Stop()
	end := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(end) {
		wd.Touch()
		time.Sleep(10 * time.Millisecond)
		if wd.ctx.Err() != nil {
			t.Fatalf("a run producing output was stopped: %v", context.Cause(wd.ctx))
		}
	}
	if wd.TimeoutErr() != nil {
		t.Fatal("unexpected timeout")
	}
}

func TestPatchWatchdogEnforcesTheCeiling(t *testing.T) {
	setWatchEvery(t, 5*time.Millisecond)
	wd := newPatchWatchdog(time.Hour, 80*time.Millisecond)
	defer wd.Stop()
	for wd.ctx.Err() == nil {
		wd.Touch()
		time.Sleep(5 * time.Millisecond)
	}
	if err := wd.TimeoutErr(); err == nil || !strings.Contains(err.Error(), "80ms limit") {
		t.Fatalf("TimeoutErr = %v", err)
	}
}

func TestPatchWatchdogInterruptIsNotATimeout(t *testing.T) {
	wd := newPatchWatchdog(time.Hour, time.Hour)
	wd.Interrupt()
	wd.Stop()
	if wd.TimeoutErr() != nil || !errors.Is(wd.ctx.Err(), context.Canceled) {
		t.Fatalf("user stop reported as timeout: %v", wd.TimeoutErr())
	}
	select {
	case <-wd.exited:
	default:
		t.Fatal("watchdog goroutine still running after Stop")
	}
}

func TestPatchIdleLimitCoversTheAptLockWait(t *testing.T) {
	if got := patchIdleLimit(0); got != patchIdleTimeout {
		t.Errorf("no lock wait: %v", got)
	}
	if got := patchIdleLimit(time.Hour); got != time.Hour+patchLockMargin {
		t.Errorf("one hour lock wait: %v", got)
	}
}

func TestHumanDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Minute:      "30 minutes",
		time.Minute:           "1 minute",
		6 * time.Hour:         "6 hours",
		90 * time.Minute:      "90 minutes",
		50 * time.Millisecond: "50ms",
	} {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
