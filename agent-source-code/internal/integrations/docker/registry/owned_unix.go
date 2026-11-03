//go:build !windows

package registry

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// readOwnedRegularFile opens without following a symlink or blocking on a FIFO,
// then requires a regular file owned by uid.
func readOwnedRegularFile(path string, uid uint32, limit int64) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || st.Uid != uid {
		return nil, fmt.Errorf("not a regular file owned by uid %d", uid)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("larger than %d bytes", limit)
	}
	return io.ReadAll(io.LimitReader(f, limit))
}
