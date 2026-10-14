package macos

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const sudoPath = "/usr/bin/sudo"

var masCandidates = []string{"/opt/homebrew/bin/mas", "/usr/local/bin/mas"}

// MasPath returns the installed mas binary from a trusted location.
func MasPath() (string, bool) {
	for _, p := range masCandidates {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return p, true
		}
	}
	return "", false
}

// MasSignedIn reads `mas account`, which prints the Apple Account on success.
func MasSignedIn(out string) bool {
	out = strings.TrimSpace(out)
	lower := strings.ToLower(out)
	return out != "" && !strings.Contains(lower, "not signed in") && !strings.Contains(lower, "not supported") && !strings.Contains(lower, "error")
}

// consoleUserArgs builds the argv that runs a tool inside the console user's
// launchd session as that user, with a clean environment and no password prompt.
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
