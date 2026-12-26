//go:build !windows

package commands

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/client"
)

func fakeTool(t *testing.T, dir, name, script string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// stopOnceStarted runs the tool as a patch step, stops it once it has made the file started, and returns how long the
// step went on after that.
func stopOnceStarted(t *testing.T, dir, tool string, args ...string) (time.Duration, error) {
	t.Helper()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	stopped := make(chan time.Time, 1)
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
		}
		stopped <- time.Now()
		stop()
	}()
	var full strings.Builder
	_, err := runStreamingPatchStep(ctx, newStreamSink(nil, "run", &full), append(os.Environ(), "D="+dir), tool, args...)
	return time.Since(<-stopped), err
}

func shortStepWait(t *testing.T) {
	t.Helper()
	wait, every := patchStepWaitDelay, packageWorkEvery
	patchStepWaitDelay, packageWorkEvery = 200*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { patchStepWaitDelay, packageWorkEvery = wait, every })
}

func TestAStoppedStepWaitsForThePackageScript(t *testing.T) {
	shortStepWait(t)
	for _, manager := range []string{"apt-get", "dnf", "yum", "zypper", "pacman"} {
		t.Run(manager, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			fakeTool(t, dir, "postinst", `: > "$D/started"; sleep 1.5; : > "$D/finished"`)
			tool := fakeTool(t, dir, manager, `trap 'stop=1' INT
"$D/postinst"
[ -z "$stop" ] && : > "$D/next"
exit 100`)
			took, err := stopOnceStarted(t, dir, tool)
			if err == nil {
				t.Fatal("a stopped step reported success")
			}
			if _, err := os.Stat(filepath.Join(dir, "finished")); err != nil {
				t.Fatalf("the step ended after %v, before the package script had finished", took)
			}
			if _, err := os.Stat(filepath.Join(dir, "next")); err == nil {
				t.Fatal("the package manager was not asked to stop")
			}
		})
	}
}

func TestAPackageManagerThatDiesOfAnInterruptGetsNone(t *testing.T) {
	shortStepWait(t)
	for name, tc := range map[string]struct {
		tool, arg string
		finishes  bool
	}{
		"apk upgrade":            {"apk", "upgrade", true},
		"pkg upgrade":            {"pkg", "upgrade", true},
		"freebsd-update install": {"freebsd-update", "install", true},
		"apk update":             {"apk", "update", false},
		"freebsd-update fetch":   {"freebsd-update", "fetch", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tool := fakeTool(t, dir, tc.tool, `: > "$D/started"; sleep 1; : > "$D/finished"`)
			took, err := stopOnceStarted(t, dir, tool, tc.arg)
			if !errors.Is(err, context.Canceled) && tc.finishes || err == nil {
				t.Fatalf("a stopped step returned %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "finished")); (err == nil) != tc.finishes {
				t.Fatalf("after %v: finished = %v, want %v", took, err == nil, tc.finishes)
			}
		})
	}
	if got := stopSignalFor(exec.Command("pkg", "upgrade", "-n")); got != interruptGroup {
		t.Errorf("a dry run changes nothing and can be interrupted: %v", got)
	}
}

func TestTheServerHearsOnceThatARunIsStopping(t *testing.T) {
	mu, posts := fakeOutputServer(t)
	c := client.New(cfgManager, logger)
	stages := func() []string {
		mu.Lock()
		defer mu.Unlock()
		var out []string
		for _, p := range *posts {
			out = append(out, p.Stage)
		}
		return out
	}
	var full strings.Builder
	sink := newStreamSink(nil, testRunID, &full)
	for name, tc := range map[string]struct {
		stop, dryRun bool
		want         int
	}{"ends by itself": {}, "stopped dry run": {stop: true, dryRun: true}, "stopped": {stop: true, want: 1}} {
		mu.Lock()
		*posts = nil
		mu.Unlock()
		full.Reset()
		ctx, cancel := context.WithCancel(context.Background())
		ended := announceStop(ctx, c, testRunID, tc.dryRun, sink)
		if tc.stop {
			cancel()
		}
		for deadline := time.Now().Add(5 * time.Second); len(stages()) < tc.want && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		ended()
		cancel()
		ended()
		if got := stages(); len(got) != tc.want || tc.want == 1 && (got[0] != "stopping" || !strings.Contains(full.String(), "Stopping.")) {
			t.Errorf("%s: sent %v, output %q", name, got, full.String())
		}
	}
}
