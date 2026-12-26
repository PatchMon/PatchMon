//go:build !windows

package commands

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestActivePatchStepRunsPastTheIdleLimit(t *testing.T) {
	const idle, betweenLines = 150 * time.Millisecond, 100 * time.Millisecond
	var elapsed atomic.Int64
	start, now := time.Now(), patchWatchNow
	patchWatchNow = func() time.Time { return start.Add(time.Duration(elapsed.Load())) }
	t.Cleanup(func() { patchWatchNow = now })
	setWatchEvery(t, 10*time.Millisecond)
	wd := newPatchWatchdog(idle, time.Minute)
	defer wd.Stop()
	acks := t.TempDir()
	lines := 0
	var full strings.Builder
	sink := newStreamSink(nil, "run", &full)
	sink.activity = func() {
		wd.Touch()
		elapsed.Add(int64(betweenLines))
		_ = os.WriteFile(filepath.Join(acks, strconv.Itoa(lines)), nil, 0o600)
		lines++
	}
	_, err := runStreamingPatchStep(wd.ctx, sink, os.Environ(), "sh", "-c",
		`i=0; while [ $i -lt 25 ]; do echo line $i; while [ ! -e "$1/$i" ]; do sleep 0.01; done; i=$((i+1)); done`, "sh", acks)
	if err != nil {
		t.Fatalf("an active step failed after %v: %v (cause %v)", time.Duration(elapsed.Load()), err, wd.TimeoutErr())
	}
	if got := time.Duration(elapsed.Load()); got <= idle {
		t.Fatalf("the step ran for %v, not past the idle limit", got)
	}
	if !strings.Contains(full.String(), "line 24") {
		t.Fatalf("output incomplete: %q", full.String())
	}
}

func TestSilentPatchStepIsStoppedWithItsChildren(t *testing.T) {
	setWatchEvery(t, 10*time.Millisecond)
	restore, kills := patchStepWaitDelay, killsLeftovers
	patchStepWaitDelay, killsLeftovers = 300*time.Millisecond, true
	t.Cleanup(func() { patchStepWaitDelay, killsLeftovers = restore, kills })

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	start, now := time.Now(), patchWatchNow
	patchWatchNow = func() time.Time {
		if b, _ := os.ReadFile(pidFile); len(b) == 0 {
			return start
		}
		return start.Add(time.Hour)
	}
	t.Cleanup(func() { patchWatchNow = now })
	wd := newPatchWatchdog(150*time.Millisecond, time.Minute)
	defer wd.Stop()
	var full strings.Builder
	sink := newStreamSink(nil, "run", &full)
	sink.activity = wd.Touch
	_, err := runStreamingPatchStep(wd.ctx, sink, append(os.Environ(), "PID="+pidFile),
		fakeTool(t, t.TempDir(), "apt-get", `(trap "" INT; sleep 60) </dev/null >/dev/null 2>&1 & echo $! > "$PID"; wait`), "update")
	if err == nil {
		t.Fatal("a silent step reported success")
	}
	if wd.TimeoutErr() == nil {
		t.Fatalf("step ended without a timeout reason: %v", err)
	}
	b, rerr := os.ReadFile(pidFile)
	if rerr != nil {
		t.Fatal(rerr)
	}
	child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	deadline := time.Now().Add(3 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d of the stopped step is still running", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
