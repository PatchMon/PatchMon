package commands

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/procgroup"
)

// runStreamingPatchCmdStreams returns only when the command and every package manager it had started have ended. When
// its context ends, it stops the command only as far as stopRuleFor allows and never kills it.
func runStreamingPatchCmdStreams(sink patchSink, cmd *exec.Cmd) (string, string, error) {
	var cancelled atomic.Bool
	stopped, ended := make(chan struct{}), make(chan struct{})
	cmd.Cancel = func() error {
		cancelled.Store(true)
		if procgroup.Stopping() && inOwnProcessGroup(cmd) {
			return signalProcessGroup(cmd, true)
		}
		close(stopped)
		if runtime.GOOS == "windows" {
			return cmd.Process.Signal(os.Interrupt)
		}
		return nil
	}
	cmd.WaitDelay = 0
	if runtime.GOOS == "windows" { // Windows takes no signal but Kill
		cmd.WaitDelay = patchStepWaitDelay
	}

	rule := stopRuleFor(cmd)
	outStream, errStream := &stepStream{sink: sink, starts: rule.starts}, &stepStream{sink: sink, starts: rule.starts}
	out, err := newStepPipe(outStream)
	if err != nil {
		return "", "", fmt.Errorf("start: %w", err)
	}
	errs, err := newStepPipe(errStream)
	if err != nil {
		_ = out.w.Close()
		return "", "", fmt.Errorf("start: %w", err)
	}
	cmd.Stdout, cmd.Stderr = out.w, errs.w
	setOwnProcessGroup(cmd)
	letStepsBeInterrupted()
	before := packageWork()
	startErr := cmd.Start()
	_, _ = out.w.Close(), errs.w.Close()
	if startErr != nil {
		return "", "", fmt.Errorf("start: %w", startErr)
	}

	var stopper sync.WaitGroup
	stopper.Go(func() {
		select {
		case <-ended:
			return
		case <-stopped:
		}
		stopStep(cmd, rule, func() bool { return outStream.changing() || errStream.changing() }, ended)
		noteWaiting(sink, cmd.Process.Pid, ended)
	})
	waitErr := cmd.Wait()
	groupLeft := cancelled.Load() && processGroupLeft(cmd)
	close(ended)
	stopper.Wait()
	if cancelled.Load() || endedBySignal(waitErr) {
		if !waitForLeftovers(before, groupLeft, cmd, sink) {
			sink.WriteString("\n[patchmon] A process this step had started is still at work. The run ends without waiting for it any longer.\n")
		}
	}
	// Only the pipes outlived the command, so the step has not failed, but the tail of its output is lost.
	deadline := time.Now().Add(patchStepWaitDelay)
	outHeld, errHeld := out.finish(deadline), errs.finish(deadline)
	if outHeld || errHeld {
		sink.WriteString("\n[patchmon] gave up reading output: a child process is still holding it open\n")
	}
	sink.Flush()
	return outStream.captured(), errStream.captured(), waitErr
}

// letStepsBeInterrupted: a shell that starts the agent with & makes it ignore SIGINT, and commands inherit that. Once
// the agent takes the signal itself, its commands start with the default again.
func letStepsBeInterrupted() {
	if signal.Ignored(os.Interrupt) {
		signal.Notify(make(chan os.Signal, 1), os.Interrupt)
	}
}

// stepPipe carries one output stream of a command. The command gets the pipe itself, so waiting for the command does
// not wait for a child that holds the pipe open.
type stepPipe struct {
	r, w   *os.File
	copied chan struct{}
}

func newStepPipe(dst io.Writer) (*stepPipe, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p := &stepPipe{r: r, w: w, copied: make(chan struct{})}
	go func() {
		defer close(p.copied)
		_, _ = io.Copy(dst, r)
	}()
	return p, nil
}

// finish reads the pipe to its end, or closes it at the deadline and reports that a child still holds it.
func (p *stepPipe) finish(deadline time.Time) (held bool) {
	limit := time.NewTimer(time.Until(deadline))
	defer limit.Stop()
	select {
	case <-p.copied:
	case <-limit.C:
		held = true
	}
	_ = p.r.Close()
	<-p.copied
	return held
}

type stopSignal int

const (
	noInterrupt    stopSignal = iota // an interrupt may leave a broken package database, so the step runs to its end
	interruptGroup                   // everything the step has started
	interruptAlone                   // only the command: the group also holds the package scripts it runs
	interruptUntil                   // only the command, and only until it starts to change packages
)

// stopRule is how a step may be stopped. starts are the beginnings of the output lines that announce the first change.
type stopRule struct {
	signal stopSignal
	starts []string
}

