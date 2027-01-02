//go:build !windows

package commands

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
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

// workUntil ends a script that has set its trap: it finishes after a second, or goes on until the interrupt comes. How
// fast the machine is then decides nothing.
func workUntil(finishes bool) string {
	seconds := "60"
	if finishes {
		seconds = "1"
	}
	return `
sleep ` + seconds + ` &
wait
: > "$D/finished"`
}

const trapInterrupt = `trap 'kill $! 2>/dev/null; exit 130' INT
`

func TestAStepThatInstallsRunsToItsEnd(t *testing.T) {
	shortStepWait(t)
	for name, tc := range map[string]struct {
		tool, arg string
		finishes  bool
	}{
		"apk upgrade":            {"apk", "upgrade", true},
		"freebsd-update install": {"freebsd-update", "install", true},
		"apk update":             {"apk", "update", false},
		"freebsd-update fetch":   {"freebsd-update", "fetch", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tool := fakeTool(t, dir, tc.tool, trapInterrupt+`: > "$D/started"`+workUntil(tc.finishes))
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
		"apt-get -o DPkg::Lock::Timeout=60 dist-upgrade -y":    interruptUntil,
		"apt-get --only-upgrade install -y -- update":          interruptUntil,
		"apt-get autoremove -y":                                interruptUntil,
		"dnf makecache -q -y":                                  interruptGroup,
		"dnf upgrade --assumeno":                               interruptGroup,
		"dnf upgrade -y clean":                                 interruptUntil,
		"yum update -y":                                        interruptUntil,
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
		"brew upgrade --cask x":                                interruptGroup,
		"softwareupdate --install x":                           interruptGroup,
	} {
		args := strings.Fields(line)
		if got := stopRuleFor(&exec.Cmd{Path: "/no/such/folder/" + args[0], Args: args}).signal; got != want {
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

func TestAStopWorksUntilTheFirstPackageChanges(t *testing.T) {
	shortStepWait(t)
	for name, tc := range map[string]struct {
		tool, prints string
		finishes     bool
	}{
		"apt waits for the lock": {"apt-get", `echo "Waiting for cache lock: Could not get lock /var/lib/dpkg/lock-frontend"`, false},
		"apt downloads":          {"apt-get", `echo "Get:1 http://x Setting up "`, false},
		"apt unpacks":            {"apt-get", `echo "Fetched 1 B"; echo "Unpacking libc6 (2) over (1) ..."`, true},
		"apt configures":         {"apt-get", `echo "Setting up libc6 (2) ..."; echo "Progress"`, true},
		"dpkg reads":             {"apt-get", `printf '(Reading '; printf 'database ... 5%%\r'`, true},
		"yum 3 resolves":         {"yum", `echo "--> Running transaction check"; echo "Downloading packages:"`, false},
		"yum 3 checks":           {"yum", `echo "--> Running transaction check"; echo "Running transaction check"`, true},
		"dnf5 downloads":         {"dnf5", `echo "[90/90] Total"`, false},
		"dnf5 begins":            {"dnf5", `echo "[90/90] Total"; echo "Running transaction" >&2`, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			tool := fakeTool(t, dir, tc.tool, trapInterrupt+tc.prints+"\nsleep 0.1\n: > \"$D/started\""+workUntil(tc.finishes))
			took, err := stopOnceStarted(t, dir, tool, "upgrade")
			if err == nil {
				t.Fatal("a stopped step reported success")
			}
			if _, err := os.Stat(filepath.Join(dir, "finished")); (err == nil) != tc.finishes {
				t.Fatalf("after %v: finished = %v, want %v", took, err == nil, tc.finishes)
			}
		})
	}
}

func TestAStopNeverHitsATransactionThatJustBegins(t *testing.T) {
	shortStepWait(t)
	for _, pause := range []string{"0", "0.02", "0.05", "0.1", "0.15", "0.19", "0.21", "0.25", "0.3", "0.4"} {
		t.Run(pause, func(t *testing.T) {
			dir := t.TempDir()
			tool := fakeTool(t, dir, "dnf5", `trap 'exit 130' INT
: > "$D/started"
sleep `+pause+`
echo "Running transaction"
: > "$D/changing"
sleep 0.5 &
wait
: > "$D/finished"`)
			if _, err := stopOnceStarted(t, dir, tool, "upgrade"); err == nil {
				t.Fatal("a stopped step reported success")
			}
			_, changing := os.Stat(filepath.Join(dir, "changing"))
			_, finished := os.Stat(filepath.Join(dir, "finished"))
			if changing == nil && finished != nil {
				t.Fatal("the package manager was interrupted after it had begun to change packages")
			}
		})
	}
}

func TestOutputReadWhileTheCommandIsHeldPreventsTheInterrupt(t *testing.T) {
	for name, tc := range map[string]struct {
		announcedAt int
		interrupted bool
	}{"nothing announced": {0, true}, "announced before": {1, false}, "announced while held": {2, false}} {
		dir := t.TempDir()
		cmd := exec.Command(fakeTool(t, dir, "yum", `trap 'kill $! 2>/dev/null; : > "$D/interrupted"; exit 130' INT
: > "$D/started"`+workUntil(!tc.interrupted)))
		cmd.Env = append(os.Environ(), "D="+dir)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
		}
		looks := 0
		stopStep(cmd, stopRule{signal: interruptUntil}, func() bool {
			looks++
			return tc.announcedAt > 0 && looks >= tc.announcedAt
		}, nil)
		_ = cmd.Wait()
		_, interrupted := os.Stat(filepath.Join(dir, "interrupted"))
		_, finished := os.Stat(filepath.Join(dir, "finished"))
		if (interrupted == nil) != tc.interrupted || (finished == nil) == tc.interrupted {
			t.Errorf("%s: interrupted = %v, finished = %v", name, interrupted == nil, finished == nil)
		}
	}
}

func TestWithoutEnglishMessagesNothingIsInterrupted(t *testing.T) {
	for env, want := range map[string]bool{
		"":                                 true,
		"LANG=de_DE.UTF-8":                 false,
		"LANG=de_DE.UTF-8 LC_MESSAGES=C":   true,
		"LC_ALL=de_DE.UTF-8 LC_MESSAGES=C": false,
		"LC_ALL= LANG=en_GB.UTF-8":         true,
		"LC_ALL=C.UTF-8":                   true,
		"LANG=C LANG=fr_FR.UTF-8":          false,
	} {
		cmd := exec.Command("/no/such/folder/yum", "update", "-y")
		cmd.Env = strings.Fields(env)
		if cmd.Env == nil {
			cmd.Env = []string{}
		}
		if got := stopRuleFor(cmd).signal == interruptUntil; got != want {
			t.Errorf("%q: %v, want %v", env, got, want)
		}
	}
}

func TestAStoppedStepSaysWhatItWaitsFor(t *testing.T) {
	shortStepWait(t)
	after, every := stopNoteAfter, stopNoteEvery
	stopNoteAfter, stopNoteEvery = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { stopNoteAfter, stopNoteEvery = after, every })
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "go"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeTool(t, dir, "postinst", `echo $$ > "$D/pid"; : > "$D/started"; read -r line < "$D/go"`)
	tool := fakeTool(t, dir, "apk", `"$D/postinst"; exit 1`)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() {
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
		}
		stop()
	}()
	var full strings.Builder
	noted := make(chan struct{})
	sink := newStreamSink(nil, "run", &full)
	sink.activity = sync.OnceFunc(func() { close(noted) })
	go func() {
		select {
		case <-noted:
			time.Sleep(4 * stopNoteEvery)
		case <-time.After(20 * time.Second):
		}
		_ = os.WriteFile(filepath.Join(dir, "go"), []byte("\n"), 0o600)
	}()
	if _, err := runStreamingPatchStep(ctx, sink, append(os.Environ(), "D="+dir), tool, "upgrade"); err == nil {
		t.Fatal("a stopped step reported success")
	}
	pid, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(full.String(), "[patchmon] Waiting for ") || !strings.Contains(full.String(), "(PID "+strings.TrimSpace(string(pid))+")") {
		t.Fatalf("output = %q, want the script with PID %s", full.String(), pid)
	}
	if n := strings.Count(full.String(), "Waiting for"); n > 2 {
		t.Fatalf("the same processes are named %d times", n)
	}
}

