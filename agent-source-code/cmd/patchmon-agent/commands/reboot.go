package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sync"
	"time"

	"patchmon-agent/internal/client"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/system"
	"patchmon-agent/internal/winsec"
	"patchmon-agent/pkg/models"

	"github.com/shirou/gopsutil/v4/host"
)

// The agent reports rebooting before the restart can fire, so the delay is never shorter than this.
const minRebootDelaySeconds = 5

const (
	rebootRefused   = "refused"
	rebootFailed    = "failed"
	rebootCancelled = "cancelled"
)

var rebootIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// loadHostPolicy reads policy.yaml where this platform keeps it.
var loadHostPolicy = func() (privileged.Policy, []string) {
	if runtime.GOOS == "windows" {
		return loadWindowsPolicy(readWindowsPolicy, winsec.DataDirLabelled)
	}
	return privileged.LoadPolicy(privileged.PolicyPath)
}

// loadWindowsPolicy trusts policy.yaml only when read through the checked data directory handle
// and that directory carries the agent's integrity label.
func loadWindowsPolicy(read func() ([]byte, error), labelled func() (bool, error)) (privileged.Policy, []string) {
	data, err := read()
	if errors.Is(err, fs.ErrNotExist) {
		return privileged.DefaultPolicy(), nil
	}
	if err != nil {
		return privileged.ReportOnlyPolicy(), []string{fmt.Sprintf("policy.yaml cannot be trusted (%v); treating as report-only", err)}
	}
	ok, err := labelled()
	if err != nil || !ok {
		return privileged.ReportOnlyPolicy(), []string{"the PatchMon data directory is not locked down by the current installer; treating policy.yaml as report-only until the installer is run again"}
	}
	return privileged.ParsePolicy(data)
}

func hostPermissions() *models.HostPermissions {
	pol, _ := loadHostPolicy()
	p := pol.Effective(reportedPrivsep(pol))
	perms := &models.HostPermissions{
		Mode:                p.Mode,
		Privsep:             p.Privsep,
		AllowReboot:         p.AllowReboot,
		AllowPackageCleanup: p.AllowPackageCleanup,
		AllowPackagePurge:   p.AllowPackagePurge,
		AllowHooks:          p.AllowHooks,
		HooksRemoteManaged:  p.HooksRemoteManaged,
		Forced:              p.Forced,
		AllowCompliance:     p.AllowCompliance,
		AllowDockerSocket:   p.AllowDockerSocket,
		AllowVulnInventory:  p.AllowVulnInventory,
	}
	if isHypervisorNode() {
		perms.AllowGuestInventory, perms.AllowGuestSnapshots = &p.AllowGuestInventory, &p.AllowGuestSnapshots
		perms.GuestSnapshotMaxUsedPercent = &p.GuestSnapshotMaxUsedPercent
	}
	return perms
}

func clampRebootDelay(seconds int) int {
	return min(max(seconds, minRebootDelaySeconds), privileged.MaxRebootDelaySeconds)
}

func currentBootTime() *time.Time {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	secs, err := host.BootTimeWithContext(ctx)
	if err != nil || secs == 0 {
		return nil
	}
	t := time.Unix(int64(secs), 0).UTC()
	return &t
}

type rebootReporter func(status, message string, bootTime *time.Time) error

// countdownInAgent is true where the reboot command returns at once and the agent must wait out the delay itself.
var countdownInAgent = runtime.GOOS == "windows"

var abortReboot = func() error {
	return runRebootCommand(context.Background(), system.AbortWindowsRebootCommand())
}

// runRebootHost checks the host policy, reports rebooting, then asks for the restart.
// It first waits for an active patch run, and keeps patch runs and agent updates out until the host goes down.
func runRebootHost(ctx context.Context, delaySeconds int, pol privileged.Policy, runner privileged.Runner, report rebootReporter) error {
	delay := clampRebootDelay(delaySeconds)
	req := &privileged.Request{Op: privileged.OpSystemReboot, DelaySeconds: delay}
	if err := pol.Check(req); err != nil {
		return reportRebootEnd(report, rebootRefused, err)
	}
	end, err := beginReboot(ctx)
	switch {
	case ctx.Err() != nil && err != nil:
		return reportRebootEnd(report, rebootCancelled, errors.New("reboot cancelled from PatchMon"))
	case err != nil:
		return reportRebootEnd(report, rebootFailed, fmt.Errorf("reboot not started: %w", err))
	}
	defer end()
	if err := report("rebooting", "", currentBootTime()); err != nil {
		logger.WithError(err).Warn("reboot: could not report rebooting to the server; restarting anyway")
	}
	err = askForRestart(ctx, runner, req)
	if err == nil && countdownInAgent {
		if err := waitOutCountdown(ctx, delay, report); err != nil {
			return err
		}
	}
	if err == nil {
		waitForShutdown()
		return nil
	}
	var remote *privileged.RemoteError
	isRemote := errors.As(err, &remote)
	switch {
	case errors.Is(err, privileged.ErrRebootCancelled), isRemote && remote.Code == privileged.ExitCancelled:
		return reportRebootEnd(report, rebootCancelled, errors.New("reboot cancelled from PatchMon"))
	case isRemote && remote.Code == privileged.ExitPolicy, errors.Is(err, privileged.ErrRefusedByPolicy):
		return reportRebootEnd(report, rebootRefused, err)
	case errors.Is(err, privileged.ErrHelperDisconnected), ctx.Err() != nil && !isRemote:
		logger.WithError(err).Info("reboot: lost the helper connection after the reboot was accepted; the server completes the reboot from the next boot time")
		waitForShutdown()
		return err
	}
	return reportRebootEnd(report, rebootFailed, err)
}

// rebootCommandLimit is how long the restart command may take; rebootAnswerLimit is how long after the countdown
// the agent waits for the answer, so a command or a helper that never returns does not block the host for good.
var (
	rebootCommandLimit = 2 * time.Minute
	rebootAnswerLimit  = 5 * time.Minute
)

// askForRestart runs the reboot request and gives up on it when it outlasts its countdown.
func askForRestart(ctx context.Context, runner privileged.Runner, req *privileged.Request) error {
	limit := time.Duration(req.DelaySeconds)*time.Second + rebootAnswerLimit
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := runner.Run(runCtx, req, nil, nil)
		done <- err
	}()
	giveUp := time.NewTimer(limit)
	defer giveUp.Stop()
	select {
	case err := <-done:
		return err
	case <-giveUp.C:
		return fmt.Errorf("the host did not restart and the restart command gave no answer within %s", humanDuration(limit))
	}
}

// windowsPolicyRecheckLead is how long before the Windows countdown ends the agent checks policy.yaml again.
const windowsPolicyRecheckLead = 3 * time.Second

// rebootSettle is how long a requested restart may take to end this process.
var rebootSettle = 5 * time.Minute

func waitForShutdown() { _ = rebootSleep(context.Background(), rebootSettle) }

// waitOutCountdown holds the patch-run guard through the Windows shutdown countdown, aborting it on
// cancel or when policy.yaml no longer allows the reboot just before it fires.
func waitOutCountdown(ctx context.Context, delay int, report rebootReporter) error {
	abort := func(status string, cause error) error {
		if aerr := abortReboot(); aerr != nil {
			err := reportRebootEnd(report, rebootFailed, fmt.Errorf("the reboot could not be stopped: %w", aerr))
			waitForShutdown()
			return err
		}
		return reportRebootEnd(report, status, cause)
	}
	total := time.Duration(delay) * time.Second
	if err := rebootSleep(ctx, total-windowsPolicyRecheckLead); err != nil {
		return abort(rebootCancelled, errors.New("reboot cancelled from PatchMon"))
	}
	pol, _ := loadHostPolicy()
	if err := pol.Check(&privileged.Request{Op: privileged.OpSystemReboot, DelaySeconds: delay}); err != nil {
		return abort(rebootRefused, err)
	}
	if err := rebootSleep(ctx, windowsPolicyRecheckLead); err != nil {
		return abort(rebootCancelled, errors.New("reboot cancelled from PatchMon"))
	}
	return nil
}

