//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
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
	"patchmon-agent/pkg/models"
)

func runPatchMacOS(patchRunID, patchType string, packageNames []string, dryRun bool, scope packages.MacOSPatchScope) error {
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
		var confirmed []models.PatchRunItem
		stepErr = runMacOSPlan(ctx, sink, mgr, plan, dryRun, func(it models.PatchRunItem) { confirmed = append(confirmed, it) })
		wd.Stop()
		if len(confirmed) > 0 {
			itemsCtx, itemsCancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := httpClient.SendPatchRunItems(itemsCtx, patchRunID, confirmed); err != nil {
				logger.WithError(err).Warn("Failed to send confirmed softwareupdate items to server")
			}
			itemsCancel()
		}
	}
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

// runMacOSPlan runs the plan; confirm gets each softwareupdate item InstallHistory.plist shows installed.
func runMacOSPlan(ctx context.Context, sink *streamSink, mgr *packages.MacOSManager, plan packages.MacOSPatchPlan, dryRun bool, confirm func(models.PatchRunItem)) error {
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
		cmd, release, err := homebrew.Command(ctx, args...)
		defer release()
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
		if geteuid() != 0 {
			sink.WriteString(macPatchSkipped(a.ReportName, "softwareupdate needs the agent to run as root"))
			failures = append(failures, "softwareupdate requires root")
			continue
		}
		args := []string{"--install", a.Name, "--agree-to-license"}
		sink.WriteString(formatCmd("softwareupdate", args...))
		sink.Flush()
		started := time.Now().Add(-time.Minute)
		cmd := exec.CommandContext(ctx, softwareUpdateBin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/root"}
		if _, err := runStreamingPatchCmd(sink, cmd); err != nil {
			sink.WriteString(macPatchSkipped(a.ReportName, "softwareupdate failed: "+err.Error()))
			failures = append(failures, "softwareupdate "+a.Name+": "+err.Error())
			continue
		}
		sink.WriteString(macPatchInstalled(a.ReportName, a.Version))
		if history, err := readInstallHistory(); err == nil && macos.InstalledSince(history, a.Title, a.Name, a.Version, started) {
			sink.WriteString(macPatchConfirmed(a.ReportName, a.Version))
			if confirm != nil {
				confirm(models.PatchRunItem{Kind: softwareUpdateItemKind, ID: a.Name, Title: a.Title, Version: a.Version, Status: "confirmed"})
			}
		}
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
	readInstallHistory     = macos.ReadInstallHistory
	softwareUpdateBin      = macos.SoftwareUpdatePath
	geteuid                = os.Geteuid
	appStoreUpdateCommand  = macos.AppStoreUpdateCommand
	appStoreAutoUpdate     = macos.AppStoreAutoUpdate
	appStoreUnprivileged   = unprivilegedAppStoreCommand
	keptAppStoreRuns       = macos.KeptAppStoreRuns
	appStoreDropRoot       = func() bool {
		pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
		return pol.MacOSMasDropRoot
	}
	appStoreInstallFlag = func() bool {
		pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
		return pol.MacOSAppStoreInstall
	}
	startAppStoreInstall = func(ctx context.Context, cu macos.ConsoleUser, a packages.MacOSPatchAction) (appStorePendingInstall, error) {
		apps, err := macos.ListAppStoreApps()
		if err != nil {
			return nil, err
		}
		s, err := macos.StartAppStoreInstall(ctx, cu, a.Name, a.Version, macAgentBinary, apps)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
)

type appStorePendingInstall interface {
	CloseAppFirst(ctx context.Context) error
	Finish(ctx context.Context, progress io.Writer) (string, error)
	Cancel()
	Reopen(ctx context.Context, progress io.Writer)
}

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
	dropRoot := appStoreDropRoot()
	if dropRoot {
		sink.WriteString("App Store updates run without root (macos_mas_drop_root in /etc/patchmon/policy.yaml)\n")
		build = appStoreUnprivileged
	}
	installOn := false
	switch {
	case !appStoreInstallFlag():
	case dropRoot:
		installOn = true
		sink.WriteString("The agent installs App Store packages that macOS will not let mas install (macos_appstore_install in /etc/patchmon/policy.yaml)\n")
		for _, dir := range keptAppStoreRuns() {
			sink.WriteString("An earlier App Store install kept an app it would not delete in " + dir + "; check it and remove that directory\n")
		}
	default:
		sink.WriteString("macos_appstore_install in /etc/patchmon/policy.yaml has no effect because macos_mas_drop_root is not true\n")
	}
	var failures []string
	var ran []packages.MacOSPatchAction
	timeUp := func(rest []packages.MacOSPatchAction) {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return
		}
		for _, a := range rest {
			sink.WriteString(macPatchSkipped(a.ReportName, macPatchTimeLimit))
		}
	}
	for i, a := range actions {
		if ctx.Err() != nil {
			timeUp(actions[i:])
			break
		}
		cmd, err := build(ctx, cu, a.Name)
		if ctx.Err() != nil {
			timeUp(actions[i:])
			break
		}
		if err != nil {
			logger.WithField("error", logutil.Sanitize(err.Error())).Warn("Skipping App Store update")
			sink.WriteString(macPatchSkipped(a.ReportName, appStoreSkipReason(err)))
			continue
		}
		ranOK, stop := func() (bool, bool) {
			var pending appStorePendingInstall
			var pendingErr error
			if installOn {
				pending, pendingErr = startAppStoreInstall(ctx, cu, a)
			}
			if pending != nil && pendingErr == nil {
				defer pending.Reopen(ctx, sink)
				if err := pending.CloseAppFirst(ctx); err != nil {
					pending.Cancel()
					sink.WriteString(macPatchSkipped(a.ReportName, err.Error()))
					return false, false
				}
			}
			sink.WriteString(formatCmd("mas", "update", a.Name))
			sink.Flush()
			out, err := runStreamingPatchCmd(sink, cmd)
			if err != nil && installOn && masInstallerRefused(out) {
				failures = append(failures, finishAppStoreInstall(ctx, sink, a, pending, pendingErr)...)
				return false, false
			}
			if pending != nil {
				pending.Cancel()
			}
			if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
				timeUp(actions[i:])
				return false, true
			}
			if err == nil {
				return true, false
			}
			if reason, ok := masRefusalReason(out, a.Name, a.ReportName); ok {
				sink.WriteString(macPatchSkipped(a.ReportName, reason))
				return false, false
			}
			sink.WriteString(macPatchSkipped(a.ReportName, "mas update failed: "+err.Error()))
			failures = append(failures, "mas update "+a.ReportName+": "+err.Error())
			return false, false
		}()
		if ranOK {
			ran = append(ran, a)
		}
		if stop {
			break
		}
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

const macPatchTimeLimit = "the patch run's time limit was reached before this app was updated"

const (
	masInstallerRefusedLine = "Error: PatchMon's build of mas does not run the App Store installer fallback; update this app in the App Store"
	masNotOwnedReason       = "the App Store would not download this app for the signed-in Apple Account, usually because that account does not own it; get it once in the App Store with this account, or update it from the account that owns it"
)

func masInstallerRefused(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == masInstallerRefusedLine {
			return true
		}
	}
	return false
}

