//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/homebrew"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/macos"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/privileged"
)

func runPatchMacOS(patchRunID, patchType string, packageNames []string, dryRun bool, scope packages.MacOSPatchScope) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	patchRunCancels.Store(patchRunID, cancel)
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

	mgr := packages.NewMacOSManager(logger)
	mgr.SetAppStoreLookupEnabled(cfgManager.GetAppStoreLookupEnabled())
	macos.InvalidateSoftwareUpdateCache()
	sink.WriteString("Resolving packages against the current inventory...\n")
	inv, invErr := mgr.Inventory(false)
	plan := packages.PlanMacOSPatch(inv, patchType == "patch_all", packageNames)
	if patchType == "patch_all" {
		plan = plan.Filter(scope)
		if excluded := scope.Excluded(); len(excluded) > 0 {
			sink.WriteString("Not selected for this run: " + strings.Join(excluded, ", ") + "\n")
		}
	}
	for _, s := range plan.Skipped {
		sink.WriteString(macPatchSkipped(s.Name, s.Reason))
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
		stepErr = runMacOSPlan(ctx, sink, mgr, plan, dryRun)
	}

	sink.Flush()
	_, wasStopped := patchRunStopped.LoadAndDelete(patchRunID)
	sink.WriteString(patchRunTrailer(wasStopped, stepErr, dryRun))
	sink.Flush()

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
		stage := "completed"
		if dryRun {
			stage = "dry_run_completed"
		}
		if err := httpClient.SendPatchOutput(finalCtx, patchRunID, stage, fullOutput.String(), ""); err != nil {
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
				logger.WithError(err).Warn("Post-patch report failed")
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

func runMacOSPlan(ctx context.Context, sink *streamSink, mgr *packages.MacOSManager, plan packages.MacOSPatchPlan, dryRun bool) error {
	var failures []string

	runBrew := func(kind string, actions []packages.MacOSPatchAction) {
		if len(actions) == 0 || ctx.Err() != nil {
			return
		}
		args := []string{"upgrade", "--" + kind}
		if dryRun {
			args = append(args, "--dry-run")
		}
		for _, a := range actions {
			args = append(args, a.Name)
		}
		cmd, err := homebrew.Command(ctx, args...)
		if err != nil {
			failures = append(failures, err.Error())
			for _, a := range actions {
				sink.WriteString(macPatchSkipped(a.ReportName, "Homebrew is not usable: "+err.Error()))
			}
			return
		}
		sink.WriteString(formatCmd("brew", args...))
		sink.Flush()
		if _, err := runStreamingPatchCmd(sink, cmd); err != nil {
			logger.WithField("error", logutil.Sanitize(err.Error())).Warn("brew upgrade failed")
			sink.WriteString(fmt.Sprintf("\n[brew upgrade --%s error] %s\n", kind, err.Error()))
			failures = append(failures, "brew upgrade --"+kind+": "+err.Error())
			return
		}
		if dryRun {
			for _, a := range actions {
				sink.WriteString(macPatchWouldInstall(a.ReportName, a.Version))
			}
		}
	}
	runBrew(packages.BrewKindFormula, plan.Formulae)
	runBrew(packages.BrewKindCask, plan.Casks)

	if !dryRun && len(plan.Formulae)+len(plan.Casks) > 0 {
		after, _ := mgr.Inventory(false)
		for _, a := range append(append([]packages.MacOSPatchAction{}, plan.Formulae...), plan.Casks...) {
			item, found := after.Brew.LookupKind(a.Kind, a.Name)
			switch {
			case !after.BrewAvailable || !found:
				sink.WriteString(macPatchSkipped(a.ReportName, macPatchUnconfirmed))
			case item.Outdated:
				sink.WriteString(macPatchSkipped(a.ReportName, "upgrade did not complete"))
			default:
				sink.WriteString(macPatchInstalled(a.ReportName, firstNonEmptyStr(item.Installed, a.Version)))
			}
		}
	}

	for _, a := range plan.SoftwareUpdates {
		if ctx.Err() != nil {
			break
		}
		if dryRun {
			sink.WriteString(macPatchWouldInstall(a.ReportName, a.Version))
			continue
		}
		if os.Geteuid() != 0 {
			sink.WriteString(macPatchSkipped(a.ReportName, "softwareupdate needs the agent to run as root"))
			failures = append(failures, "softwareupdate requires root")
			continue
		}
		args := []string{"--install", a.Name, "--agree-to-license"}
		sink.WriteString(formatCmd("softwareupdate", args...))
		sink.Flush()
		cmd := exec.CommandContext(ctx, macos.SoftwareUpdatePath, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/root"}
		if _, err := runStreamingPatchCmd(sink, cmd); err != nil {
			sink.WriteString(macPatchSkipped(a.ReportName, "softwareupdate failed: "+err.Error()))
			failures = append(failures, "softwareupdate "+a.Name+": "+err.Error())
			continue
		}
		sink.WriteString(macPatchInstalled(a.ReportName, a.Version))
	}

	failures = append(failures, runMacOSAppStore(ctx, sink, mgr, plan.AppStore, dryRun)...)

	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return ctx.Err()
}

const macPatchUnconfirmed = "could not confirm upgrade"

var (
	prepareAppStoreUpdates = macos.PrepareAppStoreUpdates
	appStoreUpdateCommand  = macos.AppStoreUpdateCommand
	appStoreAutoUpdate     = macos.AppStoreAutoUpdate
	appStoreDropRoot       = func() bool {
		pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
		return pol.MacOSMasDropRoot
	}
)

func unprivilegedAppStoreCommand(ctx context.Context, cu macos.ConsoleUser, adamID string) (*exec.Cmd, error) {
	return macos.AppStoreUnprivilegedCommand(ctx, cu, adamID, macAgentBinary)
}

func runMacOSAppStore(ctx context.Context, sink *streamSink, mgr *packages.MacOSManager, actions []packages.MacOSPatchAction, dryRun bool) []string {
	if len(actions) == 0 || ctx.Err() != nil {
		return nil
	}
	cu, err := prepareAppStoreUpdates(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Skipping App Store updates")
		reason := appStoreSkipReason(err)
		sink.WriteString(reason + "\n")
		for _, a := range actions {
			sink.WriteString(macPatchSkipped(a.ReportName, reason))
		}
		return nil
	}
	if dryRun {
		for _, a := range actions {
			sink.WriteString(macPatchWouldInstall(a.ReportName, a.Version))
		}
		return nil
	}
	build := appStoreUpdateCommand
	if ctx.Err() != nil {
		return nil
	}
	if appStoreDropRoot() {
		sink.WriteString("App Store updates run without root (macos_mas_drop_root in /etc/patchmon/policy.yaml)\n")
		build = unprivilegedAppStoreCommand
	}
	var failures []string
	var ran []packages.MacOSPatchAction
	for _, a := range actions {
		if ctx.Err() != nil {
			break
		}
		cmd, err := build(ctx, cu, a.Name)
		if ctx.Err() != nil {
			break
		}
		if err != nil {
			logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Skipping App Store update")
			sink.WriteString(macPatchSkipped(a.ReportName, appStoreSkipReason(err)))
			continue
		}
		sink.WriteString(formatCmd("mas", "update", a.Name))
		sink.Flush()
		out, err := runStreamingPatchCmd(sink, cmd)
		if err == nil {
			ran = append(ran, a)
			continue
		}
		if reason, ok := masRefusalReason(out, a.Name); ok {
			sink.WriteString(macPatchSkipped(a.ReportName, reason))
			continue
		}
		sink.WriteString(macPatchSkipped(a.ReportName, "mas update failed: "+err.Error()))
		failures = append(failures, "mas update "+a.ReportName+": "+err.Error())
	}
	if len(ran) == 0 {
		return failures
	}

	after, _ := mgr.Inventory(false)
	for _, a := range ran {
		installed := ""
		for _, e := range after.AppStore {
			if e.App.AdamID == a.Name {
				installed = e.App.Version
			}
		}
		switch {
		case installed == "":
			sink.WriteString(macPatchSkipped(a.ReportName, macPatchUnconfirmed))
		case macos.CompareLooseVersions(installed, a.Version) < 0:
			sink.WriteString(macPatchSkipped(a.ReportName, "upgrade did not complete"))
		default:
			sink.WriteString(macPatchInstalled(a.ReportName, installed))
		}
	}
	return failures
}

const (
	masInstallerRefusedLine = "Error: PatchMon's build of mas does not run the App Store installer fallback; update this app in the App Store"
	masNotOwnedReason       = "the App Store would not download this app for the signed-in Apple Account, usually because that account does not own it; get it once in the App Store with this account, or update it from the account that owns it"
)

func masRefusalReason(output, adamID string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "Error: No downloads initiated for ADAM ID "+adamID {
			return masNotOwnedReason, true
		}
		if line == masInstallerRefusedLine {
			return masInstallerRefusedReason(), true
		}
	}
	return "", false
}

func masInstallerRefusedReason() string {
	const base = "macOS did not let mas install the update; the App Store installs it when automatic updates are on"
	on, known := appStoreAutoUpdate()
	switch {
	case !known:
		return base
	case on:
		return base + " (they are on)"
	default:
		return base + " (they are off; turn them on in App Store settings or update it there)"
	}
}

func appStoreSkipReason(err error) string {
	var reason macos.AppStoreUnavailable
	if errors.As(err, &reason) {
		return reason.Error()
	}
	return err.Error()
}

// The server reads the last field of these lines as the version, so it is never empty.
func macPatchInstalled(name, version string) string {
	return fmt.Sprintf("PATCHMON: installed %s %s\n", logutil.Sanitize(name), macPatchVersion(version))
}

func macPatchWouldInstall(name, version string) string {
	return fmt.Sprintf("PATCHMON: would-install %s %s\n", logutil.Sanitize(name), macPatchVersion(version))
}

func macPatchVersion(version string) string {
	v := strings.Join(strings.Fields(logutil.Sanitize(version)), "_")
	if v == "" {
		return "-"
	}
	return v
}

func macPatchSkipped(name, reason string) string {
	return fmt.Sprintf("PATCHMON: skipped %s: %s\n", logutil.Sanitize(name), logutil.Sanitize(reason))
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
