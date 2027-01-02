//go:build !windows

package commands

import (
	"fmt"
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
	return !ok || st.Uid != 0 || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o022 != 0
}

// logFileUnsafe reports a log file root must not open: anything but a missing file or a
// root-owned regular file with one link, so a planted symlink, FIFO or hard link is never followed.
func logFileUnsafe(path string) bool {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false
	}
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return !ok || st.Uid != 0 || st.Nlink != 1
}

// openOwnedNoFollow opens a file the agent keeps beside its config without following a
// symlink, and refuses one owned by anybody but this user or root.
func openOwnedNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, perm)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || (int(st.Uid) != os.Geteuid() && st.Uid != 0) {
		_ = f.Close()
		return nil, fmt.Errorf("%s is not a regular file owned by this user or root", path)
	}
	return f, nil
}

func ownedRegularFile(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && ok && (int(st.Uid) == os.Geteuid() || st.Uid == 0)
}
