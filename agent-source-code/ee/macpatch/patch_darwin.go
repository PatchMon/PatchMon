//go:build darwin

// Package macpatch runs a macOS patch plan: Homebrew, softwareupdate and the App Store.
package macpatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"patchmon-agent/ee/homebrew"
	"patchmon-agent/ee/macos"
	"patchmon-agent/ee/macpackages"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// Sink receives the run's output.
type Sink interface {
	io.Writer
	WriteString(string)
	Flush()
}

// Runner runs a plan with what the agent provides.
type Runner struct {
	Logger *logrus.Logger
	Sink   Sink
	// Stream runs cmd, copies its output to Sink and returns it.
	Stream func(cmd *exec.Cmd) (string, error)
	// FormatCmd is the output line that shows a command.
	FormatCmd   func(name string, args ...string) string
	AgentBinary string
}

// RunPlan runs the plan; confirm gets each softwareupdate item InstallHistory.plist shows installed.
func (r *Runner) RunPlan(ctx context.Context, mgr *macpackages.MacOSManager, plan macpackages.MacOSPatchPlan, dryRun bool, confirm func(models.PatchRunItem)) error {
	sink, logger := r.Sink, r.Logger
	var failures []string

	runBrew := func(kind string, actions []macpackages.MacOSPatchAction) {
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
				sink.WriteString(SkippedLine(a.ReportName, "Homebrew is not usable: "+err.Error()))
			}
			return
		}
		sink.WriteString(r.FormatCmd("brew", args...))
		sink.Flush()
		if _, err := r.Stream(cmd); err != nil {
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
	runBrew(macpackages.BrewKindFormula, plan.Formulae)
	runBrew(macpackages.BrewKindCask, plan.Casks)

	if !dryRun && len(plan.Formulae)+len(plan.Casks) > 0 {
		after, _ := mgr.Inventory(false)
		for _, a := range append(append([]macpackages.MacOSPatchAction{}, plan.Formulae...), plan.Casks...) {
			item, found := after.Brew.LookupKind(a.Kind, a.Name)
			switch {
			case !after.BrewAvailable || !found:
				sink.WriteString(SkippedLine(a.ReportName, macPatchUnconfirmed))
			case item.Outdated:
				sink.WriteString(SkippedLine(a.ReportName, "upgrade did not complete"))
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
			sink.WriteString(SkippedLine(a.ReportName, "softwareupdate needs the agent to run as root"))
			failures = append(failures, "softwareupdate requires root")
			continue
		}
		args := []string{"--install", a.Name, "--agree-to-license"}
		sink.WriteString(r.FormatCmd("softwareupdate", args...))
		sink.Flush()
		started := time.Now().Add(-time.Minute)
		cmd := exec.CommandContext(ctx, softwareUpdateBin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "HOME=/var/root"}
		if _, err := r.Stream(cmd); err != nil {
			sink.WriteString(SkippedLine(a.ReportName, "softwareupdate failed: "+err.Error()))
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

	failures = append(failures, r.runMacOSAppStore(ctx, mgr, plan.AppStore, dryRun)...)

	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return ctx.Err()
}

const (
	macPatchUnconfirmed     = "could not confirm upgrade"
	appStorePolicyUntrusted = "the agent does not trust /etc/patchmon/policy.yaml, which decides how App Store updates run"
)

var (
	prepareAppStoreUpdates = macos.PrepareAppStoreUpdates
	readInstallHistory     = macos.ReadInstallHistory
	softwareUpdateBin      = macos.SoftwareUpdatePath
	geteuid                = os.Geteuid
	appStoreUpdateCommand  = macos.AppStoreUpdateCommand
	appStoreAutoUpdate     = macos.AppStoreAutoUpdate
	appStoreUnprivileged   = macos.AppStoreUnprivilegedCommand
	keptAppStoreRuns       = macos.KeptAppStoreRuns
	appStorePolicy         = func() privileged.Policy {
		pol, _ := privileged.LoadPolicy(privileged.PolicyPath)
		return pol
	}
	startAppStoreInstall = func(ctx context.Context, cu macos.ConsoleUser, a macpackages.MacOSPatchAction, agentBinary string) (appStorePendingInstall, error) {
		apps, err := macos.ListAppStoreApps()
		if err != nil {
			return nil, err
		}
		s, err := macos.StartAppStoreInstall(ctx, cu, a.Name, a.Version, agentBinary, apps)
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

func (r *Runner) runMacOSAppStore(ctx context.Context, mgr *macpackages.MacOSManager, actions []macpackages.MacOSPatchAction, dryRun bool) []string {
	sink, logger := r.Sink, r.Logger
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
			sink.WriteString(SkippedLine(a.ReportName, reason))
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
	pol := appStorePolicy()
	if pol.Forced {
		logger.Warn("Skipping App Store updates: " + appStorePolicyUntrusted)
		for _, a := range actions {
			sink.WriteString(SkippedLine(a.ReportName, appStorePolicyUntrusted))
		}
		return nil
	}
	dropRoot := pol.MacOSMasDropRoot
	if dropRoot {
		sink.WriteString("App Store updates run without root (macos_mas_drop_root in /etc/patchmon/policy.yaml)\n")
		build = func(ctx context.Context, cu macos.ConsoleUser, adamID string) (*exec.Cmd, error) {
			return appStoreUnprivileged(ctx, cu, adamID, r.AgentBinary)
		}
	}
	installOn := false
	switch {
	case !pol.MacOSAppStoreInstall:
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
	var ran []macpackages.MacOSPatchAction
	timeUp := func(rest []macpackages.MacOSPatchAction) {
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return
		}
		for _, a := range rest {
			sink.WriteString(SkippedLine(a.ReportName, macPatchTimeLimit))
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
			sink.WriteString(SkippedLine(a.ReportName, appStoreSkipReason(err)))
			continue
		}
		ranOK, stop := func() (bool, bool) {
			var pending appStorePendingInstall
			var pendingErr error
			if installOn {
				pending, pendingErr = startAppStoreInstall(ctx, cu, a, r.AgentBinary)
			}
			if pending != nil && pendingErr == nil {
				defer pending.Reopen(ctx, sink)
				if err := pending.CloseAppFirst(ctx); err != nil {
					pending.Cancel()
					sink.WriteString(SkippedLine(a.ReportName, err.Error()))
					return false, false
				}
			}
			sink.WriteString(r.FormatCmd("mas", "update", a.Name))
			sink.Flush()
			out, err := r.Stream(cmd)
			if err != nil && installOn && masInstallerRefused(out) {
				failures = append(failures, r.finishAppStoreInstall(ctx, a, pending, pendingErr)...)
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
				sink.WriteString(SkippedLine(a.ReportName, reason))
				return false, false
			}
			sink.WriteString(SkippedLine(a.ReportName, "mas update failed: "+err.Error()))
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
			sink.WriteString(SkippedLine(a.ReportName, macPatchUnconfirmed))
		case macos.CompareLooseVersions(installed, a.Version) < 0:
			sink.WriteString(SkippedLine(a.ReportName, "upgrade did not complete"))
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

func (r *Runner) finishAppStoreInstall(ctx context.Context, a macpackages.MacOSPatchAction, pending appStorePendingInstall, startErr error) []string {
	sink, logger := r.Sink, r.Logger
	if startErr != nil {
		logger.WithField("error", logutil.Sanitize(startErr.Error())).Warn("App Store install step did not start")
		sink.WriteString(SkippedLine(a.ReportName, "the agent did not install the App Store package: "+appStoreSkipReason(startErr)))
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
		sink.WriteString(SkippedLine(a.ReportName, macPatchTimeLimit))
		return nil
	case ctx.Err() != nil:
		return nil
	default:
		reason = "the agent could not install the App Store package: " + reason
	}
	logger.WithField("error", logutil.Sanitize(err.Error())).Warn("App Store install step did not install the package")
	sink.WriteString(SkippedLine(a.ReportName, reason))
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

// SkippedLine is the output line for a package the run did not patch.
func SkippedLine(name, reason string) string {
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
