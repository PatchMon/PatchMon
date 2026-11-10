package macos

import (
	"errors"
	"os"
	"os/user"
	"syscall"
)

// RunMasAsUser permanently becomes the console user and replaces the process
// with the bundled `mas update` for adamID. It returns only on failure.
func RunMasAsUser(uidArg, gidArg, adamID string) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return ErrAppStoreNeedsRoot
	}
	cu, err := ParseMasAsUserArgs(uidArg, gidArg, adamID, user.LookupId)
	if err != nil {
		return err
	}
	if err := rootOnlyPath(bundledMasPath, masOwners...); err != nil {
		return err
	}
	uid, gid := int(cu.UID), int(cu.GID)
	if err := syscall.Setgroups([]int{gid}); err != nil {
		return err
	}
	if err := syscall.Setgid(gid); err != nil {
		return err
	}
	if err := syscall.Setuid(uid); err != nil {
		return err
	}
	if syscall.Getuid() != uid || syscall.Geteuid() != uid || syscall.Getgid() != gid || syscall.Getegid() != gid {
		return errors.New("could not become the console user")
	}
	if syscall.Setuid(0) == nil || syscall.Seteuid(0) == nil || syscall.Setgid(0) == nil || syscall.Setegid(0) == nil {
		return errors.New("root could be regained after dropping privileges")
	}
	if groups, err := syscall.Getgroups(); err != nil || len(groups) != 1 || groups[0] != gid {
		return errors.New("supplementary groups are not only the user's primary group")
	}
	return syscall.Exec(bundledMasPath, []string{"mas", "update", "--", adamID}, MasUserEnv(cu))
}
