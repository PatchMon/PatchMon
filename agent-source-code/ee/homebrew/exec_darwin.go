//go:build darwin

package homebrew

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strconv"
	"syscall"
	"time"

	"patchmon-agent/internal/procgroup"
)

const killDelay = 10 * time.Second

// brewLayout is a trusted brew location. Ownership is read from the Homebrew
// repository: on Intel the prefix /usr/local stays root-owned.
type brewLayout struct {
	brew   string
	prefix string
	repo   string
}

var brewLayouts = []brewLayout{
	{brew: "/opt/homebrew/bin/brew", prefix: "/opt/homebrew", repo: "/opt/homebrew"},
	{brew: "/usr/local/bin/brew", prefix: "/usr/local", repo: "/usr/local/Homebrew"},
}

func ownerUID(path string) (uint32, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, fmt.Errorf("stat Homebrew repository %s: %w", path, err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("cannot read owner of %s", path)
	}
	if st.Uid == 0 {
		return 0, fmt.Errorf("refusing to run Homebrew: %s is owned by root", path)
	}
	return st.Uid, nil
}

type brewRunner struct {
	path   string
	prefix string
	uid    uint32
	gid    uint32
	groups []uint32
	home   string
	user   string
	asRoot bool
}

func locateBrew() (*brewRunner, error) {
	for _, layout := range brewLayouts {
		info, err := os.Stat(layout.brew)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			continue
		}
		candidate, prefix := layout.brew, layout.prefix
		uid, err := ownerUID(layout.repo)
		if err != nil {
			return nil, err
		}
		u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
		if err != nil {
			return nil, fmt.Errorf("look up Homebrew owner uid %d: %w", uid, err)
		}
		if u.HomeDir == "" {
			return nil, fmt.Errorf("homebrew owner %s has no home directory", u.Username)
		}
		gid, err := strconv.ParseUint(u.Gid, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("parse gid of %s: %w", u.Username, err)
		}
		r := &brewRunner{
			path:   candidate,
			prefix: prefix,
			uid:    uid,
			gid:    uint32(gid),
			home:   u.HomeDir,
			user:   u.Username,
		}
		euid := os.Geteuid()
		switch {
		case euid == 0:
			r.asRoot = true
			gids, _ := u.GroupIds()
			r.groups = processGroups(r.gid, gids)
		case uint32(euid) != uid:
			return nil, fmt.Errorf("refusing to run Homebrew: prefix %s belongs to %s, not the current user", prefix, u.Username)
		}
		return r, nil
	}
	return nil, ErrNotInstalled
}

const (
	adminGID = 80
	// macOS refuses to start a process with more groups than this (NGROUPS_MAX).
	maxProcessGroups = 16
)

// processGroups returns the groups brew runs with: the primary group, admin
// when the user has it, then the user's others as far as macOS allows.
func processGroups(primary uint32, ids []string) []uint32 {
	member := make([]uint32, 0, len(ids))
	for _, id := range ids {
		if n, err := strconv.ParseUint(id, 10, 32); err == nil {
			member = append(member, uint32(n))
		}
	}
	groups := []uint32{primary}
	if primary != adminGID && slices.Contains(member, adminGID) {
		groups = append(groups, adminGID)
	}
	for _, g := range member {
		if len(groups) == maxProcessGroups {
			break
		}
		if !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	return groups
}

func (r *brewRunner) env() []string {
	return []string{
		"HOME=" + r.home,
		"USER=" + r.user,
		"LOGNAME=" + r.user,
		"PATH=" + r.prefix + "/bin:" + r.prefix + "/sbin:/usr/bin:/bin:/usr/sbin:/sbin",
		"HOMEBREW_NO_AUTO_UPDATE=1",
		"HOMEBREW_NO_ANALYTICS=1",
		"HOMEBREW_NO_ENV_HINTS=1",
		"HOMEBREW_NO_INSTALL_CLEANUP=1",
		"HOMEBREW_NO_INSTALL_UPGRADE=1",
		"NONINTERACTIVE=1",
	}
}

func (r *brewRunner) command(ctx context.Context, args ...string) (*exec.Cmd, func()) {
	ctx, release := live.Track(ctx)
	cmd := exec.CommandContext(ctx, r.path, args...)
	cmd.Env = r.env()
	cmd.Dir = r.home
	cmd.WaitDelay = killDelay
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if r.asRoot {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: r.uid, Gid: r.gid, Groups: r.groups}
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return cmd, release
}

var live = procgroup.Default

// Command builds a brew invocation that runs as the Homebrew prefix owner
// with a clean environment. The caller owns ctx, stdout and stderr, and calls
// release once the command has been waited on.
func Command(ctx context.Context, args ...string) (cmd *exec.Cmd, release func(), err error) {
	r, err := locateBrew()
	if err != nil {
		return nil, func() {}, err
	}
	cmd, release = r.command(ctx, args...)
	return cmd, release, nil
}

// Status returns nil when a usable Homebrew install exists, or why not.
func Status() error {
	_, err := locateBrew()
	return err
}

// Run runs brew with a deadline and returns stdout.
func Run(timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd, release, err := Command(ctx, args...)
	defer release()
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return out, fmt.Errorf("brew %s: %w: %s", args[0], err, truncateStderr(exitErr.Stderr))
		}
		return out, fmt.Errorf("brew %s: %w", args[0], err)
	}
	return out, nil
}

func truncateStderr(b []byte) string {
	const maxLen = 512
	if len(b) > maxLen {
		b = b[:maxLen]
	}
	return string(b)
}
