//go:build !windows

package privileged

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var ownerUID = func(info fs.FileInfo) (uint32, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return st.Uid, true
}

func untrustedPolicyFile(info fs.FileInfo) string {
	if !info.Mode().IsRegular() {
		return "is not a regular file"
	}
	uid, ok := ownerUID(info)
	if !ok {
		return "has no ownership information"
	}
	if uid != 0 {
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

const maxPathLinks = 40

// rootOnlyDir reports whether only root can create, replace or rename anything on the way to dir, through
// every symlink. A second hard link to a file there does not mean that somebody else put the file in place.
func rootOnlyDir(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	rootOnly := func(p string) bool {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			return false
		}
		uid, ok := ownerUID(info)
		return ok && uid == 0 && info.Mode().Perm()&0o022 == 0
	}
	at, rest, links := "/", strings.Split(dir, "/"), 0
	for {
		if !rootOnly(at) {
			return false
		}
		for len(rest) > 0 && (rest[0] == "" || rest[0] == ".") {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return true
		}
		next := filepath.Join(at, rest[0])
		rest = rest[1:]
		target, err := os.Readlink(next)
		if err != nil {
			at = next
			continue
		}
		if links++; links > maxPathLinks {
			return false
		}
		if filepath.IsAbs(target) {
			at = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
}

func openPolicyFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// OwnedByRoot reports whether info is a regular file owned by root that only root can write.
func OwnedByRoot(info fs.FileInfo) bool {
	return untrustedPolicyFile(info) == ""
}
