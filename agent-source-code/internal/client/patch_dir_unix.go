//go:build !windows

package client

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

var patchDirUser = os.Geteuid

// checkPatchDir stops root from working in a results folder that is a link or that another account can change.
// Parent first: once root alone can change a folder, nobody can swap what is inside it.
func (c *Client) checkPatchDir() error {
	if patchDirUser() != 0 {
		return nil
	}
	for _, dir := range []string{c.patchStateDir, c.patchOutboxDir()} {
		info, err := os.Lstat(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || info.Mode()&os.ModeSymlink != 0 || !patchDirOwned(st) || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%w: %s. This is usually left by a conversion to the patchmon user that did not finish. The reason is in the harden message of the last agent start: fix it and restart the agent", errPatchDirRefused, dir)
		}
		if !info.IsDir() {
			return &os.PathError{Op: "open", Path: dir, Err: syscall.ENOTDIR}
		}
	}
	return nil
}

var patchDirOwned = func(st *syscall.Stat_t) bool { return st.Uid == 0 }