func finishAppStoreInstall(ctx context.Context, sink *streamSink, a packages.MacOSPatchAction, pending appStorePendingInstall, startErr error) []string {
	if startErr != nil {
		logger.WithField("error", logutil.Sanitize(startErr.Error())).Warn("App Store install step did not start")
		sink.WriteString(macPatchSkipped(a.ReportName, "the agent did not install the App Store package: "+appStoreSkipReason(startErr)))
		return nil
	}
	sink.WriteString("Installing the App Store package mas downloaded for " + logutil.Sanitize(a.ReportName) + "\n")
	sink.Flush()
	version, err := pending.Finish(ctx, sink)
	if err == nil {
		sink.WriteString(macPatchInstalled(a.ReportName, version))
		return nil
	}
	var ie *macos.AppStoreInstallError
	isInstallErr := errors.As(err, &ie)
	reason := err.Error()
	switch {
	case isInstallErr:
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		sink.WriteString(macPatchSkipped(a.ReportName, macPatchTimeLimit))
		return nil
	case ctx.Err() != nil:
		return nil
	default:
		reason = "the agent could not install the App Store package: " + reason
	}
	logger.WithField("error", logutil.Sanitize(err.Error())).Warn("App Store install step did not install the package")
	sink.WriteString(macPatchSkipped(a.ReportName, reason))
	if ie == nil || ie.Failed {
		return []string{"App Store install " + a.ReportName + ": " + reason}
	}
	return nil
}

func masRefusalReason(output, adamID, reportName string) (string, bool) {
	failed, cancelled := false, false
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		failed = failed || line == "Error: Failed to update app for ADAM ID "+adamID
		cancelled = cancelled || (strings.HasPrefix(line, "Error Domain=ISErrorDomain Code=10 ") && strings.HasSuffix(line, "NSLocalizedFailureReason=User has cancelled install}"))
	}
	if failed && cancelled {
		return "the user chose Cancel when the App Store asked to quit " + reportName, true
	}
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

// softwareUpdateItemKind is the item kind of a softwareupdate install InstallHistory.plist confirmed;
// the server verifies rollout rings from these items.
const softwareUpdateItemKind = "softwareupdate"

// macPatchConfirmed is the human-readable line for a confirmed softwareupdate install.
func macPatchConfirmed(name, version string) string {
	return fmt.Sprintf("PATCHMON: confirmed %s %s\n", logutil.Sanitize(name), macPatchVersion(version))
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
