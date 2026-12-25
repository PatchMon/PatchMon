//go:build darwin

package homebrew

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"patchmon-agent/internal/procgroup"
)

func shRunner(t *testing.T) *brewRunner {
	t.Helper()
	return &brewRunner{path: "/bin/sh", prefix: "/opt/homebrew", home: t.TempDir()}
}

func startChild(ctx context.Context, t *testing.T) (wait func() error, child int) {
	t.Helper()
	cmd, release := shRunner(t).command(ctx, "-c", "sleep 60 & echo $!; wait")
	t.Cleanup(release)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("reading child pid: %v", err)
	}
	child, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	return func() error {
		_, _ = io.Copy(io.Discard, out)
		return cmd.Wait()
	}, child
}

func assertGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child %d outlived its brew command", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestCommandKillsTheWholeGroupWhenItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait, child := startChild(ctx, t)
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	if err := wait(); err == nil {
		t.Fatal("the command finished without being killed")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("Wait took %s, the group was not killed", time.Since(start))
	}
	assertGone(t, child)
}

func TestStopAllKillsRunningGroups(t *testing.T) {
	prev := live
	live = procgroup.NewTracker()
	t.Cleanup(func() { live = prev })
	wait, child := startChild(context.Background(), t)
	done := make(chan error, 1)
	go func() { done <- wait() }()
	live.Stop(500 * time.Millisecond)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("StopAll did not end the running command")
	}
	assertGone(t, child)
	if !live.Stopping() {
		t.Fatal("Stopping is false after StopAll")
	}
	cmd, release := shRunner(t).command(context.Background(), "-c", "sleep 60")
	defer release()
	if err := cmd.Run(); err == nil {
		t.Fatal("a command started after StopAll ran")
	}
}

func TestReleaseFreesTheEntryWithoutAContextEnd(t *testing.T) {
	before := live.Len()
	cmd, release := shRunner(t).command(context.Background(), "-c", "exit 0")
	if live.Len() != before+1 {
		t.Fatalf("command not tracked: %d entries, want %d", live.Len(), before+1)
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	release()
	release()
	if got := live.Len(); got != before {
		t.Fatalf("%d entries after release, want %d", got, before)
	}
}
