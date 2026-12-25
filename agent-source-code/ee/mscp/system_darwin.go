//go:build darwin

package mscp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/ee/macos"
	content "patchmon-agent/internal/integrations/compliance/mscp"
	"patchmon-agent/internal/procgroup"

	"github.com/sirupsen/logrus"
)

var bundles = content.Content

const maxCheckOutput = 1 << 20

// New loads the embedded content for the running macOS version.
func New(logger *logrus.Logger) *Scanner {
	host, err := detectHost()
	if err != nil {
		return unavailable(logger, err.Error())
	}
	data, err := bundles.ReadFile(fmt.Sprintf("data/macos-%d.json", host.OSMajor))
	if err != nil {
		return unavailable(logger, fmt.Sprintf("macOS %s is not supported by the bundled mSCP content", host.OSVersion))
	}
	b, err := DecodeBundle(bytes.NewReader(data))
	if err != nil {
		return unavailable(logger, err.Error())
	}
	return newScanner(logger, b, host, zshExecutor)
}

func detectHost() (Host, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
	if err != nil {
		return Host{}, fmt.Errorf("cannot determine macOS version: %w", err)
	}
	ver := strings.TrimSpace(string(out))
	major, err := strconv.Atoi(strings.SplitN(ver, ".", 2)[0])
	if err != nil {
		return Host{}, fmt.Errorf("unexpected macOS version %q", ver)
	}
	h := Host{OSVersion: ver, OSMajor: major, Arch: "i386"}
	if runtime.GOARCH == "arm64" {
		h.Arch = "arm64"
	}
	if cu, err := macos.CurrentConsoleUser(); err == nil {
		h.ConsoleUser, h.ConsoleUID = cu.Name, strconv.FormatUint(uint64(cu.UID), 10)
	}
	return h, nil
}

var groups = procgroup.Default

func agentStopping() bool { return groups.Stopping() }

func zshExecutor(ctx context.Context, script string, env []string) (string, int, error) {
	ctx, release := groups.Track(ctx)
	defer release()
	cmd := exec.CommandContext(ctx, "/bin/zsh", "--no-rcs", "-c", script)
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
	var stdout limitedBuffer
	stdout.limit = maxCheckOutput
	cmd.Stdout = &stdout
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && ctx.Err() == nil {
		return stdout.String(), exitErr.ExitCode(), nil
	}
	if err != nil {
		return stdout.String(), -1, err
	}
	return stdout.String(), 0, nil
}

// The buffer is a named field: embedding it promotes ReadFrom, which io.Copy uses instead of Write.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }
