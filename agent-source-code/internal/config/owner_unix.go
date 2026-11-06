//go:build !windows

package config

import (
	"os"
	"syscall"
)

func fileOwnerUID(info os.FileInfo) (int, int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

// Root rewriting a file the agent user owns must hand it back, or the agent can no longer read it.
func preserveOwner(tmpPath, target string) error {
	if os.Geteuid() != 0 {
		return nil
	}
	info, err := os.Lstat(target)
	if err != nil {
		return nil
	}
	uid, gid, ok := fileOwnerUID(info)
	if !ok || (uid == 0 && gid == 0) {
		return nil
	}
	return os.Lchown(tmpPath, uid, gid)
}
