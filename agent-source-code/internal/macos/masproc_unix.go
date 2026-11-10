//go:build !windows

package macos

import (
	"fmt"
	"os/user"
	"strconv"
	"syscall"
)

var lookupUserGroups = func(uid uint32) ([]string, error) {
	u, err := user.LookupId(strconv.FormatUint(uint64(uid), 10))
	if err != nil {
		return nil, err
	}
	return u.GroupIds()
}

// mas drops only its effective uid and gid, so it must not inherit root's
// supplementary groups (admin, wheel) for the work it does as the user.
func masSysProcAttr(cu ConsoleUser) (*syscall.SysProcAttr, error) {
	ids, err := lookupUserGroups(cu.UID)
	if err != nil {
		return nil, fmt.Errorf("%w: groups of uid %d: %v", ErrAppStoreNoUser, cu.UID, err)
	}
	groups := make([]uint32, 0, len(ids))
	for _, id := range ids {
		g, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("%w: group id %q: %v", ErrAppStoreNoUser, id, err)
		}
		if g != 0 {
			groups = append(groups, uint32(g))
		}
	}
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: groups}}, nil
}
