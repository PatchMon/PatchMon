//go:build !windows

package sshproxy

import (
	"os"
	"syscall"
)

// chown is a var so a test can refuse it.
var chown = (*os.File).Chown

func keepOwner(f *os.File, st os.FileInfo) error {
	if o, ok := st.Sys().(*syscall.Stat_t); ok {
		return chown(f, int(o.Uid), int(o.Gid))
	}
	return nil
}
