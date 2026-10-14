// Package macos reads macOS system state through Apple's own command-line tools.
package macos

import (
	"context"
	"os/exec"
	"time"
)

// Absolute paths, because launchd starts daemons with a minimal PATH.
const (
	SwVersPath         = "/usr/bin/sw_vers"
	SoftwareUpdatePath = "/usr/sbin/softwareupdate"
	SysctlPath         = "/usr/sbin/sysctl"
	ScutilPath         = "/usr/sbin/scutil"
	PlutilPath         = "/usr/bin/plutil"
	LaunchctlPath      = "/bin/launchctl"
	CodesignPath       = "/usr/bin/codesign"
)

const (
	quickTimeout = 30 * time.Second
	scanTimeout  = 5 * time.Minute
	killDelay    = 10 * time.Second
)

func boundedCommand(timeout time.Duration, name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = killDelay
	return cmd, cancel
}

func runOutput(timeout time.Duration, name string, args ...string) ([]byte, error) {
	cmd, cancel := boundedCommand(timeout, name, args...)
	defer cancel()
	return cmd.Output()
}