func TestTheTreeOfAStepNamesItsLatestProcesses(t *testing.T) {
	all := []processInfo{{"1", "0", "init"}, {"9", "1", "other"}, {"5", "1", "apt-get"}, {"6", "5", "dpkg"}, {"7", "6", "foo.postinst"}}
	if got := strings.Join(treeOf("5", all), ", "); got != "apt-get (PID 5), dpkg (PID 6), foo.postinst (PID 7)" {
		t.Errorf("tree = %q", got)
	}
	if got := treeOf("99", all); len(got) != 0 {
		t.Errorf("an ended command has the tree %v", got)
	}
	for i := range 20 {
		all = append(all, processInfo{strconv.Itoa(100 + i), "7", "child"})
	}
	if got := treeOf("5", all); len(got) != maxTreeNames || got[0] != "apt-get (PID 5)" || got[maxTreeNames-1] != "child (PID 119)" {
		t.Errorf("a large tree = %v", got)
	}
}

func TestDNF4IsToldApartByTheProgramThatRuns(t *testing.T) {
	for name, tc := range map[string]struct {
		tool, target string
		want         stopSignal
	}{
		"dnf 4":                    {"dnf", "dnf-3", interruptAlone},
		"dnf 4 as yum":             {"yum", "dnf-3", interruptAlone},
		"dnf 5":                    {"dnf", "dnf5", interruptUntil},
		"dnf 5 as yum":             {"yum", "dnf5", interruptUntil},
		"yum 3":                    {"yum", "", interruptUntil},
		"a dnf that is no symlink": {"dnf", "", interruptUntil},
		"another tool":             {"zypper", "dnf-3", noInterrupt},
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
		if got := stopRuleFor(exec.Command(tool, "upgrade", "-y")).signal; got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
		if got := stopRuleFor(exec.Command(tool, "upgrade", "--assumeno")).signal; tc.tool != "zypper" && got != interruptGroup {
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
		{"apt-get", aptUpgradeArgs(false, true, false), interruptUntil},
		{"apt-get", aptOnlyUpgradeArgs(true, true, false, []string{"clean"}), interruptGroup},
		{"apt-get", aptOnlyUpgradeArgs(false, true, false, []string{"clean"}), interruptUntil},
		{"dnf", dnfUpgradeArgs(true, true, "", []string{"clean"}), interruptGroup},
		{"dnf", dnfUpgradeArgs(false, true, "", []string{"clean"}), interruptUntil},
	} {
		cmd := &exec.Cmd{Path: "/no/such/folder/" + tc.tool, Args: append([]string{tc.tool}, tc.args...)}
		if got := stopRuleFor(cmd).signal; got != tc.want {
			t.Errorf("%s %v: %v, want %v", tc.tool, tc.args, got, tc.want)
		}
	}
}

func TestAnAgentStartedInTheBackgroundCanStopAStep(t *testing.T) {
	if os.Getenv("STARTED_IN_BACKGROUND") == "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", "-c", `trap "" INT; exec "$0" -test.run '^TestAnAgentStartedInTheBackgroundCanStopAStep$' -test.timeout 60s`, self)
		cmd.Env = append(os.Environ(), "STARTED_IN_BACKGROUND=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	if !signal.Ignored(syscall.SIGINT) {
		t.Fatal("this process does not ignore SIGINT, so it shows nothing")
	}
	shortStepWait(t)
	dir := t.TempDir()
	tool := fakeTool(t, dir, "apt-get", trapInterrupt+`: > "$D/started"
sleep 5 &
wait
: > "$D/finished"`)
	if _, err := stopOnceStarted(t, dir, tool, "update"); err == nil {
		t.Fatal("a stopped step reported success")
	}
	if _, err := os.Stat(filepath.Join(dir, "finished")); err == nil {
		t.Fatal("the step has inherited that SIGINT is ignored")
	}
}
