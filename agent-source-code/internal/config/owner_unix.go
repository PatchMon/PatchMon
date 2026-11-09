//go:build !windows

package config

import (
	"errors"
	"os"
	"syscall"

	"patchmon-agent/internal/privileged"

	"github.com/spf13/viper"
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

var privsepMarker = privileged.MarkerPath

func privsepHost() bool {
	info, err := os.Lstat(privsepMarker)
	return err == nil && privileged.OwnedByRoot(info)
}

func readConfigNoFollow(v *viper.Viper, path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("config file is not a regular file")
	}
	return v.ReadConfig(f)
}
