package commands

import (
	"context"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/system"
)

var detectRebootRequired = func() (bool, string) {
	return system.New(logger).CheckRebootRequired()
}

var rebootCheckTimeout = 30 * time.Second

type rebootCheck struct {
	required bool
	reason   string
	ok       bool
}

func postPatchRebootVerdict() *bool {
	detect, done := detectRebootRequired, make(chan rebootCheck, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.WithField("panic", r).Warn("Reboot check after patching failed; the server will use the post-patch report")
				done <- rebootCheck{}
			}
		}()
		required, reason := detect()
		done <- rebootCheck{required: required, reason: reason, ok: true}
	}()
	select {
	case res := <-done:
		if !res.ok {
			return nil
		}
		logger.WithField("reboot_required", res.required).WithField("reason", res.reason).Info("Reboot check after patching")
		return &res.required
	case <-time.After(rebootCheckTimeout):
		logger.WithField("timeout", rebootCheckTimeout).Warn("Reboot check after patching timed out; the server will use the post-patch report")
		return nil
	}
}

func sendPatchSucceeded(ctx context.Context, httpClient *client.Client, patchRunID string, dryRun bool, output string, verdict *bool) error {
	if dryRun {
		return httpClient.SendPatchOutput(ctx, patchRunID, "dry_run_completed", output, "")
	}
	return httpClient.SendPatchFinal(ctx, patchRunID, "completed", output, "", verdict)
}
