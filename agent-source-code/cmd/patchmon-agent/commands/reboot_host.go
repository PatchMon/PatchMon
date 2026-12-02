package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/system"
)

const (
	msgRebootPending = "A restart of this host is pending, retry after it"

	// A restart that has not happened this long after it was due was cancelled on the host.
	rebootCancelledAfter = 5 * time.Minute
)

var errRebootPending = errors.New("a restart is already pending on this host")

var (
	// rebootDue is guarded by patchUpdateMu. Zero means no restart was requested.
	rebootDue time.Time

	executeReboot = func(delayMinutes int, reason string) error {
		return system.New(logger).ExecuteReboot(delayMinutes, reason)
	}
	checkRebootRequired = func() (bool, string) {
		return system.New(logger).CheckRebootRequired()
	}
	sendRebootResult = writeRebootResult
)

func rebootPendingLocked() bool {
	return !rebootDue.IsZero() && time.Now().Before(rebootDue.Add(rebootCancelledAfter))
}

// patchRefusalReason says why beginPatchRun refused.
func patchRefusalReason() string {
	patchUpdateMu.Lock()
	defer patchUpdateMu.Unlock()
	if rebootPendingLocked() {
		return msgRebootPending
	}
	return msgAgentUpdating
}

// requestReboot schedules a restart unless it would interrupt a patch run or an
// agent update. The slot is claimed before running the command so that no patch
// run can start while it is being scheduled.
func requestReboot(delayMinutes int, reason string) error {
	return scheduleReboot(delayMinutes, reason, 0)
}

// postPatchRebootDelayMinutes outlasts what a run still does after scheduling its
// restart: sending its result and the post-patch report, two minutes each at most.
const postPatchRebootDelayMinutes = 5

// postPatchReboot restarts the host after the current patch run if it needs to, and
// returns what happened for the output of the run.
func postPatchReboot() string {
	needs, why := checkRebootRequired()
	if !needs {
		return "Restart: not needed"
	}
	if err := scheduleReboot(postPatchRebootDelayMinutes, "PatchMon post-patch restart (policy)", 1); err != nil {
		return "Restart: needed (" + why + ") but not scheduled: " + err.Error()
	}
	return fmt.Sprintf("Restart: scheduled in %d minutes (%s)", postPatchRebootDelayMinutes, why)
}

// scheduleReboot allows as many active patch runs as the caller is itself part of.
func scheduleReboot(delayMinutes int, reason string, ownRuns int) error {
	if delayMinutes < system.MinRebootDelayMinutes || delayMinutes > system.MaxRebootDelayMinutes {
		return fmt.Errorf("restart delay must be between %d and %d minutes", system.MinRebootDelayMinutes, system.MaxRebootDelayMinutes)
	}
	patchUpdateMu.Lock()
	switch {
	case activePatchRuns > ownRuns:
		patchUpdateMu.Unlock()
		return errors.New("a patch run is in progress on this host")
	case agentUpdating:
		patchUpdateMu.Unlock()
		return errors.New("the agent is updating, retry shortly")
	case rebootPendingLocked():
		patchUpdateMu.Unlock()
		return errRebootPending
	}
	rebootDue = time.Now().Add(time.Duration(delayMinutes) * time.Minute)
	patchUpdateMu.Unlock()

	if err := executeReboot(delayMinutes, reason); err != nil {
		patchUpdateMu.Lock()
		rebootDue = time.Time{}
		patchUpdateMu.Unlock()
		return err
	}
	return nil
}

func handleRebootRequest(requestID string, delayMinutes int, reason string) {
	err := requestReboot(delayMinutes, reason)
	if err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Restart request failed")
	} else {
		logger.WithField("delay_minutes", delayMinutes).Info("Restart scheduled")
	}
	if sendErr := sendRebootResult(requestID, err); sendErr != nil {
		logger.WithError(sendErr).Warn("Failed to report the restart result to the server")
	}
}

func rebootResultMessage(requestID string, result error) ([]byte, error) {
	msg := map[string]any{"type": "reboot_result", "request_id": requestID, "ok": result == nil}
	if result != nil {
		msg["error"] = result.Error()
	}
	return json.Marshal(msg)
}

func writeRebootResult(requestID string, result error) error {
	payload, err := rebootResultMessage(requestID, result)
	if err != nil {
		return err
	}
	globalWsConnMu.RLock()
	conn := globalWsConn
	globalWsConnMu.RUnlock()
	if conn == nil {
		return errors.New("not connected to the server")
	}
	return writeWebSocketTextMessage(conn, payload)
}
