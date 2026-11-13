//go:build darwin

package vulninv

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

func TestStopKillsRunningGroupsAndRefusesNew(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	cmd, release := groupCommand(context.Background(), "/bin/sh", "-c", "sleep 60 & echo $!; wait")
	defer release()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) })
	done := make(chan error, 1)
	go func() {
		_, _ = io.Copy(io.Discard, out)
		done <- cmd.Wait()
	}()

	groups.Stop(500 * time.Millisecond)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not end the running command")
	}
	deadline := time.Now().Add(3 * time.Second)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		if time.Now().After(deadline) {
			t.Fatalf("child %d outlived its group", child)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := run(context.Background(), "/bin/sh", "-c", "exit 0"); err == nil {
		t.Fatal("a command started after Stop ran")
	}
	release()
	if groups.Len() != 0 {
		t.Fatalf("%d entries left, want 0", groups.Len())
	}
}

func TestCollectAbandonsTheInventoryWhenStoppedMidRun(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	later := false
	inv, err := collect(context.Background(), Options{}, []collector{
		{name: "first", timeout: time.Second, fn: func(context.Context, *Inventory) error {
			groups.Stop(0)
			return nil
		}},
		{name: "second", timeout: time.Second, fn: func(context.Context, *Inventory) error {
			later = true
			return nil
		}},
	})
	if !errors.Is(err, procgroup.ErrStopping) || inv != nil {
		t.Fatalf("got %v, %v; want no inventory and ErrStopping", inv, err)
	}
	if later {
		t.Fatal("a collector ran after the agent began stopping")
	}
}

func TestCollectRunsEveryCollectorWhenNotStopping(t *testing.T) {
	prev := groups
	groups = procgroup.NewTracker()
	t.Cleanup(func() { groups = prev })

	inv, err := collect(context.Background(), Options{}, []collector{
		{name: "fails", timeout: time.Second, fn: func(context.Context, *Inventory) error { return errors.New("x") }},
	})
	if err != nil || inv == nil || len(inv.CollectorErrors) != 1 {
		t.Fatalf("got %+v, %v", inv, err)
	}
}
