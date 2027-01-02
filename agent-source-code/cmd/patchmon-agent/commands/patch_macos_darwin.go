//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"patchmon-agent/ee/macos"
	"patchmon-agent/ee/macpackages"
	"patchmon-agent/ee/macpatch"
	"patchmon-agent/internal/client"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"
)

func newMacPatchRunner(sink patchSink) *macpatch.Runner {
	return &macpatch.Runner{
		Logger:      logger,
		Sink:        sink,
		Stream:      func(cmd *exec.Cmd) (string, error) { return runStreamingPatchCmd(sink, cmd) },
		FormatCmd:   formatCmd,
		AgentBinary: macAgentBinary,
	}
}

func runPatchMacOS(patchRunID, patchType string, packageNames []string, dryRun bool, scope macpackages.MacOSPatchScope) error {
	if err := refusedPatchRun(patchRunID, &privileged.Request{Op: privileged.OpPkgPatch, Manager: "macOS", DryRun: dryRun}); err != nil {
		return err
	}
	wd := newPatchWatchdog(patchIdleTimeout, patchMaxDuration)
	defer wd.Stop()
	ctx := wd.ctx
	patchRunCancels.Store(patchRunID, context.CancelFunc(wd.Interrupt))
	defer patchRunCancels.Delete(patchRunID)

	httpClient := client.New(cfgManager, logger)
	if patchType == "patch_package" && len(packageNames) == 0 {
		_ = httpClient.SendPatchOutput(ctx, patchRunID, "failed", "", "package_names required for patch_package")
		return errors.New("package_names required for patch_package")
	}
	if err := httpClient.SendPatchOutput(ctx, patchRunID, "started", "", ""); err != nil {
		logger.WithError(err).Warn("Failed to send patch started to server")
	}

	var fullOutput strings.Builder
	sink := newStreamSink(httpClient, patchRunID, &fullOutput)
	defer sink.Close()
	sink.activity = wd.Touch
	sink.heartbeatWhile(wd.Running)
	announced := announceStop(ctx, httpClient, patchRunID, dryRun, sink)

	mgr := macpackages.NewMacOSManager(logger)
	mgr.SetAppStoreLookupEnabled(cfgManager.GetAppStoreLookupEnabled())
	macos.InvalidateSoftwareUpdateCache()
	sink.WriteString("Resolving packages against the current inventory...\n")
	inv, invErr := mgr.Inventory(false)
	plan := macpackages.PlanMacOSPatch(inv, patchType == "patch_all", packageNames)
	if patchType == "patch_all" {
		plan = plan.Filter(scope)
		if excluded := scope.Excluded(); len(excluded) > 0 {
			sink.WriteString("Not selected for this run: " + strings.Join(excluded, ", ") + "\n")
		}
	}
	for _, s := range plan.Skipped {
		sink.WriteString(macpatch.SkippedLine(s.Name, s.Reason))
	}

	var stepErr error
	switch {
	case invErr != nil && plan.Empty():
		stepErr = fmt.Errorf("could not read inventory: %w", invErr)
	case plan.Empty() && patchType == "patch_package":
		stepErr = errors.New("none of the requested packages can be patched by the agent")
	case plan.Empty():
		sink.WriteString("Nothing to patch.\n")
	default:
		runner := newMacPatchRunner(sink)
		var confirmed []models.PatchRunItem
		stepErr = runner.RunPlan(ctx, mgr, plan, dryRun, func(it models.PatchRunItem) { confirmed = append(confirmed, it) })
		announced()
		wd.Stop()
		if len(confirmed) > 0 {
			itemsCtx, itemsCancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := httpClient.SendPatchRunItems(itemsCtx, patchRunID, confirmed); err != nil {
				logger.WithError(err).Warn("Failed to send confirmed softwareupdate items to server")
			}
			itemsCancel()
		}
	}
	announced()
	wd.Stop()
	if terr := wd.TimeoutErr(); terr != nil {
		sink.WriteString("\n[patchmon] " + terr.Error() + "\n")
		stepErr = terr
	}

	_, wasStopped := patchRunStopped.LoadAndDelete(patchRunID)
	sink.WriteString(patchRunTrailer(wasStopped, stepErr, dryRun))
	sink.Close()

	var verdict *bool
	if !wasStopped && stepErr == nil && !dryRun {
		verdict = postPatchRebootVerdict()
	}
	finalCtx, finalCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer finalCancel()
	switch {
	case wasStopped:
		if err := httpClient.SendPatchOutput(finalCtx, patchRunID, "cancelled", fullOutput.String(), "stopped by user"); err != nil {
			logger.WithError(err).Warn("Failed to send patch cancelled output to server")
		}
	case stepErr != nil:
		if err := httpClient.SendPatchOutput(finalCtx, patchRunID, "failed", fullOutput.String(), stepErr.Error()); err != nil {
			logger.WithError(err).Warn("Failed to send patch failed output to server")
		}
	default:
		if err := sendPatchSucceeded(finalCtx, httpClient, patchRunID, dryRun, fullOutput.String(), verdict); err != nil {
			logger.WithError(err).Warn("Failed to send patch output to server")
			return err
		}
	}

	if !dryRun && (wasStopped || !plan.Empty()) {
		macos.InvalidateSoftwareUpdateCache()
		logger.Info("Sending post-patch report to refresh package lists...")
		reportDone := make(chan error, 1)
		go func() { reportDone <- sendReport(false) }()
		select {
		case err := <-reportDone:
			if err != nil {
				warnUnlessStopping(err, "Post-patch report failed")
			}
		case <-time.After(2 * time.Minute):
			logger.Warn("Post-patch report timed out after 2 minutes; will retry on next scheduled report")
		}
	}

	switch {
	case wasStopped:
		return errPatchRunStopped
	case stepErr != nil:
		return stepErr
	}
	return nil
}
