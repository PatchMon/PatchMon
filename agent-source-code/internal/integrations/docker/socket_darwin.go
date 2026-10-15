//go:build darwin

package docker

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"patchmon-agent/internal/macos"
)

func resolveEndpoint() (Endpoint, bool) {
	home, uid := "", uint32(0)
	if cu, err := macos.CurrentConsoleUser(); err == nil {
		home, uid = cu.Home, cu.UID
	}
	return discoverEndpoint(os.Getenv("DOCKER_HOST"), dockerSocketPath, home, isUnixSocket, func(p string) bool {
		return trustedHomeSocket(p, home, uid)
	})
}

func isUnixSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

// trustedHomeSocket accepts a socket only if it resolves, through any symlinked
// file or directory, to a path inside home that the home's owner owns.
func trustedHomeSocket(path, home string, uid uint32) bool {
	target, err := filepath.EvalSymlinks(path)
	if err != nil || !withinDir(home, target) {
		return false
	}
	info, err := os.Lstat(target)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && info.Mode()&os.ModeSocket != 0 && st.Uid == uid
}

func withinDir(dir, path string) bool {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(realDir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
