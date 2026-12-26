//go:build !windows

package commands

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"patchmon-agent/internal/procgroup"
)

func inOwnProcessGroup(cmd *exec.Cmd) bool {
	return cmd.Process != nil && cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid
}

// setOwnProcessGroup starts cmd in a process group of its own, so a stop or timeout reaches every child.
func setOwnProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	if !cmd.SysProcAttr.Setsid {
		cmd.SysProcAttr.Setpgid = true
	}
}

func signalProcessGroup(cmd *exec.Cmd, kill bool) error {
	sig := syscall.SIGINT
	if kill {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(-cmd.Process.Pid, sig); errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	} else if err != nil {
		return err
	}
	return nil
}

// killsLeftovers is false on macOS, where an interrupted Homebrew may leave an installer at work. Elsewhere no package
// manager is left when endProcessGroup is called.
var killsLeftovers = runtime.GOOS != "darwin"

// endProcessGroup waits for what an interrupted command has left in its process group.
func endProcessGroup(cmd *exec.Cmd) {
	for start := time.Now(); syscall.Kill(-cmd.Process.Pid, 0) == nil; time.Sleep(100 * time.Millisecond) {
		if procgroup.Stopping() || killsLeftovers && time.Since(start) >= patchStepWaitDelay {
			_ = signalProcessGroup(cmd, true)
			return
		}
	}
}
