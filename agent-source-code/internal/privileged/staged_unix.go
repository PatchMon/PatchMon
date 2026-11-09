//go:build !windows

package privileged

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// OpenStaged opens dir/name refusing symlinks, hard links and files not owned by ownerUID.
func OpenStaged(dir, name string, ownerUID int) (*os.File, error) {
	if name == "" || strings.ContainsRune(name, '/') || name == "." || name == ".." {
		return nil, fmt.Errorf("invalid staged file name %q", name)
	}
	dfd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening staging directory %s: %w", dir, err)
	}
	defer func() { _ = unix.Close(dfd) }()
	var dst unix.Stat_t
	if err := unix.Fstat(dfd, &dst); err != nil {
		return nil, err
	}
	if int(dst.Uid) != 0 && int(dst.Uid) != ownerUID {
		return nil, fmt.Errorf("staging directory %s has an unexpected owner", dir)
	}
	fd, err := unix.Openat(dfd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("opening staged file: %w", err)
	}
	f := os.NewFile(uintptr(fd), dir+"/"+name)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = f.Close()
		return nil, err
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		err = errors.New("staged file is not a regular file")
	case st.Nlink != 1:
		err = errors.New("staged file has more than one link")
	case int(st.Uid) != ownerUID:
		err = errors.New("staged file is not owned by the agent user")
	case st.Size > MaxStagedBytes:
		err = fmt.Errorf("staged file is larger than %d bytes", MaxStagedBytes)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
