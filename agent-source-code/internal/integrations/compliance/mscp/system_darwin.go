//go:build darwin

package mscp

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sirupsen/logrus"
)

//go:embed data/*.json.gz
var bundles embed.FS

const maxCheckOutput = 1 << 20

// New loads the embedded content for the running macOS version.
func New(logger *logrus.Logger) *Scanner {
	host, err := detectHost()
	if err != nil {
		return unavailable(logger, err.Error())
	}
	data, err := bundles.ReadFile(fmt.Sprintf("data/macos-%d.json.gz", host.OSMajor))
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
	h.ConsoleUser, h.ConsoleUID = consoleUser(ctx)
	return h, nil
}

func consoleUser(ctx context.Context) (string, string) {
	cmd := exec.CommandContext(ctx, "/usr/sbin/scutil")
	cmd.Stdin = strings.NewReader("show State:/Users/ConsoleUser\n")
	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	return parseConsoleUser(string(out))
}

func zshExecutor(ctx context.Context, script string, env []string) (string, int, error) {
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

type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}
