//go:build darwin

package commands

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/macos"
)

func fileOwnerUID(info os.FileInfo) (uint32, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

func launchctl(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, macos.LaunchctlPath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("launchctl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func launchdLoaded() bool {
	_, err := launchctl("print", launchdTarget)
	return err == nil
}

func launchdInstall() error {
	if err := checkTrustedPath(macAgentBinary, fileOwnerUID); err != nil {
		return fmt.Errorf("refusing to install the service: %w", err)
	}
	if err := macos.CheckRootOnlyChain(context.Background(), macAgentBinary); err != nil {
		return fmt.Errorf("refusing to install the service: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(launchdLogPath), 0o750); err != nil {
		return err
	}
	if err := writeRootFile(launchdPlistPath, []byte(renderLaunchdPlist(macAgentBinary)), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", launchdPlistPath, err)
	}
	if launchdLoaded() {
		if _, err := launchctl("bootout", launchdTarget); err != nil {
			return err
		}
		waitForBootout()
	}
	if _, err := launchctl("enable", launchdTarget); err != nil {
		return err
	}
	_, err := launchctl("bootstrap", "system", launchdPlistPath)
	return err
}

// launchdMigratePlist adds keys newer agents write to a plist an older agent
// installed. launchd reads it at the next bootstrap; the running job is not reloaded.
func launchdMigratePlist() {
	current, err := os.ReadFile(launchdPlistPath)
	if err != nil {
		return
	}
	updated, ok := migrateLaunchdPlist(current, macAgentBinary)
	if !ok {
		return
	}
	if err := writeRootFile(launchdPlistPath, updated, 0o644); err != nil {
		logger.WithError(err).Warn("Could not add AssociatedBundleIdentifiers to the LaunchDaemon plist")
		return
	}
	logger.Info("Added AssociatedBundleIdentifiers to the LaunchDaemon plist")
}

func launchdUninstall() error {
	if launchdLoaded() {
		if _, err := launchctl("bootout", launchdTarget); err != nil {
			return err
		}
		waitForBootout()
	}
	if err := os.Remove(launchdPlistPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func waitForBootout() {
	for i := 0; i < 20 && launchdLoaded(); i++ {
		time.Sleep(250 * time.Millisecond)
	}
}

func launchdStatus() serviceStatus {
	st := serviceStatus{Label: launchdLabel, PlistPath: launchdPlistPath, BinaryPath: macAgentBinary}
	if _, err := os.Stat(launchdPlistPath); err == nil {
		st.Installed = true
	}
	if out, err := launchctl("print", launchdTarget); err == nil {
		parseLaunchctlPrint(out, &st)
	}
	st.EnrolmentLocked, _ = macos.EnrolmentLocked()
	return st
}

func launchdKickstartIfInstalled() error {
	if _, err := os.Stat(launchdPlistPath); err != nil {
		return nil
	}
	if launchdLoaded() {
		_, err := launchctl("kickstart", "-k", launchdTarget)
		return err
	}
	_, err := launchctl("bootstrap", "system", launchdPlistPath)
	return err
}

// launchdRestartSelf asks launchd to restart the running daemon. The helper is
// in its own session because launchd kills the job's process group.
func launchdRestartSelf() {
	cmd := exec.Command(macos.LaunchctlPath, "kickstart", "-k", launchdTarget)
	cmd.SysProcAttr = sysProcAttrForDetach()
	if err := cmd.Start(); err != nil {
		logger.WithError(err).Warn("launchctl kickstart failed, exiting for launchd KeepAlive to restart")
		os.Exit(0)
	}
	logger.Info("Requested launchd restart, exiting...")
	time.Sleep(5 * time.Second)
	os.Exit(0)
}

func writeRootFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chown(0, 0); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// verifyCodeSignature rejects a downloaded agent the kernel would SIGKILL on
// launch, and one not signed by the running binary's Developer ID team.
func verifyCodeSignature(newPath, runningPath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, infoErr := exec.CommandContext(ctx, macos.CodesignPath, "-dv", "--verbose=2", runningPath).CombinedOutput()
	if infoErr != nil && !strings.Contains(string(info), "not signed at all") {
		return fmt.Errorf("read signature of running agent: %w", infoErr)
	}
	if infoErr == nil && !strings.Contains(string(info), "TeamIdentifier=") {
		return errors.New("read signature of running agent: no TeamIdentifier in codesign output")
	}
	args := []string{"-v", "--strict"}
	team, err := parseCodesignTeam(string(info))
	switch {
	case err == nil:
		args = append(args, "-R="+updateSigningRequirement(team))
	case !errors.Is(err, errNoTeamIdentifier):
		return fmt.Errorf("read signature of running agent: %w", err)
	}
	args = append(args, newPath)
	out, err := exec.CommandContext(ctx, macos.CodesignPath, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("codesign verification failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
