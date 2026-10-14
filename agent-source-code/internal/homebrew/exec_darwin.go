//go:build darwin

package homebrew

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"
	"time"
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

// ownerUID returns the owner of path, refusing root.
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

// brewRunner is how brew is run: the binary, the prefix owner's identity and
// the environment it gets.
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
			if gids, err := u.GroupIds(); err == nil {
				for _, g := range gids {
					if n, err := strconv.ParseUint(g, 10, 32); err == nil {
						r.groups = append(r.groups, uint32(n))
					}
				}
			}
		case uint32(euid) != uid:
			return nil, fmt.Errorf("refusing to run Homebrew: prefix %s belongs to %s, not the current user", prefix, u.Username)
		}
		return r, nil
	}
	return nil, ErrNotInstalled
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

func (r *brewRunner) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, r.path, args...)
	cmd.Env = r.env()
	cmd.Dir = r.home
	cmd.WaitDelay = killDelay
	if r.asRoot {
		cmd.SysProcAttr = &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: r.uid, Gid: r.gid, Groups: r.groups},
		}
	}
	return cmd
}

// Command builds a brew invocation that runs as the Homebrew prefix owner
// with a clean environment. The caller owns ctx, stdout and stderr.
func Command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	r, err := locateBrew()
	if err != nil {
		return nil, err
	}
	return r.command(ctx, args...), nil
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
	cmd, err := Command(ctx, args...)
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
