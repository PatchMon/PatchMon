package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/privileged"
)

type rebootReport struct{ status, message string }

type guardedReboot struct {
	reports chan rebootReport
	asked   chan struct{}
	done    chan error
}

func (g *guardedReboot) Run(context.Context, *privileged.Request, io.Writer, io.Writer) (json.RawMessage, error) {
	g.asked <- struct{}{}
	return nil, nil
}

func startGuardedReboot(ctx context.Context, t *testing.T) *guardedReboot {
	t.Helper()
	rebootHarness(t, nil)
	prev := countdownInAgent
	countdownInAgent = false
	t.Cleanup(func() { countdownInAgent = prev })
	g := &guardedReboot{reports: make(chan rebootReport, 4), asked: make(chan struct{}, 4), done: make(chan error, 1)}
	report := func(status, message string, _ *time.Time) error {
		g.reports <- rebootReport{status, message}
		return nil
	}
	go func() { g.done <- runRebootHost(ctx, 5, privileged.DefaultPolicy(), g, report) }()
	return g
}

func (g *guardedReboot) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-g.done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the reboot request never ended")
		return nil
	}
}

func resetPatchGuard(t *testing.T) {
	t.Helper()
	withRestartGuard(t)
	stubAgentUpdater(t)
	wait := rebootPatchWait
	t.Cleanup(func() { rebootPatchWait = wait })
}

func TestRebootWaitsForThePatchRunToEnd(t *testing.T) {
	resetPatchGuard(t)
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch run refused")
	}
	g := startGuardedReboot(t.Context(), t)
	select {
	case <-g.asked:
		t.Fatal("the host was asked to restart during a patch run")
	case r := <-g.reports:
		t.Fatalf("reported %+v during a patch run", r)
	case <-time.After(100 * time.Millisecond):
	}
	end()
	if err := g.wait(t); err != nil {
		t.Fatal(err)
	}
	if len(g.asked) != 1 {
		t.Fatal("the reboot did not start once the patch run had ended")
	}
	if r := <-g.reports; r.status != "rebooting" {
		t.Fatalf("reported %+v, want rebooting", r)
	}
}

func TestRebootIsReportedFailedWhenThePatchRunGoesOn(t *testing.T) {
	resetPatchGuard(t)
	end, _ := beginPatchRun()
	defer end()
	rebootPatchWait = 10 * time.Millisecond
	g := startGuardedReboot(t.Context(), t)
	if g.wait(t) == nil || len(g.asked) != 0 {
		t.Fatal("the host was asked to restart during a patch run")
	}
	if r := <-g.reports; r.status != rebootFailed || !strings.Contains(r.message, "a patch run is still active") {
		t.Fatalf("reported %+v", r)
	}
}

func TestRebootCanBeCancelledWhileItWaitsForThePatchRun(t *testing.T) {
	resetPatchGuard(t)
	end, _ := beginPatchRun()
	defer end()
	ctx, cancel := context.WithCancel(t.Context())
	g := startGuardedReboot(ctx, t)
	cancel()
	if g.wait(t) == nil || len(g.asked) != 0 {
		t.Fatal("a cancelled reboot was carried out")
	}
	if r := <-g.reports; r.status != rebootCancelled {
		t.Fatalf("reported %+v, want cancelled", r)
	}
}

func TestPatchRunIsRefusedWhileARebootIsPending(t *testing.T) {
	resetPatchGuard(t)
	pending := false
	rebootsPending = func() bool { return pending }
	pending = true
	if _, ok := beginPatchRun(); ok {
		t.Fatal("a patch run started while a reboot was pending")
	}
	if why := patchRunRefusal(); why != msgRebootPending {
		t.Fatalf("refusal = %q", why)
	}
	pending = false
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch runs must be allowed once the reboot is gone")
	}
	end()
}

func TestPatchRunIsRefusedUntilTheRequestedRestartHappens(t *testing.T) {
	resetPatchGuard(t)
	prev := rebootSleep
	t.Cleanup(func() { rebootSleep = prev })
	refused := make(chan bool, 1)
	rebootSleep = func(context.Context, time.Duration) error {
		_, ok := beginPatchRun()
		refused <- !ok
		return nil
	}
	g := startGuardedReboot(t.Context(), t)
	if err := g.wait(t); err != nil {
		t.Fatal(err)
	}
	if !<-refused {
		t.Fatal("a patch run started after the host was asked to restart")
	}
	if end, ok := beginPatchRun(); !ok {
		t.Fatal("a host that did not restart must take patch runs again")
	} else {
		end()
	}
}

