package macos

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
)

const sudoPath = "/usr/bin/sudo"

var masCandidates = []string{"/opt/homebrew/bin/mas", "/usr/local/bin/mas"}

// adminGID is the macOS admin group. Homebrew makes its directories writable
// by admin, which only administrators (who can already sudo) belong to.
const adminGID = 80

// MasPath returns the resolved mas binary when it and every parent directory
// are owned by root or the console user and writable by nobody else but admin.
func MasPath(consoleUID uint32) (string, bool) {
	p, err := masPathErr(consoleUID)
	return p, err == nil
}

// MasUsable explains why an installed mas cannot be used, or returns nil.
func MasUsable(consoleUID uint32) error {
	_, err := masPathErr(consoleUID)
	return err
}

func masPathErr(consoleUID uint32) (string, error) {
	lastErr := errors.New("mas is not installed")
	for _, p := range masCandidates {
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			continue
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			continue
		}
		if err := trustedPath(resolved, 0, consoleUID); err != nil {
			lastErr = fmt.Errorf("mas at %s is not trusted: %w", resolved, err)
			continue
		}
		return resolved, nil
	}
	return "", lastErr
}

func trustedPath(path string, owners ...uint32) error {
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink", p)
		}
		uid, ok := fileUID(info)
		if !ok || !slices.Contains(owners, uid) {
			return fmt.Errorf("%s has an untrusted owner", p)
		}
		perm := info.Mode().Perm()
		if perm&0o002 != 0 {
			return fmt.Errorf("%s is writable by others", p)
		}
		if perm&0o020 != 0 {
			if gid, ok := fileGID(info); !ok || gid != adminGID {
				return fmt.Errorf("%s is writable by a group other than admin", p)
			}
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

func consoleUserArgs(cu ConsoleUser, tool string, args ...string) []string {
	argv := []string{
		"asuser", strconv.FormatUint(uint64(cu.UID), 10),
		sudoPath, "-n", "-u", cu.Name, "--",
		"/usr/bin/env", "-i",
		"HOME=" + cu.Home,
		"USER=" + cu.Name,
		"LOGNAME=" + cu.Name,
		"PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
		"NONINTERACTIVE=1",
		tool,
	}
	return append(argv, args...)
}

// ConsoleUserCommand runs tool as the console user in their GUI session. The App
// Store tools talk to per-user agents, which a plain setuid child cannot reach.
func ConsoleUserCommand(ctx context.Context, cu ConsoleUser, tool string, args ...string) (*exec.Cmd, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("running as the console user needs root")
	}
	cmd := exec.CommandContext(ctx, LaunchctlPath, consoleUserArgs(cu, tool, args...)...)
	cmd.Dir = cu.Home
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	cmd.WaitDelay = killDelay
	return cmd, nil
}
