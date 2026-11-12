package commands

import (
	"context"
	"errors"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
)

var (
	patchUpdateMu       sync.Mutex
	activePatchRuns     int
	agentUpdateDeferred bool
	agentUpdating       bool
	agentUpdater        = updateAgent

	agentRestartDeferred bool
	agentRestarter       = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		restartViaHelper(ctx)
	}
)

var rebootsPending = func() bool {
	pending := false
	pendingReboots.Range(func(_, _ any) bool {
		pending = true
		return false
	})
	return pending
}

// restartWhenIdle restarts the agent now, or defers the restart while a patch run, reboot or agent
// update is in progress; it reports whether it deferred. A deferred restart runs when the last patch
// run ends or when retryDeferredRestart next finds the agent idle.
func restartWhenIdle() (deferred bool) {
	patchUpdateMu.Lock()
	if activePatchRuns > 0 || agentUpdating || agentUpdateDeferred || rebootsPending() {
		agentRestartDeferred = true
		patchUpdateMu.Unlock()
		logger.Info("Deferring the agent restart until the current patch run, reboot or update finishes")
		return true
	}
	agentRestartDeferred = false
	agentUpdating = true
	patchUpdateMu.Unlock()
	agentRestarter()
	patchUpdateMu.Lock()
	agentUpdating = false
	patchUpdateMu.Unlock()
	return false
}

// retryDeferredRestart runs a deferred restart once nothing blocks it any more.
func retryDeferredRestart() {
	patchUpdateMu.Lock()
	pending := agentRestartDeferred
	patchUpdateMu.Unlock()
	if pending {
		restartWhenIdle()
	}
}

const msgAgentUpdating = "Agent update in progress, retry shortly"

// beginPatchRun marks a patch run active, or refuses it while an agent update is running,
// since the update ends the process. The returned func ends the run and applies any agent
// update that arrived meanwhile, after the run's post-patch report.
func beginPatchRun() (end func(), ok bool) {
	patchUpdateMu.Lock()
	if agentUpdating {
		patchUpdateMu.Unlock()
		return nil, false
	}
	activePatchRuns++
	patchUpdateMu.Unlock()
	return func() {
		patchUpdateMu.Lock()
		activePatchRuns--
		apply := activePatchRuns == 0 && agentUpdateDeferred
		if apply {
			agentUpdateDeferred = false
			agentUpdating = true
		}
		restart := !apply && activePatchRuns == 0 && agentRestartDeferred
		patchUpdateMu.Unlock()
		if restart {
			logger.Info("Patch run finished, applying the deferred agent restart")
			restartWhenIdle()
		}
		if apply {
			logger.Info("Patch run finished, applying the deferred agent update")
			if err := runAgentUpdate(); errors.Is(err, errUpdateSkipped) {
				logger.WithField("reason", err.Error()).Info("Deferred agent update not applied")
			} else if err != nil {
				logger.WithError(err).Warn("Deferred agent update failed; the agent keeps running its current version")
			}
		}
	}, true
}

// updateAgentUnlessPatching updates the agent now, or defers it while a patch run is active.
func updateAgentUnlessPatching() (deferred bool, err error) {
	patchUpdateMu.Lock()
	if activePatchRuns > 0 {
		agentUpdateDeferred = true
		patchUpdateMu.Unlock()
		logger.Info("Deferring agent update until the patch run finishes")
		return true, nil
	}
	agentUpdating = true
	patchUpdateMu.Unlock()
	return false, runAgentUpdate()
}

// runAgentUpdate expects agentUpdating to be set. A successful update exits the process;
// any return means it did not happen, so patch runs are allowed again.
func runAgentUpdate() error {
	err := agentUpdater()
	patchUpdateMu.Lock()
	agentUpdating = false
	patchUpdateMu.Unlock()
	return err
}

func rejectPatchRun(patchRunID, reason string) {
	logger.WithField("patch_run_id", logutil.Sanitize(patchRunID)).Warn("Patch run refused: " + reason)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := client.New(cfgManager, logger).SendPatchOutput(ctx, patchRunID, "failed", "", reason); err != nil {
		logger.WithError(err).Warn("Failed to send patch failed output to server")
	}
}
