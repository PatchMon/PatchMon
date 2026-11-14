//go:build !windows

package privileged

import (
	"io/fs"
	"os"
	"syscall"
)

func untrustedPolicyFile(info fs.FileInfo) string {
	if !info.Mode().IsRegular() {
		return "is not a regular file"
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "has no ownership information"
	}
	if st.Uid != 0 {
		return "is not owned by root"
	}
	if info.Mode().Perm()&0o022 != 0 {
		return "is writable by group or others"
	}
	return ""
}

func extraHardLinks(info fs.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return !ok || uint64(st.Nlink) != 1
}

func openPolicyFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// OwnedByRoot reports whether info is a regular file owned by root that only root can write.
func OwnedByRoot(info fs.FileInfo) bool {
	return untrustedPolicyFile(info) == ""
}
