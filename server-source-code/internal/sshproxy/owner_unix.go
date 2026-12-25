//go:build !windows

package sshproxy

import (
	"os"
	"syscall"
)

func keepOwner(f *os.File, st os.FileInfo) error {
	if o, ok := st.Sys().(*syscall.Stat_t); ok {
		return f.Chown(int(o.Uid), int(o.Gid))
	}
	return nil
}
