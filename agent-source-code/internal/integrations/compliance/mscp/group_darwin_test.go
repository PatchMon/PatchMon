//go:build darwin

package mscp

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patchmon-agent/internal/procgroup"
)

func TestStopKillsRunningCheckAndRefusesNew(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	pidFile := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)
	go func() {
		_, _, err := zshExecutor(context.Background(), "sleep 60 & echo $! > "+pidFile+"; wait", []string{"PATH=/usr/bin:/bin"})
		done <- err
	}()
	var child int
	deadline := time.Now().Add(5 * time.Second)
	for {
		if b, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(b), "\n") {
			if child, err = strconv.Atoi(strings.TrimSpace(string(b))); err != nil {
				t.Fatal(err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("check never started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })

	groups.Stop(500 * time.Millisecond)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stopped check reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not end the running check")
	}
	deadline = time.Now().Add(3 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d outlived its group", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, code, err := zshExecutor(context.Background(), "exit 0", nil); err == nil || code != -1 {
		t.Fatalf("a check started after Stop ran: code=%d err=%v", code, err)
	}
	if groups.Len() != 0 {
		t.Fatalf("%d entries left, want 0", groups.Len())
	}
}