// stopRuleFor: yum 3 and dnf5 leave packages twice in the database when they are interrupted during a transaction, and
// apt leaves broken dependencies. dnf 4 finishes its transaction.
func stopRuleFor(cmd *exec.Cmd) stopRule {
	name := filepath.Base(cmd.Path)
	if changesNothing(name, cmd.Args) {
		return stopRule{signal: interruptGroup}
	}
	until := func(starts ...string) stopRule {
		if !messagesInEnglish(cmd.Env) {
			return stopRule{signal: noInterrupt}
		}
		return stopRule{signal: interruptUntil, starts: starts}
	}
	switch name {
	case "apt-get":
		return until("(Reading database", "Preconfiguring packages", "Selecting previously", "Preparing to unpack", "Unpacking ",
			"Setting up ", "Removing ", "Purging ", "Processing triggers", "dpkg: ")
	case "dnf", "yum", "dnf5":
		if path, err := filepath.EvalSymlinks(cmd.Path); err == nil && strings.HasPrefix(filepath.Base(path), "dnf-") {
			return stopRule{signal: interruptAlone}
		}
		return until("Running transaction")
	case "zypper", "pacman", "apk", "pkg", "freebsd-update", "univention-upgrade":
		return stopRule{signal: noInterrupt}
	case "brew", "mas", "softwareupdate":
		return stopRule{signal: interruptGroup}
	}
	if runtime.GOOS == "darwin" {
		return stopRule{signal: interruptGroup}
	}
	return stopRule{signal: noInterrupt}
}

// messagesInEnglish reports whether the command's messages can be compared with stopRule.starts.
func messagesInEnglish(env []string) bool {
	if env == nil {
		env = os.Environ()
	}
	set := map[string]string{}
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && v != "" {
			set[k] = v
		}
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v, ok := set[k]; ok {
			return v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") || strings.HasPrefix(v, "en")
		}
	}
	return true
}

// changesNothing reports whether the command only refreshes, lists, cleans caches, downloads or simulates.
func changesNothing(name string, args []string) bool {
	simulates := map[string][]string{
		"apt-get": {"-s"},
		"dnf":     {"--assumeno"},
		"yum":     {"--assumeno"},
		"zypper":  {"--dry-run"},
		"apk":     {"-s", "--simulate"},
		"pkg":     {"-n"},
		"brew":    {"--dry-run"},
	}
	var command string
	for i, a := range args {
		switch {
		case i == 0 || args[i-1] == "-o":
		case a == "--":
			return false
		case slices.Contains(simulates[name], a):
			return true
		case command == "" && !strings.HasPrefix(a, "-"):
			command = a
		}
	}
	harmless := map[string][]string{
		"apt-get":        {"update", "clean"},
		"dnf":            {"makecache", "clean"},
		"yum":            {"makecache", "clean"},
		"zypper":         {"refresh", "packages", "clean"},
		"apk":            {"update", "cache"},
		"pkg":            {"update", "clean"},
		"freebsd-update": {"fetch"},
		"brew":           {"update"},
	}
	return command != "" && slices.Contains(harmless[name], command) || name == "pacman" && len(args) > 1 && (args[1] == "-Qdtq" || args[1] == "-Sc")
}

var (
	// stopLookEvery is how often a step that cannot be interrupted at this moment is looked at again.
	stopLookEvery = 100 * time.Millisecond
	// freezeFor is how long the command is held to read what it has printed before it is interrupted.
	freezeFor = 200 * time.Millisecond
)

// stopStep interrupts the command if its rule allows it. For interruptUntil the command is frozen first, so that it
// cannot begin to change packages between the last look at its output and the interrupt.
func stopStep(cmd *exec.Cmd, rule stopRule, changing func() bool, ended <-chan struct{}) {
	switch rule.signal {
	case interruptGroup:
		if inOwnProcessGroup(cmd) {
			_ = signalProcessGroup(cmd, false)
			return
		}
		_ = cmd.Process.Signal(os.Interrupt)
	case interruptAlone:
		_ = cmd.Process.Signal(os.Interrupt)
	case interruptUntil:
		for !changing() {
			if freezeProcess(cmd.Process) != nil {
				return
			}
			time.Sleep(freezeFor)
			interrupt := !changing() && !startsPackageWork(cmd.Process.Pid)
			if interrupt {
				_ = cmd.Process.Signal(os.Interrupt)
			}
			_ = thawProcess(cmd.Process)
			if interrupt {
				return
			}
			select {
			case <-ended:
				return
			case <-time.After(stopLookEvery):
			}
		}
	}
}

func endedBySignal(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == -1
}

var (
	stopNoteAfter = 10 * time.Second
	stopNoteEvery = time.Minute
)