func reportRebootEnd(report rebootReporter, status string, cause error) error {
	if err := report(status, cause.Error(), nil); err != nil {
		logger.WithError(err).Warn("reboot: could not report the outcome to the server")
	}
	return cause
}

var pendingReboots sync.Map

// registerReboot records a pending reboot so a reboot_cancel that arrives at once finds it.
func registerReboot(rebootID string) (context.Context, bool) {
	ctx, cancel := context.WithCancel(context.Background())
	if _, running := pendingReboots.LoadOrStore(rebootID, context.CancelFunc(cancel)); running {
		cancel()
		return nil, false
	}
	return ctx, true
}

func handleRebootHost(ctx context.Context, rebootID string, delaySeconds int) {
	defer func() {
		if v, ok := pendingReboots.LoadAndDelete(rebootID); ok {
			if cancel, ok := v.(context.CancelFunc); ok {
				cancel()
			}
		}
		applyDeferred()
	}()
	pol, warnings := loadHostPolicy()
	for _, w := range warnings {
		logger.Warn("reboot: " + logutil.Sanitize(w))
	}
	httpClient := client.New(cfgManager, logger)
	report := func(status, message string, bootTime *time.Time) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return httpClient.SendRebootStatus(ctx, rebootID, status, message, bootTime)
	}
	logger.WithField("reboot_id", logutil.Sanitize(rebootID)).WithField("delay_seconds", clampRebootDelay(delaySeconds)).Info("Reboot requested by the server")
	if err := runRebootHost(ctx, delaySeconds, pol, privRunner(), report); err != nil {
		logger.WithField("error", logutil.Sanitize(err.Error())).Warn("reboot_host was not carried out")
	}
}

func handleRebootCancel(rebootID string) {
	v, ok := pendingReboots.Load(rebootID)
	if !ok {
		logger.WithField("reboot_id", logutil.Sanitize(rebootID)).Info("reboot_cancel: no pending reboot with that ID")
		return
	}
	if cancel, ok := v.(context.CancelFunc); ok {
		cancel()
	}
}

var rebootSleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

var runRebootCommand = func(ctx context.Context, argv []string) error {
	ctx, cancel := context.WithTimeout(ctx, rebootCommandLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("%s did not finish within %s", filepath.Base(argv[0]), humanDuration(rebootCommandLimit))
	}
	if err != nil {
		return fmt.Errorf("%s failed: %w: %s", filepath.Base(argv[0]), err, logutil.Sanitize(string(out)))
	}
	return nil
}

// performReboot restarts the host after delaySeconds. Windows schedules the delay itself.
// policyPath is the file the helper checked; empty means this platform's own.
func performReboot(ctx context.Context, delaySeconds int, policyPath string) error {
	argv, err := system.RebootCommand(system.LocalRebootTarget(runtime.GOOS), delaySeconds)
	if err != nil {
		return err
	}
	restartsUnderWay.Add(1)
	defer restartsUnderWay.Add(-1)
	if runtime.GOOS != "windows" {
		if err := rebootSleep(ctx, time.Duration(delaySeconds)*time.Second); err != nil {
			return fmt.Errorf("%w: %w", privileged.ErrRebootCancelled, err)
		}
	}
	var pol privileged.Policy
	if policyPath != "" {
		pol, _ = privileged.LoadPolicy(policyPath)
	} else {
		pol, _ = loadHostPolicy()
	}
	if err := pol.Check(&privileged.Request{Op: privileged.OpSystemReboot, DelaySeconds: delaySeconds}); err != nil {
		return fmt.Errorf("%w: %w", privileged.ErrRefusedByPolicy, err)
	}
	switch busy, err := guestTaskRunning(context.WithoutCancel(ctx)); {
	case err != nil:
		return fmt.Errorf("the host was not restarted, because PatchMon could not check whether a snapshot of a guest is under way: %w", err)
	case busy:
		return errors.New(msgSnapshotUnderWay)
	}
	return runRebootCommand(context.WithoutCancel(ctx), argv)
}
