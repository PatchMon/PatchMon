//go:build linux || darwin

package vulninv

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func run(ctx context.Context, name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	cmd := groupCommand(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "DEBIAN_FRONTEND=noninteractive", "PAGER=cat")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return stdout.String(), fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return stdout.String(), nil
}

// groupCommand runs the child in its own process group and kills the whole group on timeout, so helpers it spawns do not outlive it.
func groupCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func loginShell(s string) bool {
	return s != "" && !strings.HasSuffix(s, "/nologin") && !strings.HasSuffix(s, "/false") && s != "/bin/sync"
}

func hasKeys(home string) bool {
	for _, n := range []string{"authorized_keys", "authorized_keys2"} {
		if fi, err := os.Stat(filepath.Join(home, ".ssh", n)); err == nil && fi.Size() > 0 {
			return true
		}
	}
	return false
}
