package system

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

// RebootTarget describes the host the reboot command is built for.
type RebootTarget struct {
	GOOS    string
	Systemd bool
	// LookPath resolves a command name; nil means exec.LookPath.
	LookPath func(string) (string, error)
}

// LocalRebootTarget describes this host.
func LocalRebootTarget(goos string) RebootTarget {
	_, err := os.Stat("/run/systemd/system")
	return RebootTarget{GOOS: goos, Systemd: err == nil}
}

// ErrNoRebootCommand is returned when the host has no command that can restart it.
var ErrNoRebootCommand = errors.New("no reboot command found on this host")

// RebootCommand returns the argv that restarts the host. Only Windows takes the delay itself;
// elsewhere the caller waits delaySeconds and then runs the command.
func RebootCommand(t RebootTarget, delaySeconds int) ([]string, error) {
	look := t.LookPath
	if look == nil {
		look = exec.LookPath
	}
	switch t.GOOS {
	case "windows":
		return []string{windowsShutdown(), "/r", "/t", strconv.Itoa(delaySeconds), "/c", "PatchMon"}, nil
	case "linux":
		if t.Systemd {
			if p, err := look("systemctl"); err == nil {
				return []string{p, "reboot"}, nil
			}
		}
		if p, err := look("shutdown"); err == nil {
			return []string{p, "-r", "now"}, nil
		}
		if p, err := look("reboot"); err == nil {
			return []string{p}, nil
		}
		return nil, ErrNoRebootCommand
	default:
		p, err := look("shutdown")
		if err != nil {
			return nil, ErrNoRebootCommand
		}
		return []string{p, "-r", "now"}, nil
	}
}

// AbortWindowsRebootCommand cancels a pending Windows shutdown countdown.
func AbortWindowsRebootCommand() []string {
	return []string{windowsShutdown(), "/a"}
}

func windowsShutdown() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "shutdown.exe")
	}
	return `C:\Windows\System32\shutdown.exe`
}
