package macos

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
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
	ErrAppStoreNotAdmin  AppStoreUnavailable = "App Store updates need an administrator logged in at the Mac"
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
// for, or why they cannot run. mas keeps a real uid of 0 while it handles the
// user's App Store session, so only an administrator's session is trusted.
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
	if err := BundledMasUsable(ctx); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, LaunchctlPath, argv...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.WaitDelay = killDelay
	return cmd, nil
}

func masUpdateArgs(cu ConsoleUser, mas, adamID string) ([]string, error) {
	if !ValidAdamID(adamID) {
		return nil, fmt.Errorf("invalid App Store app ID %q", adamID)
	}
	if !consoleUserNameRe.MatchString(cu.Name) || cu.Name == "root" || cu.UID == 0 || cu.GID == 0 {
		return nil, ErrAppStoreNoUser
	}
	if !homeRe.MatchString(cu.Home) || filepath.Clean(cu.Home) != cu.Home {
		return nil, ErrAppStoreNoUser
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