// noteWaiting writes into the run's output which processes a stopped step waits for, whenever that has changed.
func noteWaiting(sink patchSink, pid int, ended <-chan struct{}) {
	said := ""
	for wait := stopNoteAfter; ; wait = stopNoteEvery {
		select {
		case <-ended:
			return
		case <-time.After(wait):
		}
		if at := processTree(pid); len(at) > 0 && strings.Join(at, ", ") != said {
			said = strings.Join(at, ", ")
			sink.WriteString("\n[patchmon] Waiting for " + said + "\n")
			sink.Flush()
		}
	}
}

type processInfo struct{ pid, parent, name string }

const maxTreeNames = 8

// treeOf names root and everything below it, parents first.
func treeOf(root string, all []processInfo) []string {
	var names []string
	for level := []string{root}; len(level) > 0; {
		var next []string
		for _, p := range all {
			if slices.Contains(level, p.pid) {
				names = append(names, processLabel(p.name, p.pid))
			}
			if slices.Contains(level, p.parent) && p.pid != p.parent {
				next = append(next, p.pid)
			}
		}
		level = next
	}
	if len(names) > maxTreeNames {
		names = append(names[:1], names[len(names)-maxTreeNames+1:]...)
	}
	return names
}

func processLabel(name, pid string) string {
	return logutil.Sanitize(name) + " (PID " + pid + ")"
}

var (
	// packageWorkEvery is how often an ended step looks for package managers that are still at work.
	packageWorkEvery = time.Second
	// leftoverLimit is how long macOS waits for what is left in the process group. It may be an installer that Homebrew
	// had started, so it is not killed. Elsewhere it is killed after patchStepWaitDelay.
	leftoverLimit  = 10 * time.Minute
	killsLeftovers = runtime.GOOS != "darwin"
)

// waitForPackageWork returns when no package manager is at work that was not in before.
func waitForPackageWork(before map[string]string, sink patchSink) {
	waitForLeftovers(before, false, nil, sink)
}

// waitForLeftovers waits for the package managers that were not in before and, while groupLeft, for the command's
// process group. It is false when it gave up on the group. Once the group has been empty it is not looked at again:
// its number may belong to somebody else by then.
func waitForLeftovers(before map[string]string, groupLeft bool, cmd *exec.Cmd, sink patchSink) bool {
	limit := patchStepWaitDelay
	if !killsLeftovers {
		limit = leftoverLimit
	}
	said, groupSince := "", time.Now()
	for {
		work := packageWorkSince(before)
		if len(work) > 0 {
			groupSince = time.Now()
			if at := strings.Join(work, ", "); at != said {
				said = at
				sink.WriteString("\n[patchmon] The command has ended. Waiting for " + at + "\n")
				sink.Flush()
			}
		}
		for next := time.Now().Add(packageWorkEvery); groupLeft && time.Now().Before(next); time.Sleep(min(packageWorkEvery, 100*time.Millisecond)) {
			groupLeft = processGroupLeft(cmd)
			if groupLeft && (procgroup.Stopping() || len(work) == 0 && time.Since(groupSince) >= limit) {
				if killsLeftovers || procgroup.Stopping() {
					_ = signalProcessGroup(cmd, true)
					return true
				}
				return false
			}
		}
		if len(work) == 0 && !groupLeft {
			return true
		}
		if !groupLeft {
			time.Sleep(packageWorkEvery)
		}
	}
}

func packageWorkSince(before map[string]string) []string {
	var left []string
	for id, name := range packageWork() {
		if _, old := before[id]; !old {
			pid, _, _ := strings.Cut(id, " ")
			left = append(left, processLabel(name, pid))
		}
	}
	slices.Sort(left)
	return left
}

// stepStream tees one of a command's output streams into the shared sink and
// into a buffer of its own. exec gives each stream its own goroutine, so a
// buffer has one writer and its lines stay whole even though the sink
// interleaves the two streams.
type stepStream struct {
	sink   patchSink
	starts []string

	mu      sync.Mutex
	buf     strings.Builder
	line    []byte // the beginning of the current line
	changed bool
}

func (s *stepStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.buf.Write(p)
	s.look(p)
	s.mu.Unlock()
	_, _ = s.sink.Write(p)
	return len(p), nil
}

const longestStart = 32

// look sets changed when a line begins with one of starts, also when the line arrives in pieces.
func (s *stepStream) look(p []byte) {
	if s.changed || len(s.starts) == 0 {
		return
	}
	for _, b := range p {
		if b == '\n' || b == '\r' {
			s.line = s.line[:0]
			continue
		}
		if len(s.line) >= longestStart {
			continue
		}
		s.line = append(s.line, b)
		if slices.ContainsFunc(s.starts, func(start string) bool { return start == string(s.line) }) {
			s.changed = true
			return
		}
	}
}

// changing reports whether the output has announced the first change of a package.
func (s *stepStream) changing() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changed
}

func (s *stepStream) captured() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}
