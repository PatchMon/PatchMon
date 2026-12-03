//go:build !windows

package commands

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestActivePatchStepRunsPastTheIdleLimit(t *testing.T) {
	setWatchEvery(t, 10*time.Millisecond)
	wd := newPatchWatchdog(150*time.Millisecond, time.Minute)
	defer wd.Stop()
	var full strings.Builder
	sink := newStreamSink(nil, "run", &full)
	sink.activity = wd.Touch
	start := time.Now()
	_, err := runStreamingPatchStep(wd.ctx, sink, os.Environ(), "sh", "-c", `i=0; while [ $i -lt 25 ]; do echo line $i; sleep 0.03; i=$((i+1)); done`)
	if err != nil {
		t.Fatalf("an active step failed after %v: %v (cause %v)", time.Since(start), err, wd.TimeoutErr())
	}
	if !strings.Contains(full.String(), "line 24") {
		t.Fatalf("output incomplete: %q", full.String())
	}
}

func TestSilentPatchStepIsStoppedWithItsChildren(t *testing.T) {
	setWatchEvery(t, 10*time.Millisecond)
	restore := patchStepWaitDelay
	patchStepWaitDelay = 300 * time.Millisecond
	t.Cleanup(func() { patchStepWaitDelay = restore })

	wd := newPatchWatchdog(150*time.Millisecond, time.Minute)
	defer wd.Stop()
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	var full strings.Builder
	sink := newStreamSink(nil, "run", &full)
	sink.activity = wd.Touch
	_, err := runStreamingPatchStep(wd.ctx, sink, os.Environ(), "sh", "-c", `trap "" INT; (trap "" INT; sleep 60) </dev/null >/dev/null 2>&1 & echo $! > "$1"; wait`, "sh", pidFile)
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
