//go:build !windows

package commands

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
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

// processGroupLeft reports whether anything is left in the command's process group. Ask right after the command has
// ended: the number stays taken only for as long as the group is not empty.
func processGroupLeft(cmd *exec.Cmd) bool {
	return inOwnProcessGroup(cmd) && syscall.Kill(-cmd.Process.Pid, 0) == nil
}

func freezeProcess(p *os.Process) error { return p.Signal(syscall.SIGSTOP) }

func thawProcess(p *os.Process) error { return p.Signal(syscall.SIGCONT) }
