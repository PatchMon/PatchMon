//go:build !windows

package commands

import (
	"os"
	"syscall"
)

// Root appending to a log file in a directory the agent user owns could be steered
// by a symlink there, so root logs to stderr on those hosts.
func logDirForeignOwned(dir string) bool {
	info, err := os.Lstat(dir)
	if err != nil {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return !ok || st.Uid != 0 || info.Mode()&os.ModeSymlink != 0
}
