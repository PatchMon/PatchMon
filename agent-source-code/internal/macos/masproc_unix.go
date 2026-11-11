//go:build !windows

package macos

import "syscall"

// mas drops only its effective uid and gid, so it must not inherit root's
// supplementary groups (admin, wheel) for the work it does as the user.
func masSysProcAttr(cu ConsoleUser) (*syscall.SysProcAttr, error) {
	return &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 0, Gid: 0, Groups: []uint32{cu.GID}}}, nil
}
