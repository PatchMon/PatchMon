// Package macos reads macOS system state through Apple's own command-line tools.
package macos

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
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
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.Dir = "/"
	cmd.WaitDelay = killDelay
	return cmd, cancel
}

const maxCommandOutput = 4 << 20

func runOutput(timeout time.Duration, name string, args ...string) ([]byte, error) {
	cmd, cancel := boundedCommand(timeout, name, args...)
	defer cancel()
	return cappedOutput(cmd)
}

func cappedOutput(cmd *exec.Cmd) ([]byte, error) {
	out := &cappedBuffer{limit: maxCommandOutput}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return []byte(out.String()), err
	}
	if out.over {
		return nil, fmt.Errorf("%s printed more than %d bytes", filepath.Base(cmd.Path), maxCommandOutput)
	}
	return []byte(out.String()), nil
}

type cappedBuffer struct {
	buf   strings.Builder
	limit int
	over  bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room < len(p) {
		b.over = true
		b.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *cappedBuffer) String() string { return b.buf.String() }
