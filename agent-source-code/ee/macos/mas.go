package macos

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// BundledMasPath is the mas that PatchMonAgent.pkg installs beside the agent.
const BundledMasPath = "/usr/local/libexec/patchmon/mas"

// PatchMonTeamID is the Apple Developer ID team that signs the bundled mas.
const PatchMonTeamID = "78H7D3Q3WV"

// MasSigningIdentifier is the code signing identifier of the bundled mas.
const MasSigningIdentifier = "net.patchmon.mas"

// MasRequirement is the code requirement the bundled mas must satisfy.
const MasRequirement = `identifier "` + MasSigningIdentifier + `" and anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] and certificate leaf[field.1.2.840.113635.100.6.1.13] and certificate leaf[subject.OU] = "` + PatchMonTeamID + `"`

const masExecPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// AppStoreUnavailable is why App Store updates cannot run. Patch runs show its
// text and report the apps as skipped.
type AppStoreUnavailable string

func (e AppStoreUnavailable) Error() string { return string(e) }

// Reasons App Store updates cannot run.
const (
	ErrMasNotBundled     AppStoreUnavailable = "App Store updates need the latest PatchMon Agent package installed"
	ErrMasUntrusted      AppStoreUnavailable = "App Store updates are off because the bundled mas failed its integrity check"
	ErrAppStoreNoUser    AppStoreUnavailable = "App Store updates need a user logged in at the Mac"
	ErrAppStoreNotAdmin  AppStoreUnavailable = "App Store updates need an administrator to be logged in"
	ErrAppStoreNeedsRoot AppStoreUnavailable = "App Store updates need the agent to run as root"
)

var (
	bundledMasPath     = BundledMasPath
	masOwners          = []uint32{0}
	verifyMasSignature = codesignVerifyMas
	listMasACLs        = lsACLs
	masGeteuid         = os.Geteuid
	adamIDRe           = regexp.MustCompile(`^[0-9]{1,20}$`)
	homeRe             = regexp.MustCompile(`^/[^\x00-\x1f\x7f]*$`)
)

// ValidAdamID reports whether id is a plain decimal App Store app ID.
func ValidAdamID(id string) bool {
	if !adamIDRe.MatchString(id) {
		return false
	}
	n, err := strconv.ParseUint(id, 10, 64)
	return err == nil && n > 0
}

// BundledMasUsable returns nil when the bundled mas is root-only all the way
// to / and is signed by PatchMon's Developer ID.
func BundledMasUsable(ctx context.Context) error {
	if err := rootOnlyPath(bundledMasPath, masOwners...); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ErrMasNotBundled
		}
		return fmt.Errorf("%w: %v", ErrMasUntrusted, err)
	}
	out, err := listMasACLs(ctx, pathChain(bundledMasPath))
	if err == nil {
		err = refuseAllowACLs(out)
	}
	if err != nil {
		return fmt.Errorf("%w: %v", ErrMasUntrusted, err)
	}
	if err := verifyMasSignature(ctx, bundledMasPath); err != nil {
		return fmt.Errorf("%w: %v", ErrMasUntrusted, err)
	}
	return nil
}

// PrepareAppStoreUpdates returns the console user that App Store updates run
// for, or why they cannot run. mas keeps a real uid of 0 while it handles that
// user's App Store session, so the user must be an administrator.
func PrepareAppStoreUpdates(ctx context.Context) (ConsoleUser, error) {
	return prepareAppStoreUpdates(ctx, CurrentConsoleUser, IsAdmin)
}

func prepareAppStoreUpdates(ctx context.Context, console func() (ConsoleUser, error), isAdmin func(ConsoleUser) bool) (ConsoleUser, error) {
	if masGeteuid() != 0 {
		return ConsoleUser{}, ErrAppStoreNeedsRoot
	}
	if err := BundledMasUsable(ctx); err != nil {
		return ConsoleUser{}, err
	}
	cu, err := console()
	if err != nil {
		return ConsoleUser{}, ErrAppStoreNoUser
	}
	if !isAdmin(cu) {
		return ConsoleUser{}, ErrAppStoreNotAdmin
	}
	return cu, nil
}

// AppStoreUpdateCommand runs the bundled `mas update` for one app as root in
// the console user's GUI session, after checking the binary again.
func AppStoreUpdateCommand(ctx context.Context, cu ConsoleUser, adamID string) (*exec.Cmd, error) {
	if masGeteuid() != 0 {
		return nil, ErrAppStoreNeedsRoot
	}
	argv, err := masUpdateArgs(cu, bundledMasPath, adamID)
	if err != nil {
		return nil, err
	}
	attr, err := masSysProcAttr(cu)
	if err != nil {
		return nil, err
	}
	if err := BundledMasUsable(ctx); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, LaunchctlPath, argv...)
	cmd.SysProcAttr = attr
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.WaitDelay = killDelay
	return cmd, nil
}

// AppStoreUnprivilegedCommand runs `mas update` for one app in the console
// user's GUI session through trampoline, which drops to that user before
// running the bundled mas. trampoline must be the root-owned agent binary.
func AppStoreUnprivilegedCommand(ctx context.Context, cu ConsoleUser, adamID, trampoline string) (*exec.Cmd, error) {
	if masGeteuid() != 0 {
		return nil, ErrAppStoreNeedsRoot
	}
	if err := checkMasUser(cu, adamID); err != nil {
		return nil, err
	}
	attr, err := masSysProcAttr(cu)
	if err != nil {
		return nil, err
	}
	if err := BundledMasUsable(ctx); err != nil {
		return nil, err
	}
	if err := CheckRootOnlyChain(ctx, trampoline); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMasUntrusted, err)
	}
	uid := strconv.FormatUint(uint64(cu.UID), 10)
	cmd := exec.CommandContext(ctx, LaunchctlPath, "asuser", uid, trampoline, MasAsUserCommand,
		uid, strconv.FormatUint(uint64(cu.GID), 10), adamID)
	cmd.SysProcAttr = attr
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.WaitDelay = killDelay
	return cmd, nil
}