func TestDeferredUpdateGivesWayToAWaitingReboot(t *testing.T) {
	resetPatchGuard(t)
	updates := stubAgentUpdater(t)
	pending := true
	rebootsPending = func() bool { return false }
	end, _ := beginPatchRun()
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("update not deferred")
	}
	rebootsPending = func() bool { return pending }
	end()
	if *updates != 0 {
		t.Fatal("the update ended the process, and with it the waiting reboot")
	}
	pending = false
	applyDeferred()
	if *updates != 1 {
		t.Fatalf("updates once the reboot was gone = %d, want 1", *updates)
	}
}

func TestUpdateIsDeferredWhileARebootIsPending(t *testing.T) {
	resetPatchGuard(t)
	updates := stubAgentUpdater(t)
	rebootsPending = func() bool { return true }
	if deferred, err := updateAgentUnlessPatching(); !deferred || err != nil || *updates != 0 {
		t.Fatalf("deferred=%v err=%v updates=%d", deferred, err, *updates)
	}
}

func TestFailedAbortKeepsPatchRunsOut(t *testing.T) {
	resetPatchGuard(t)
	rebootHarness(t, nil)
	prevSleep, prevAbort := rebootSleep, abortReboot
	t.Cleanup(func() { rebootSleep, abortReboot = prevSleep, prevAbort })
	abortReboot = func() error { return errors.New("access denied") }
	sleeps := 0
	rebootSleep = func(ctx context.Context, _ time.Duration) error { sleeps++; return ctx.Err() }
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := waitOutCountdown(ctx, 30, func(string, string, *time.Time) error { return nil })
	if err == nil || sleeps != 2 {
		t.Fatalf("err=%v sleeps=%d, want the guard held until the restart that could not be stopped", err, sleeps)
	}
}

type silentRunner struct{ release chan struct{} }

func (r silentRunner) Run(context.Context, *privileged.Request, io.Writer, io.Writer) (json.RawMessage, error) {
	<-r.release
	return nil, nil
}

func TestAnUnansweredRebootEndsAsFailedAndFreesTheHost(t *testing.T) {
	resetPatchGuard(t)
	rebootHarness(t, nil)
	prev := rebootAnswerLimit
	rebootAnswerLimit = -5*time.Second + 20*time.Millisecond
	t.Cleanup(func() { rebootAnswerLimit = prev })
	runner := silentRunner{make(chan struct{})}
	defer close(runner.release)
	var reports []rebootReport
	err := runRebootHost(t.Context(), 5, privileged.DefaultPolicy(), runner, func(status, message string, _ *time.Time) error {
		reports = append(reports, rebootReport{status, message})
		return nil
	})
	if err == nil || len(reports) != 2 || reports[1].status != rebootFailed || !strings.Contains(reports[1].message, "gave no answer") {
		t.Fatalf("err=%v reports=%+v, want the reboot reported failed", err, reports)
	}
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch runs are still refused after the reboot was given up")
	}
	end()
}

func TestLostHelperKeepsPatchRunsOutUntilTheRestart(t *testing.T) {
	resetPatchGuard(t)
	prev := rebootSleep
	t.Cleanup(func() { rebootSleep = prev })
	refused := false
	rebootSleep = func(context.Context, time.Duration) error {
		_, ok := beginPatchRun()
		refused = !ok
		return nil
	}
	runner, _, report := rebootHarness(t, fmt.Errorf("%w before system.reboot finished: EOF", privileged.ErrHelperDisconnected))
	_ = runRebootHost(t.Context(), 5, privileged.DefaultPolicy(), runner, report)
	if !refused {
		t.Fatal("a patch run could start although the helper had accepted the reboot")
	}
}

func TestDeferredUpdateRunsOnceTheRebootHasEnded(t *testing.T) {
	resetPatchGuard(t)
	fakeOutputServer(t)
	rootAgent(t, "allow_reboot: false\n")
	updates := stubAgentUpdater(t)
	pendingNow := rebootsPending
	rebootsPending = func() bool {
		_, ok := pendingReboots.Load(testRunID)
		return ok
	}
	t.Cleanup(func() { rebootsPending = pendingNow })
	ctx, ok := registerReboot(testRunID)
	if !ok {
		t.Fatal("reboot not registered")
	}
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("update not deferred")
	}
	handleRebootHost(ctx, testRunID, 5)
	if *updates != 1 {
		t.Fatalf("updates after the refused reboot = %d, want 1", *updates)
	}
}
