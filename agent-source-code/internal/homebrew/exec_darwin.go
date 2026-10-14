//go:build darwin

package homebrew

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const killDelay = 10 * time.Second

var brewCandidates = []string{"/opt/homebrew/bin/brew", "/usr/local/bin/brew"}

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
	for _, candidate := range brewCandidates {
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
			continue
		}
		prefix := filepath.Dir(filepath.Dir(candidate))
		pinfo, err := os.Stat(prefix)
		if err != nil {
			return nil, fmt.Errorf("stat Homebrew prefix %s: %w", prefix, err)
		}
		st, ok := pinfo.Sys().(*syscall.Stat_t)
		if !ok {
			return nil, fmt.Errorf("cannot read owner of %s", prefix)
		}
		if st.Uid == 0 {
			return nil, fmt.Errorf("refusing to run Homebrew: prefix %s is owned by root", prefix)
		}
		u, err := user.LookupId(strconv.FormatUint(uint64(st.Uid), 10))
		if err != nil {
			return nil, fmt.Errorf("look up Homebrew owner uid %d: %w", st.Uid, err)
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
			uid:    st.Uid,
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
		case uint32(euid) != st.Uid:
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
