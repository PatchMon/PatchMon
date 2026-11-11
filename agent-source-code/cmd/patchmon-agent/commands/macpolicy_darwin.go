//go:build darwin

package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"patchmon-agent/internal/privileged"

	"golang.org/x/sys/unix"
)

const macPolicyDir = "/private/etc/patchmon"

var (
	macPolicyOwnerUID = fileOwnerUID
	macPolicyChown    = unix.Fchown
)

func writeDefaultMacPolicy() (bool, error) {
	return writeDefaultPolicyIn(macPolicyDir, filepath.Base(privileged.PolicyPath), privileged.DefaultMacPolicyYAML())
}

// writeDefaultPolicyIn writes name in dir only if it does not exist, and never
// replaces an existing file, whatever it is.
func writeDefaultPolicyIn(dir, name string, data []byte) (bool, error) {
	if err := checkTrustedPath(filepath.Dir(dir), macPolicyOwnerUID); err != nil {
		return false, err
	}
	if err := os.Mkdir(dir, 0o755); err == nil {
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return false, err
		}
		err = errors.Join(macPolicyChown(fd, 0, 0), unix.Fchmod(fd, 0o755))
		_ = unix.Close(fd)
		if err != nil {
			return false, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return false, err
	}
	if err := checkTrustedPath(dir, macPolicyOwnerUID); err != nil {
		return false, err
	}
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return false, err
	}
	defer func() { _ = unix.Close(dfd) }()
	var st unix.Stat_t
	if err := unix.Fstatat(dfd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return false, nil
	} else if !errors.Is(err, unix.ENOENT) {
		return false, err
	}
	tmp := "." + name + "-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	fd, err := unix.Openat(dfd, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return false, err
	}
	f := os.NewFile(uintptr(fd), tmp)
	_, werr := f.Write(data)
	err = errors.Join(werr, macPolicyChown(fd, 0, 0), unix.Fchmod(fd, 0o644), f.Sync(), f.Close())
	if err == nil {
		err = unix.RenameatxNp(dfd, tmp, dfd, name, unix.RENAME_EXCL)
	}
	if err != nil {
		_ = unix.Unlinkat(dfd, tmp, 0)
		if errors.Is(err, unix.EEXIST) {
			return false, nil
		}
		return false, fmt.Errorf("write %s: %w", filepath.Join(dir, name), err)
	}
	return true, nil
}
