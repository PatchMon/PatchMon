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
	patchRunsIdle       chan struct{} // closed when the last active run ends, nil while none is active
	rebootsActive       int
	agentUpdateDeferred bool
	agentUpdating       bool
	agentUpdater        = updateAgent

	agentRestartDeferred bool
	serviceRestarter     = restartService
	agentRestarter       = func() {
		if err := serviceRestarter("", ""); err != nil {
			logger.WithError(err).Error("The agent could not restart itself; restart its service to apply the settings")
		}
	}
)

// rebootPatchWait is how long a reboot waits for a patch run. The server gives up on a reboot 30 minutes
// after sending it, so this must leave the host time to restart.
var rebootPatchWait = 10 * time.Minute

var rebootsPending = func() bool {
	pending := false
	pendingReboots.Range(func(_, _ any) bool {
		pending = true
		return false
	})
	return pending
}

// restartWhenIdle restarts the agent now, or defers it while a patch run, reboot or agent update is in
// progress and reports true.
func restartWhenIdle() (deferred bool) {
	patchUpdateMu.Lock()
	if activePatchRuns > 0 || agentUpdating || agentUpdateDeferred || rebootHolds() {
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

const (
	msgAgentUpdating    = "Agent update in progress, retry shortly"
	msgRebootPending    = "This host is about to restart, so the patch run was not started. Nothing was changed. Start it again once the host is back"
	msgPatchRunWaitEnd  = "a patch run is still active on this host. Reboot it again once the run has finished"
	msgSnapshotUnderWay = "a snapshot of a guest is still being taken or removed on this host. Reboot it again once that has finished"
	msgNoPatchSnapshot  = "a snapshot of a guest is still being taken or removed on this host, so nothing was patched. Start the run again once that has finished"
)

// rebootHolds reports whether a reboot is pending or under way. The caller holds patchUpdateMu.
func rebootHolds() bool { return rebootsActive > 0 || rebootsPending() }

// beginPatchRun marks a patch run active, or refuses it while an agent update or a reboot, which would end
// it, is pending. The returned func ends the run, after its post-patch report, and applies what was deferred.
func beginPatchRun() (end func(), ok bool) {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	if agentUpdating || rebootHolds() {
		return nil, false
	}
	if activePatchRuns == 0 {
		patchRunsIdle = make(chan struct{})
	}
	activePatchRuns++
	return func() {
		patchUpdateMu.Lock()
		activePatchRuns--
		if activePatchRuns == 0 {
			close(patchRunsIdle)
			patchRunsIdle = nil
		}
		patchUpdateMu.Unlock()
		applyDeferred()
	}, true
}

// closeWhenIdle closes the agent's connection once no patch run is active, because the server takes a lost connection
// for the end of the run's agent. It gives up when done is closed.
func closeWhenIdle(closeConn func(), done <-chan struct{}) {
	for {
		patchUpdateMu.Lock()
		idle := patchRunsIdle
		if idle == nil {
			closeConn()
			patchUpdateMu.Unlock()
			return
		}
		patchUpdateMu.Unlock()
		logger.Info("Reconnecting once the current patch run has finished")
		select {
		case <-idle:
		case <-done:
			return
		}
	}
}

// patchRunRefusal is why beginPatchRun refuses a run now.
func patchRunRefusal() string {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	if rebootHolds() {
		return msgRebootPending
	}
	return msgAgentUpdating
}

// guestJobRefusal is patchRunRefusal for a job that takes or removes a guest's snapshot.
func guestJobRefusal() string {
	if patchRunRefusal() == msgRebootPending {
		return "this node is about to restart, so nothing was changed"
	}
	return msgAgentUpdating
}

// beginReboot waits for patch runs and guest snapshots to end, then keeps new ones, updates and restarts out until
// the returned func is called.
func beginReboot(ctx context.Context) (end func(), err error) {
	giveUp := time.NewTimer(rebootPatchWait)
	defer giveUp.Stop()
	for {
		patchUpdateMu.Lock()
		idle := patchRunsIdle
		switch {
		case agentUpdating:
			patchUpdateMu.Unlock()
			return nil, errors.New("an agent update is in progress, retry shortly")
		case activePatchRuns == 0:
			rebootsActive++
			patchUpdateMu.Unlock()
			return func() {
				patchUpdateMu.Lock()
				rebootsActive--
				patchUpdateMu.Unlock()
			}, nil
		}
		patchUpdateMu.Unlock()
		logger.Info("reboot: waiting for the active patch run or guest snapshot to finish")
		select {
		case <-idle:
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-giveUp.C:
			if !nodeWork.TryRLock() {
				return nil, errors.New(msgSnapshotUnderWay)
			}
			nodeWork.RUnlock()
			return nil, errors.New(msgPatchRunWaitEnd)
		}
	}
}

// applyDeferred runs the agent update or restart that was put off, once no patch run or reboot needs the process.
func applyDeferred() {
	patchUpdateMu.Lock()
	update := agentUpdateDeferred
	if activePatchRuns > 0 || agentUpdating || rebootHolds() || (!update && !agentRestartDeferred) {
		patchUpdateMu.Unlock()
		return
	}
	if update {
		agentUpdateDeferred, agentUpdating = false, true
	}
	patchUpdateMu.Unlock()
	if !update {
		logger.Info("Applying the deferred agent restart")
		restartWhenIdle()
		return
	}
	logger.Info("Applying the deferred agent update")
	if err := runAgentUpdate(); errors.Is(err, errUpdateSkipped) {
		logger.WithField("reason", err.Error()).Info("Deferred agent update not applied")
	} else if err != nil {
		logger.WithError(err).Warn("Deferred agent update failed; the agent keeps running its current version")
	}
}

// updateAgentUnlessPatching updates the agent now, or defers it while a patch run or reboot is active.
func updateAgentUnlessPatching() (deferred bool, err error) {
	patchUpdateMu.Lock()
	if activePatchRuns > 0 || rebootHolds() {
		agentUpdateDeferred = true
		patchUpdateMu.Unlock()
		logger.Info("Deferring agent update until the patch run or reboot finishes")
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
	if err != nil {
		retryDeferredRestart()
	}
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
