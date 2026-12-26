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
	"patchmon-agent/internal/packages"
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
	for _, name := range []string{"dnf", "yum"} {
		t.Run(name+" is dnf 4", func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			fakeTool(t, dir, "postinst", `: > "$D/started"; sleep 1.5; : > "$D/finished"`)
			fakeTool(t, dir, "dnf-3", `trap 'stop=1' INT
"$D/postinst"
[ -z "$stop" ] && : > "$D/next"
exit 100`)
			tool := filepath.Join(dir, name)
			if err := os.Symlink("dnf-3", tool); err != nil {
				t.Fatal(err)
			}
			took, err := stopOnceStarted(t, dir, tool, "upgrade", "-y")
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

func TestAStepThatInstallsRunsToItsEnd(t *testing.T) {
	shortStepWait(t)
	for name, tc := range map[string]struct {
		tool, arg string
		finishes  bool
	}{
		"apk upgrade":            {"apk", "upgrade", true},
		"yum 3":                  {"yum", "upgrade", true},
		"dnf 5":                  {"dnf5", "upgrade", true},
		"apt-get upgrade":        {"apt-get", "upgrade", true},
		"freebsd-update install": {"freebsd-update", "install", true},
		"apk update":             {"apk", "update", false},
		"freebsd-update fetch":   {"freebsd-update", "fetch", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tool := fakeTool(t, dir, tc.tool, `trap 'exit 130' INT
: > "$D/started"
sleep 1 &
wait
: > "$D/finished"`)
			took, err := stopOnceStarted(t, dir, tool, tc.arg)
			if !errors.Is(err, context.Canceled) && tc.finishes || err == nil {
				t.Fatalf("a stopped step returned %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, "finished")); (err == nil) != tc.finishes {
				t.Fatalf("after %v: finished = %v, want %v", took, err == nil, tc.finishes)
			}
		})
	}
}

func TestOnlyStepsThatChangeNothingAreInterrupted(t *testing.T) {
	for line, want := range map[string]stopSignal{
		"apt-get update -qq":                                   interruptGroup,
		"apt-get -o DPkg::Lock::Timeout=60 update":             interruptGroup,
		"apt-get -s dist-upgrade":                              interruptGroup,
		"apt-get -o DPkg::Lock::Timeout=60 clean":              interruptGroup,
		"apt-get -o DPkg::Lock::Timeout=60 dist-upgrade -y":    noInterrupt,
		"apt-get --only-upgrade install -y -- update":          noInterrupt,
		"apt-get autoremove -y":                                noInterrupt,
		"dnf makecache -q -y":                                  interruptGroup,
		"dnf upgrade --assumeno":                               interruptGroup,
		"dnf upgrade -y clean":                                 noInterrupt,
		"yum update -y":                                        noInterrupt,
		"zypper --non-interactive refresh":                     interruptGroup,
		"zypper --non-interactive patch --dry-run":             interruptGroup,
		"zypper --non-interactive update":                      noInterrupt,
		"zypper --non-interactive --no-refresh remove -- curl": noInterrupt,
		"pacman -Syu --noconfirm":                              noInterrupt,
		"pacman -Rns --noconfirm -- x":                         noInterrupt,
		"pacman -Sc --noconfirm":                               interruptGroup,
		"apk update":                                           interruptGroup,
		"apk upgrade --simulate":                               interruptGroup,
		"apk upgrade":                                          noInterrupt,
		"pkg update":                                           interruptGroup,
		"pkg upgrade -n":                                       interruptGroup,
		"pkg upgrade -y":                                       noInterrupt,
		"freebsd-update fetch --not-running-from-cron":         interruptGroup,
		"freebsd-update install":                               noInterrupt,
		"univention-upgrade --noninteractive":                  noInterrupt,
		"brew upgrade --cask x":                                noInterrupt,
		"softwareupdate --install x":                           noInterrupt,
	} {
		args := strings.Fields(line)
		if got := stopSignalFor(&exec.Cmd{Path: "/no/such/folder/" + args[0], Args: args}); got != want {
			t.Errorf("%s: %v, want %v", line, got, want)
		}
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

func TestDNF4IsToldApartByTheProgramThatRuns(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, target string
		want         stopSignal
	}{
		"dnf 4":                    {"dnf", "dnf-3", interruptAlone},
		"dnf 4 as yum":             {"yum", "dnf-3", interruptAlone},
		"dnf 5":                    {"dnf", "dnf5", noInterrupt},
		"dnf 5 as yum":             {"yum", "dnf5", noInterrupt},
		"yum 3":                    {"yum", "", noInterrupt},
		"a dnf that is no symlink": {"dnf", "", noInterrupt},
		"another tool":             {"apt-get", "dnf-3", noInterrupt},
	} {
		dir := t.TempDir()
		tool := filepath.Join(dir, tc.tool)
		if tc.target == "" {
			fakeTool(t, dir, tc.tool, "")
		} else {
			fakeTool(t, dir, tc.target, "")
			if err := os.Symlink(tc.target, tool); err != nil {
				t.Fatal(err)
			}
		}
		if got := stopSignalFor(exec.Command(tool, "upgrade", "-y")); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		if got := stopSignalFor(exec.Command(tool, "upgrade", "--assumeno")); tc.tool != "apt-get" && got != interruptGroup {
			t.Errorf("%s, simulated: %v, want %v", name, got, interruptGroup)
		}
	}
}

func TestTheCommandsTheAgentBuildsAreToldApart(t *testing.T) {
	for _, tc := range []struct {
		tool string
		args []string
		want stopSignal
	}{
		{"apk", packages.APKUpdateArgs(), interruptGroup},
		{"apk", packages.APKUpgradeArgs(true, []string{"curl"}), interruptGroup},
		{"apk", packages.APKUpgradeArgs(false, []string{"curl"}), noInterrupt},
		{"zypper", packages.ZypperRefreshArgs(), interruptGroup},
		{"zypper", packages.ZypperTransactionArgs(false, nil, true, false), interruptGroup},
		{"zypper", packages.ZypperTransactionArgs(false, nil, false, false), noInterrupt},
		{"zypper", packages.ZypperTransactionArgs(true, nil, false, false), noInterrupt},
		{"apt-get", aptUpgradeArgs(true, true, true), interruptGroup},
		{"apt-get", aptUpgradeArgs(false, true, false), noInterrupt},
		{"apt-get", aptOnlyUpgradeArgs(true, true, false, []string{"clean"}), interruptGroup},
		{"apt-get", aptOnlyUpgradeArgs(false, true, false, []string{"clean"}), noInterrupt},
		{"dnf", dnfUpgradeArgs(true, true, "", []string{"clean"}), interruptGroup},
		{"dnf", dnfUpgradeArgs(false, true, "", []string{"clean"}), noInterrupt},
	} {
		cmd := &exec.Cmd{Path: "/no/such/folder/" + tc.tool, Args: append([]string{tc.tool}, tc.args...)}
		if got := stopSignalFor(cmd); got != tc.want {
			t.Errorf("%s %v: %v, want %v", tc.tool, tc.args, got, tc.want)
		}
	}
}