// MasAsUserCommand is the hidden agent subcommand AppStoreUnprivilegedCommand runs.
const MasAsUserCommand = "mas-update-as-user"

// ParseMasAsUserArgs validates the trampoline's arguments against the user
// database and returns the user mas will run as.
func ParseMasAsUserArgs(uidArg, gidArg, adamID string, lookup func(uid string) (*user.User, error)) (ConsoleUser, error) {
	uid, err := strconv.ParseUint(uidArg, 10, 32)
	if err != nil || uid == 0 || strconv.FormatUint(uid, 10) != uidArg {
		return ConsoleUser{}, fmt.Errorf("invalid uid %q", uidArg)
	}
	gid, err := strconv.ParseUint(gidArg, 10, 32)
	if err != nil || gid == 0 || strconv.FormatUint(gid, 10) != gidArg {
		return ConsoleUser{}, fmt.Errorf("invalid gid %q", gidArg)
	}
	u, err := lookup(uidArg)
	if err != nil {
		return ConsoleUser{}, fmt.Errorf("look up uid %s: %w", uidArg, err)
	}
	if u.Uid != uidArg || u.Gid != gidArg {
		return ConsoleUser{}, fmt.Errorf("uid %s and gid %s do not match the user database", uidArg, gidArg)
	}
	cu := ConsoleUser{Name: u.Username, UID: uint32(uid), GID: uint32(gid), Home: u.HomeDir}
	if err := checkMasUser(cu, adamID); err != nil {
		return ConsoleUser{}, err
	}
	return cu, nil
}

// MasUserEnv is the environment the bundled mas gets when it runs as the user.
func MasUserEnv(cu ConsoleUser) []string {
	return []string{
		"HOME=" + cu.Home,
		"USER=" + cu.Name,
		"LOGNAME=" + cu.Name,
		"PATH=" + masExecPath,
		"MAS_NO_AUTO_INDEX=1",
		"PATCHMON_MAS_UNPRIVILEGED=1",
	}
}

func checkMasUser(cu ConsoleUser, adamID string) error {
	if !ValidAdamID(adamID) {
		return fmt.Errorf("invalid App Store app ID %q", adamID)
	}
	if !consoleUserNameRe.MatchString(cu.Name) || cu.Name == "root" || cu.UID == 0 || cu.GID == 0 {
		return ErrAppStoreNoUser
	}
	if !homeRe.MatchString(cu.Home) || path.Clean(cu.Home) != cu.Home {
		return ErrAppStoreNoUser
	}
	return nil
}

// CheckRootOnlyChain returns nil when path is a plain executable and it and
// every directory above it are owned by root, are not symlinks, cannot be
// written by a group or others and carry no ACL entry that allows access.
func CheckRootOnlyChain(ctx context.Context, path string) error {
	if err := rootOnlyPath(path, masOwners...); err != nil {
		return err
	}
	out, err := listMasACLs(ctx, pathChain(path))
	if err != nil {
		return err
	}
	return refuseAllowACLs(out)
}

func masUpdateArgs(cu ConsoleUser, mas, adamID string) ([]string, error) {
	if err := checkMasUser(cu, adamID); err != nil {
		return nil, err
	}
	uid := strconv.FormatUint(uint64(cu.UID), 10)
	gid := strconv.FormatUint(uint64(cu.GID), 10)
	return []string{
		"asuser", uid,
		"/usr/bin/env", "-i",
		"HOME=" + cu.Home,
		"USER=" + cu.Name,
		"LOGNAME=" + cu.Name,
		"SUDO_USER=" + cu.Name,
		"SUDO_UID=" + uid,
		"SUDO_GID=" + gid,
		"PATH=" + masExecPath,
		"MAS_NO_AUTO_INDEX=1",
		mas, "update", "--", adamID,
	}, nil
}

func codesignVerifyMas(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, CodesignPath, "--verify", "--strict", "-R="+MasRequirement, path)
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.Dir = "/"
	cmd.WaitDelay = killDelay
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("code signature check failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func pathChain(path string) []string {
	var chain []string
	for p := path; ; p = filepath.Dir(p) {
		chain = append(chain, p)
		if filepath.Dir(p) == p {
			return chain
		}
	}
}

func lsACLs(ctx context.Context, paths []string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, quickTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ls", append([]string{"-lde", "--"}, paths...)...)
	cmd.Env = []string{"PATH=" + masExecPath, "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = killDelay
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("could not read access control lists: %w", err)
	}
	return string(out), nil
}

func refuseAllowACLs(lsOut string) error {
	item := ""
	for _, line := range strings.Split(lsOut, "\n") {
		switch {
		case line == "":
		case strings.HasPrefix(line, " "):
			if strings.Contains(line, " allow ") {
				return fmt.Errorf("an access control list grants access: %s: %s", item, strings.TrimSpace(line))
			}
		default:
			item = line
		}
	}
	return nil
}

func rootOnlyPath(path string, owners ...uint32) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%s is not a clean absolute path", path)
	}
	leaf, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !leaf.Mode().IsRegular() || leaf.Mode().Perm()&0o111 == 0 || leaf.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
		return fmt.Errorf("%s is not a plain executable file", path)
	}
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink", p)
		}
		if uid, ok := fileUID(info); !ok || !slices.Contains(owners, uid) {
			return fmt.Errorf("%s is not owned by root", p)
		}
		if info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s is writable by a group or by others", p)
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}
