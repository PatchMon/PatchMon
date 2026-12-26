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
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || !info.IsDir() || !patchDirOwned(st) || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s is a link or another account can change it, so it is not used. Remove it, and the agent creates it again", dir)
		}
	}
	return nil
}

var patchDirOwned = func(st *syscall.Stat_t) bool { return st.Uid == 0 }
