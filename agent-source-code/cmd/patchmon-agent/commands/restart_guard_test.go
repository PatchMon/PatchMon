package commands

import (
	"io"
	"testing"

	"github.com/sirupsen/logrus"
)

func withRestartGuard(t *testing.T) (restarts *int, reboot *bool) {
	t.Helper()
	prevLogger, prevRestarter, prevReboots := logger, agentRestarter, rebootsPending
	logger = logrus.New()
	logger.SetOutput(io.Discard)
	n, pending := 0, false
	agentRestarter = func() { n++ }
	rebootsPending = func() bool { return pending }
	reset := func() {
		patchUpdateMu.Lock()
		activePatchRuns, agentUpdateDeferred, agentUpdating, agentRestartDeferred = 0, false, false, false
		patchRunsIdle, rebootsActive = nil, 0
		patchUpdateMu.Unlock()
	}
	reset()
	t.Cleanup(func() {
		logger, agentRestarter, rebootsPending = prevLogger, prevRestarter, prevReboots
		reset()
	})
	return &n, &pending
}

func TestRestartWhenIdleRestartsAtOnceWhenNothingIsRunning(t *testing.T) {
	restarts, _ := withRestartGuard(t)
	if restartWhenIdle() || *restarts != 1 {
		t.Fatalf("idle agent: deferred or not restarted (%d)", *restarts)
	}
	if end, ok := beginPatchRun(); !ok {
		t.Fatal("patch runs must be allowed again after a restart that returned")
	} else {
		end()
	}
}

func TestRestartWaitsForThePatchRun(t *testing.T) {
	restarts, _ := withRestartGuard(t)
	end, ok := beginPatchRun()
	if !ok {
		t.Fatal("patch run refused")
	}
	if !restartWhenIdle() || *restarts != 0 {
		t.Fatalf("restarted during a patch run (%d)", *restarts)
	}
	retryDeferredRestart()
	if *restarts != 0 {
		t.Fatal("retry restarted during a patch run")
	}
	end()
	if *restarts != 1 {
		t.Fatalf("restarts after the patch run ended = %d, want 1", *restarts)
	}
}

func TestRestartWaitsForARebootAndAnUpdate(t *testing.T) {
	restarts, reboot := withRestartGuard(t)
	*reboot = true
	if !restartWhenIdle() {
		t.Fatal("restarted while a reboot is pending")
	}
	*reboot = false
	patchUpdateMu.Lock()
	agentUpdating = true
	patchUpdateMu.Unlock()
	retryDeferredRestart()
	if *restarts != 0 {
		t.Fatal("restarted during an agent update")
	}
	patchUpdateMu.Lock()
	agentUpdating = false
	patchUpdateMu.Unlock()
	retryDeferredRestart()
	if *restarts != 1 {
		t.Fatalf("restarts once idle = %d, want 1", *restarts)
	}
	retryDeferredRestart()
	if *restarts != 1 {
		t.Fatal("a restart that already ran must not repeat")
	}
}

func TestPatchRunEndPrefersADeferredUpdateOverARestart(t *testing.T) {
	restarts, _ := withRestartGuard(t)
	updates := 0
	prev := agentUpdater
	agentUpdater = func() error { updates++; return nil }
	t.Cleanup(func() { agentUpdater = prev })
	end, _ := beginPatchRun()
	restartWhenIdle()
	if deferred, _ := updateAgentUnlessPatching(); !deferred {
		t.Fatal("update not deferred")
	}
	end()
	if updates != 1 || *restarts != 0 {
		t.Fatalf("updates=%d restarts=%d; the update replaces the process, so it goes first", updates, *restarts)
	}
	retryDeferredRestart()
	if *restarts != 1 {
		t.Fatalf("the deferred restart still runs once the update returns: %d", *restarts)
	}
}
