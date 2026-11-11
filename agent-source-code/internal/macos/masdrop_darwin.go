package macos

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"time"
)

const (
	osascriptPath  = "/usr/bin/osascript"
	openPath       = "/usr/bin/open"
	mdimportPath   = "/usr/bin/mdimport"
	getconfPath    = "/usr/bin/getconf"
	lsregisterPath = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
)

const (
	collectPoll          = 200 * time.Millisecond
	collectDownloadLimit = 40 * time.Minute
	collectLimit         = collectDownloadLimit + askPromptLimit + time.Minute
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
	if err := dropToUser(cu); err != nil {
		return err
	}
	return syscall.Exec(bundledMasPath, []string{"mas", "update", "--", adamID}, MasUserEnv(cu))
}

// RunMasStepAsUser permanently becomes the console user and runs one App Store
// install step. Everything it does is done with only that user's rights.
func RunMasStepAsUser(args []string) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return ErrAppStoreNeedsRoot
	}
	st, err := parseMasStepArgs(args, user.LookupId)
	if err != nil {
		return err
	}
	if err := dropToUser(st.User); err != nil {
		return err
	}
	env := stepUserEnv(st.User)
	switch st.Step {
	case masStepCollect:
		cache, err := userCacheDir(env)
		if err != nil {
			return err
		}
		return collectAppStoreDownload(cache, st.Arg, os.Stdin, os.Stdout, collectPoll, collectLimit)
	case masStepAsk:
		argv, err := appStoreAskArgs(st.Arg, st.Icon)
		if err != nil {
			return err
		}
		return syscall.Exec(osascriptPath, argv, env)
	case masStepQuit:
		argv, err := appStoreQuitArgs(st.Arg)
		if err != nil {
			return err
		}
		return syscall.Exec(osascriptPath, argv, env)
	case masStepOpen:
		argv, err := appStoreOpenArgs(st.Arg)
		if err != nil {
			return err
		}
		return syscall.Exec(openPath, argv, env)
	case masStepRegister:
		return errors.Join(runAsStepUser(env, lsregisterPath, "-f", st.Arg), runAsStepUser(env, mdimportPath, st.Arg))
	}
	return errors.New("unknown step")
}

func runAsStepUser(env []string, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = env, "/", os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(name), err)
	}
	return nil
}

func stepUserEnv(cu ConsoleUser) []string {
	return []string{"HOME=" + cu.Home, "USER=" + cu.Name, "LOGNAME=" + cu.Name, "PATH=" + masExecPath}
}

func userCacheDir(env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), quickTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, getconfPath, "DARWIN_USER_CACHE_DIR")
	cmd.Env, cmd.Dir = env, "/"
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return parseUserCacheDir(string(out))
}

func dropToUser(cu ConsoleUser) error {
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
	return nil
}
