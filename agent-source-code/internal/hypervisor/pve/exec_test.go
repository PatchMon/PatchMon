//go:build !windows

package pve

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunIsBoundedAndClean(t *testing.T) {
	t.Setenv("PERL5LIB", "/tmp/evil")
	out, err := run(context.Background(), 1000, "/usr/bin/env")
	if err != nil || strings.Contains(string(out), "PERL5LIB") {
		t.Errorf("environment: %q %v", out, err)
	}
	out, err = run(context.Background(), 1000, "/bin/echo", "$(id)", ";", "`id`")
	if err != nil || string(out) != "$(id) ; `id`\n" {
		t.Errorf("arguments must not reach a shell: %q %v", out, err)
	}
	start := time.Now()
	bounded, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if out, err := run(bounded, 100, "/usr/bin/head", "-c", "3000000", "/dev/zero"); !errors.Is(err, errOutputTooLarge) || out != nil {
		t.Errorf("too much output: %d bytes, %v", len(out), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := run(ctx, 100, "/bin/sleep", "30"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("time limit: %v", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Error("the command was not stopped")
	}
	if _, err := run(context.Background(), 100, "/bin/ls", "/does-not-exist"); err == nil || !strings.Contains(err.Error(), "does-not-exist") {
		t.Errorf("stderr must be in the error: %v", err)
	}
}

func TestRunTaskWritesToAFileNotAPipe(t *testing.T) {
	dir := t.TempDir()
	out, err := runTaskIn(dir, "/bin/echo", "a; $(id)\nb")
	if err != nil || out != "a; $(id)\nb\n" {
		t.Errorf("%q %v", out, err)
	}
	if out, err = runTaskIn(dir, "/bin/sh", "-c", "[ -f /dev/fd/1 ] && [ -f /dev/fd/2 ] && echo files; echo late >&2; exit 3"); err == nil || out != "files\nlate\n" {
		t.Errorf("%q %v", out, err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left %v", left)
	}
	if _, err := runTaskIn(filepath.Join(dir, "missing"), "/bin/echo"); err == nil {
		t.Error("a task without a place for its output must not start")
	}
}

func TestACommandThatCannotBeStoppedIsLeftOnce(t *testing.T) {
	prev := stopGrace
	stopGrace = 10 * time.Millisecond
	t.Cleanup(func() { stopGrace = prev })
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := waitOrLeave(ctx, func() error { <-release; return nil }); !errors.Is(err, errCommandStuck) {
		t.Fatalf("%v", err)
	}
	if _, err := run(context.Background(), 100, "/bin/echo", "x"); !errors.Is(err, errCommandStuck) {
		t.Errorf("another command was started behind a stuck one: %v", err)
	}
	if _, err := run(context.Background(), 100, systemctlPath, "--version"); errors.Is(err, errCommandStuck) {
		t.Error("a hung Proxmox command must not hide whether a snapshot task is running")
	}
	close(release)
	for range 500 {
		if stuckCommands.Load() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := run(context.Background(), 100, "/bin/echo", "x"); err != nil {
		t.Errorf("after it ended: %v", err)
	}
}
