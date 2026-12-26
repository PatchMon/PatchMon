//go:build !windows

package commands

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAnInterruptedCommandLeavesNoChildBehind(t *testing.T) {
	restore, kills := patchStepWaitDelay, killsLeftovers
	patchStepWaitDelay, killsLeftovers = 300*time.Millisecond, true
	t.Cleanup(func() { patchStepWaitDelay, killsLeftovers = restore, kills })

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", `(trap "" INT; sleep 60) </dev/null >/dev/null 2>&1 & echo $! > "$1"; wait`, "sh", pidFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var full strings.Builder
	if _, err := runStreamingPatchCmd(newStreamSink(nil, "test-run", &full), cmd); err == nil {
		t.Fatal("an interrupted step reported success")
	}
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	deadline := time.Now().Add(3 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d that ignores SIGINT outlived the interrupted step", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
