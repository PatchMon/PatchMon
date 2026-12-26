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

// stubbornChild is a script with a child that ignores the interrupt. The child writes its process ID to $PID only after
// that, so whoever has read the ID can interrupt the script. The script itself goes on until it is interrupted.
func stubbornChild(seconds string) string {
	return `sh -c 'trap "" INT; echo $$ > "$PID.new"; mv "$PID.new" "$PID"; exec sleep ` + seconds + `' </dev/null >/dev/null 2>&1 &
wait
sleep 60`
}

func TestAnInterruptedCommandLeavesNoChildBehind(t *testing.T) {
	restore, kills := patchStepWaitDelay, killsLeftovers
	patchStepWaitDelay, killsLeftovers = 300*time.Millisecond, true
	t.Cleanup(func() { patchStepWaitDelay, killsLeftovers = restore, kills })

	pidFile := filepath.Join(t.TempDir(), "child.pid")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for b, _ := os.ReadFile(pidFile); len(b) == 0 && ctx.Err() == nil; b, _ = os.ReadFile(pidFile) {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	cmd := exec.CommandContext(ctx, fakeTool(t, t.TempDir(), "apt-get", stubbornChild("60")), "update")
	cmd.Env = append(os.Environ(), "PID="+pidFile)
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
	deadline := time.Now().Add(20 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d that ignores SIGINT outlived the interrupted step", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAGroupThatWasEmptyIsNeverSignalled(t *testing.T) {
	shortStepWait(t)
	other := exec.Command("sleep", "60")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { defer close(ended); _ = other.Wait() }()
	t.Cleanup(func() { _ = other.Process.Kill(); <-ended })
	if !waitForLeftovers(packageWork(), false, other, newStreamSink(nil, "run", new(strings.Builder))) {
		t.Fatal("gave up on nothing")
	}
	select {
	case <-ended:
		t.Fatal("a process that has taken the number of an empty group was killed")
	case <-time.After(3 * patchStepWaitDelay):
	}
}

func TestWhatHomebrewLeavesBehindIsWaitedForUpToALimit(t *testing.T) {
	shortStepWait(t)
	kills, limit := killsLeftovers, leftoverLimit
	killsLeftovers = false
	t.Cleanup(func() { killsLeftovers, leftoverLimit = kills, limit })
	for name, tc := range map[string]struct {
		lasts string
		limit time.Duration
		note  bool
	}{"ends in time": {"0.5", time.Minute, false}, "goes on": {"60", 400 * time.Millisecond, true}} {
		leftoverLimit = tc.limit
		pidFile := filepath.Join(t.TempDir(), "child.pid")
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			for b, _ := os.ReadFile(pidFile); len(b) == 0 && ctx.Err() == nil; b, _ = os.ReadFile(pidFile) {
				time.Sleep(5 * time.Millisecond)
			}
			cancel()
		}()
		cmd := exec.CommandContext(ctx, fakeTool(t, t.TempDir(), "brew", stubbornChild(tc.lasts)), "update")
		cmd.Env = append(os.Environ(), "PID="+pidFile)
		var full strings.Builder
		_, err := runStreamingPatchCmd(newStreamSink(nil, "run", &full), cmd)
		cancel()
		if err == nil || strings.Contains(full.String(), "still at work") != tc.note {
			t.Errorf("%s: %v, output %q", name, err, full.String())
		}
		b, _ := os.ReadFile(pidFile)
		child, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if alive := syscall.Kill(child, 0) == nil; alive != tc.note {
			t.Errorf("%s: alive = %v", name, alive)
		}
		if tc.note {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}
}
