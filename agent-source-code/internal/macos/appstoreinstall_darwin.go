package macos

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

const (
	appStoreStagingPath = "/private/var/db/patchmon/appstore"
	lsbomPath           = "/usr/bin/lsbom"
	xarPath             = "/usr/bin/xar"
	psPath              = "/bin/ps"
)

const (
	stagedPkgName     = "package.pkg"
	stagedReceiptName = "receipt"
	runPrefix         = "run-"
	keptPrefix        = "kept-"
	maxToolOutput     = 1 << 20
	staleRunAge       = 6 * time.Hour
	askPromptLimit    = 11 * time.Minute
	placeTimeout      = 2 * time.Minute
	reopenTimeout     = 15 * time.Second
	handoverDefault   = 30 * time.Minute
)

var (
	appStoreStagingDir = appStoreStagingPath
	applicationsDir    = applicationsPath
	appStoreOwners     = []uint32{0}
	appStoreTool       = runAppStoreTool
	appStoreToolLines  = runAppStoreToolLines
	appStoreStep       = runStepAsUser
	appStorePs         = listProcessPaths
	appStoreChown      = os.Lchown
	appStoreAfterSwap  = func() {}
	appStoreQuitWait   = 60 * time.Second
	appStoreQuitPoll   = time.Second
	handoverIdle       = 2 * time.Minute
)

func installSkip(format string, args ...any) error {
	return &AppStoreInstallError{Reason: fmt.Sprintf(format, args...)}
}

func installFailed(format string, args ...any) error {
	return &AppStoreInstallError{Reason: fmt.Sprintf(format, args...), Failed: true}
}

type appStoreTarget struct {
	Path       string
	Name       string
	BundleID   string
	Version    string
	Executable string
	IconFile   string
	dev, ino   uint64
}

func (t appStoreTarget) mainExecutable() string {
	return filepath.Join(t.Path, "Contents", "MacOS", t.Executable)
}

func resolveAppStoreTarget(adamID string, apps []AppStoreApp) (appStoreTarget, error) {
	var targets []appStoreTarget
	why := installSkip("the app is not installed in %s", applicationsDir)
	for _, a := range apps {
		if a.AdamID != adamID {
			continue
		}
		t, err := inspectTarget(a.Path)
		if err != nil {
			why = err
			continue
		}
		if a.BundleID != "" && a.BundleID != t.BundleID {
			why = installSkip("%s does not have the bundle id Spotlight reports", a.Path)
			continue
		}
		targets = append(targets, t)
	}
	switch len(targets) {
	case 0:
		return appStoreTarget{}, why
	case 1:
		return targets[0], nil
	}
	return appStoreTarget{}, installSkip("more than one copy of the app is in %s", applicationsDir)
}

func openTargetInfo(path string) (string, unix.Stat_t, []byte, error) {
	var st unix.Stat_t
	name, ok := appTargetName(applicationsDir, path)
	if !ok {
		return "", st, nil, installSkip("%s is not an app directly in %s", path, applicationsDir)
	}
	appsFd, _, err := openOwnedDir(unix.AT_FDCWD, applicationsDir, false)
	if err != nil {
		return "", st, nil, installSkip("%s: %v", applicationsDir, err)
	}
	defer func() { _ = unix.Close(appsFd) }()
	appFd, st, err := openOwnedDir(appsFd, name+".app", true)
	if err != nil {
		return "", st, nil, installSkip("%s: %v", path, err)
	}
	defer func() { _ = unix.Close(appFd) }()
	contentsFd, _, err := openOwnedDir(appFd, "Contents", true)
	if err != nil {
		return "", st, nil, installSkip("%s/Contents: %v", path, err)
	}
	defer func() { _ = unix.Close(contentsFd) }()
	data, err := readOwnedFileAt(contentsFd, "Info.plist", maxPkgMetadataBytes)
	if err != nil {
		return "", st, nil, installSkip("%s/Contents/Info.plist: %v", path, err)
	}
	return name, st, data, nil
}

func readAppInfoPlist(path string) ([]byte, error) {
	_, _, data, err := openTargetInfo(path)
	return data, err
}

func inspectTarget(path string) (appStoreTarget, error) {
	name, st, data, err := openTargetInfo(path)
	if err != nil {
		return appStoreTarget{}, err
	}
	xmlData, err := convertPlistToXML(data)
	if err != nil {
		return appStoreTarget{}, installSkip("%s/Contents/Info.plist could not be read", path)
	}
	id, version, exe, err := bundleIdentity(xmlData)
	if err != nil {
		return appStoreTarget{}, installSkip("%s: %v", path, err)
	}
	return appStoreTarget{Path: path, Name: name, BundleID: id, Version: version, Executable: exe, IconFile: bundleIconFile(xmlData), dev: uint64(st.Dev), ino: st.Ino}, nil
}

func bundleIdentity(plistXML []byte) (string, string, string, error) {
	v, err := ParsePlistXML(plistXML)
	if err != nil {
		return "", "", "", err
	}
	m, _ := v.(map[string]any)
	id, _ := m["CFBundleIdentifier"].(string)
	version, _ := m["CFBundleShortVersionString"].(string)
	exe, _ := m["CFBundleExecutable"].(string)
	if !validBundleID(id) || !validPkgVersion(version) || !validAppName(exe) {
		return "", "", "", errors.New("no usable bundle id, version and executable in Info.plist")
	}
	return id, version, exe, nil
}

func bundleIconFile(plistXML []byte) string {
	v, err := ParsePlistXML(plistXML)
	if err != nil {
		return ""
	}
	m, _ := v.(map[string]any)
	icon, _ := m["CFBundleIconFile"].(string)
	return icon
}

func ownedBy(uid uint32) bool { return slices.Contains(appStoreOwners, uid) }

func openOwnedDir(dirFd int, name string, noGroupWrite bool) (int, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Openat(dirFd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, st, err
	}
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return -1, st, err
	}
	switch {
	case !ownedBy(st.Uid):
		err = errors.New("not owned by root")
	case noGroupWrite && st.Mode&0o022 != 0:
		err = errors.New("writable by a group or by others")
	}
	if err != nil {
		_ = unix.Close(fd)
		return -1, st, err
	}
	return fd, st, nil
}

func readOwnedFileAt(dirFd int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dirFd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return nil, err
	}
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		return nil, errors.New("not a regular file")
	case !ownedBy(st.Uid):
		return nil, errors.New("not owned by root")
	case st.Mode&0o022 != 0:
		return nil, errors.New("writable by a group or by others")
	case st.Size > limit:
		return nil, errors.New("too large")
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

// KeptAppStoreRuns lists staging directories an earlier install kept because
// they hold an app the agent would not delete. An administrator removes them.
func KeptAppStoreRuns() []string {
	entries, err := os.ReadDir(appStoreStagingDir)
	if err != nil {
		return nil
	}
	var kept []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), keptPrefix) {
			kept = append(kept, filepath.Join(appStoreStagingDir, e.Name()))
		}
	}
	return kept
}

// AppStoreInstall is a pending root install of the package mas downloads for
// one app. Start it before mas runs, then call Finish or Cancel.
type AppStoreInstall struct {
	cu         ConsoleUser
	trampoline string
	adamID     string
	planned    string
	target     appStoreTarget
	cmd        *exec.Cmd
	in         io.WriteCloser
	out        *os.File
	done       chan error
	exited     atomic.Bool
	stopped    bool
	wasOpen    bool
}

// StartAppStoreInstall resolves the app to replace and starts the collector
// as the console user through the trampoline.
func StartAppStoreInstall(ctx context.Context, cu ConsoleUser, adamID, planned, trampoline string, apps []AppStoreApp) (*AppStoreInstall, error) {
	if masGeteuid() != 0 {
		return nil, ErrAppStoreNeedsRoot
	}
	if err := checkMasUser(cu, adamID); err != nil {
		return nil, err
	}
	target, err := resolveAppStoreTarget(adamID, apps)
	if err != nil {
		return nil, err
	}
	cmd, err := stepCommand(ctx, cu, trampoline, masStepCollect, []string{adamID})
	if err != nil {
		return nil, err
	}
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = inR, outW
	s := &AppStoreInstall{cu: cu, trampoline: trampoline, adamID: adamID, planned: planned, target: target, cmd: cmd, in: inW, out: outR, done: make(chan error, 1)}
	cmd.Cancel = func() error {
		s.killCollector()
		return nil
	}
	err = cmd.Start()
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return nil, fmt.Errorf("could not start the download collector: %w", err)
	}
	go func() {
		err := cmd.Wait()
		s.exited.Store(true)
		s.done <- err
	}()
	return s, nil
}

func (s *AppStoreInstall) killCollector() {
	if s.cmd == nil || s.cmd.Process == nil || s.exited.Load() {
		return
	}
	killGroup(s.cmd.Process)
}

func killGroup(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}

func stoppedError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return installSkip("the patch run's time limit was reached before the update was put in place")
	}
	return installSkip("the run was stopped before the update was put in place")
}

// Cancel stops the collector, which deletes what it captured.
func (s *AppStoreInstall) Cancel() {
	if s.stopped {
		return
	}
	s.stopped = true
	_ = s.out.Close()
	_ = s.in.Close()
	select {
	case <-s.done:
	case <-time.After(killDelay):
		s.killCollector()
		<-s.done
	}
}

// Finish verifies the collected package in a root-only directory and puts the
// app in place, returning the installed version or an *AppStoreInstallError.
func (s *AppStoreInstall) Finish(ctx context.Context, progress io.Writer) (string, error) {
	v, err := s.finish(ctx, progress)
	var ie *AppStoreInstallError
	if err != nil && !errors.As(err, &ie) {
		if ctx.Err() != nil {
			return "", stoppedError(ctx)
		}
		return "", installSkip("the agent could not install the App Store package: %v", err)
	}
	return v, err
}

func (s *AppStoreInstall) finish(ctx context.Context, progress io.Writer) (string, error) {
	run, err := newStagingRun(ctx)
	if err != nil {
		s.Cancel()
		return "", installSkip("the agent's App Store staging directory is not safe to use: %v", err)
	}
	run.trust(s.target.dev, s.target.ino)
	defer run.remove()
	stage := func(err error) error {
		if ctx.Err() != nil {
			return stoppedError(ctx)
		}
		return err
	}
	if err := s.receive(ctx, run); err != nil {
		return "", stage(err)
	}
	version, err := verifyAppStorePackage(ctx, run, s.target, s.planned, s.adamID)
	if err != nil {
		return "", stage(err)
	}
	_, _ = fmt.Fprintf(progress, "Verified the App Store package for %s %s\n", s.target.Name, version)
	fd, err := checkTargetInPlace(run, s.target)
	if err != nil {
		return "", stage(err)
	}
	_ = unix.Close(fd)
	if _, err := s.closeApp(ctx); err != nil {
		return "", stage(err)
	}
	if ctx.Err() != nil {
		return "", stoppedError(ctx)
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), placeTimeout)
	defer cancel()
	if err := placeAppStoreApp(pctx, run, s.target, version, s.stillOpen); err != nil {
		return "", err
	}
	if _, err := appStoreStep(pctx, s.cu, s.trampoline, masStepRegister, []string{s.target.Path}, placeTimeout); err != nil {
		_, _ = fmt.Fprintf(progress, "%s was installed, but registering it with Launch Services and Spotlight failed: %v\n", s.target.Name, err)
	}
	return version, nil
}

func (s *AppStoreInstall) receive(ctx context.Context, run *stagingRun) error {
	defer s.Cancel()
	stop := context.AfterFunc(ctx, func() {
		_ = s.out.SetReadDeadline(time.Now())
		s.killCollector()
	})
	defer stop()
	if s.exited.Load() {
		return installSkip("the App Store download collector had already stopped; it allows %d minutes for the download after the update prompt, so the download took too long or the collector failed", int(collectDownloadLimit/time.Minute))
	}
	if _, err := io.WriteString(s.in, "send\n"); err != nil {
		return installSkip("the agent could not reach its App Store download collector")
	}
	hard := time.Now().Add(handoverDefault)
	if d, ok := ctx.Deadline(); ok {
		hard = d
	}
	err := readAppStoreHandover(&idleReader{f: s.out, idle: handoverIdle, hard: hard}, func(kind byte, size int64) (io.Writer, error) {
		name := stagedReceiptName
		if kind == frameKindPkg {
			name = stagedPkgName
			if err := run.checkFree(size * 2); err != nil {
				return nil, err
			}
		}
		return run.create(name)
	})
	run.closeFiles()
	switch {
	case ctx.Err() != nil:
		return stoppedError(ctx)
	case errors.Is(err, errNothingCaptured):
		return installSkip("the agent did not capture the App Store package mas downloaded")
	case err != nil:
		return installSkip("the App Store package could not be handed to the agent: %v", err)
	}
	return nil
}

type idleReader struct {
	f    *os.File
	idle time.Duration
	hard time.Time
}

func (r *idleReader) Read(p []byte) (int, error) {
	d := time.Now().Add(r.idle)
	if r.hard.Before(d) {
		d = r.hard
	}
	if err := r.f.SetReadDeadline(d); err != nil {
		return 0, err
	}
	return r.f.Read(p)
}

func (s *AppStoreInstall) stillOpen(ctx context.Context) (bool, error) {
	out, err := appStorePs(ctx)
	if err != nil {
		return false, err
	}
	return appMainRunning(out, s.target.mainExecutable()), nil
}

// CloseAppFirst asks the user to quit the app, if its main executable is
// running, before mas downloads anything.
func (s *AppStoreInstall) CloseAppFirst(ctx context.Context) error {
	open, err := s.stillOpen(ctx)
	switch {
	case ctx.Err() != nil:
		return stoppedError(ctx)
	case err != nil || !open:
		return nil
	}
	s.wasOpen = true
	if err := s.askAndQuit(ctx, s.askArgs()); err != nil {
		if ctx.Err() != nil {
			return stoppedError(ctx)
		}
		return err
	}
	return nil
}

// Reopen opens the app again as the console user when it was open when its
// update started and is no longer running, whatever the outcome.
func (s *AppStoreInstall) Reopen(ctx context.Context, progress io.Writer) {
	if !s.wasOpen {
		return
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), reopenTimeout)
	defer cancel()
	open, err := s.stillOpen(rctx)
	if err != nil {
		_, _ = fmt.Fprintf(progress, "Could not check whether %s is open; not reopening it\n", s.target.Name)
		return
	}
	if open {
		return
	}
	if _, err := appStoreStep(rctx, s.cu, s.trampoline, masStepOpen, []string{s.target.BundleID}, reopenTimeout); err != nil {
		_, _ = fmt.Fprintf(progress, "Could not open %s again: %v\n", s.target.Name, err)
		return
	}
	_, _ = fmt.Fprintf(progress, "Opened %s again\n", s.target.Name)
}

func (s *AppStoreInstall) closeApp(ctx context.Context) (bool, error) {
	name := s.target.Name
	open, err := s.stillOpen(ctx)
	if err != nil {
		return false, installSkip("could not check whether %s is open: %v", name, err)
	}
	if !open {
		return false, nil
	}
	return true, s.askAndQuit(ctx, s.askArgs())
}

func (s *AppStoreInstall) askArgs() []string {
	if icon := appIconPath(s.target.Name, s.target.IconFile); icon != "" {
		return []string{s.target.Name, icon}
	}
	return []string{s.target.Name}
}

func (s *AppStoreInstall) askAndQuit(ctx context.Context, askArgs []string) error {
	name := s.target.Name
	out, err := appStoreStep(ctx, s.cu, s.trampoline, masStepAsk, askArgs, askPromptLimit)
	answer := parseAskAnswer(out)
	switch {
	case answer == askLater:
		return installSkip("%s was open; the user chose Later", name)
	case answer == askTimeout:
		return installSkip("%s was open and nobody answered the update prompt within 10 minutes", name)
	case err != nil:
		return installSkip("%s was open and the agent could not ask the user to quit it: %v", name, err)
	case answer != askQuit:
		return installSkip("%s was open and the agent could not ask the user to quit it", name)
	}
	if _, err := appStoreStep(ctx, s.cu, s.trampoline, masStepQuit, []string{s.target.BundleID}, time.Minute); err != nil {
		return installSkip("%s was open and the request to quit it failed: %v", name, err)
	}
	deadline := time.Now().Add(appStoreQuitWait)
	for {
		open, err := s.stillOpen(ctx)
		if err != nil {
			return installSkip("could not check whether %s is open: %v", name, err)
		}
		if !open {
			return nil
		}
		if time.Now().After(deadline) {
			return installSkip("%s was still open %d seconds after the user chose to quit it", name, int(appStoreQuitWait/time.Second))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(appStoreQuitPoll):
		}
	}
}

type stagingRun struct {
	dir     string
	fd      int
	files   []*os.File
	keep    bool
	trusted map[fileKey]bool
}

func newStagingRun(ctx context.Context) (*stagingRun, error) {
	if err := ensureStagingRoot(ctx); err != nil {
		return nil, err
	}
	removeStaleRuns()
	dir, err := os.MkdirTemp(appStoreStagingDir, runPrefix)
	if err != nil {
		return nil, err
	}
	fd, st, err := openOwnedDir(unix.AT_FDCWD, dir, true)
	if err != nil || st.Mode&0o077 != 0 {
		if err == nil {
			_ = unix.Close(fd)
			err = errors.New("staging run directory is not private")
		}
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &stagingRun{dir: dir, fd: fd, trusted: map[fileKey]bool{}}, nil
}

func ensureStagingRoot(ctx context.Context) error {
	for _, d := range []string{filepath.Dir(appStoreStagingDir), appStoreStagingDir} {
		if err := os.Mkdir(d, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	if err := rootOnlyDirChain(appStoreStagingDir, appStoreOwners...); err != nil {
		return err
	}
	out, err := listMasACLs(ctx, pathChain(appStoreStagingDir))
	if err != nil {
		return err
	}
	return refuseAllowACLs(out)
}

func rootOnlyDirChain(path string, owners ...uint32) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%s is not a clean absolute path", path)
	}
	for p := path; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch uid, ok := fileUID(info); {
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink", p)
		case !info.IsDir():
			return fmt.Errorf("%s is not a directory", p)
		case !ok || !slices.Contains(owners, uid):
			return fmt.Errorf("%s is not owned by root", p)
		case info.Mode().Perm()&0o022 != 0:
			return fmt.Errorf("%s is writable by a group or by others", p)
		case p == path && info.Mode().Perm()&0o077 != 0:
			return fmt.Errorf("%s is readable by a group or by others", p)
		}
		if filepath.Dir(p) == p {
			return nil
		}
	}
}

func holdsApp(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return true
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".app") {
			return true
		}
	}
	return false
}

func removeStaleRuns() {
	entries, err := os.ReadDir(appStoreStagingDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !strings.HasPrefix(e.Name(), runPrefix) || time.Since(info.ModTime()) <= staleRunAge {
			continue
		}
		dir := filepath.Join(appStoreStagingDir, e.Name())
		if holdsApp(dir) {
			_ = os.Rename(dir, keptPath(dir))
			continue
		}
		_ = os.RemoveAll(dir)
	}
}

func keptPath(runDir string) string {
	return filepath.Join(filepath.Dir(runDir), keptPrefix+strings.TrimPrefix(filepath.Base(runDir), runPrefix))
}

func (r *stagingRun) path(name string) string { return filepath.Join(r.dir, name) }

func (r *stagingRun) trust(dev, ino uint64) { r.trusted[fileKey{dev, ino}] = true }

func (r *stagingRun) create(name string) (*os.File, error) {
	fd, err := unix.Openat(r.fd, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), r.path(name))
	r.files = append(r.files, f)
	return f, nil
}

func (r *stagingRun) checkFree(size int64) error {
	var st unix.Statfs_t
	if err := unix.Fstatfs(r.fd, &st); err != nil {
		return err
	}
	if size < 0 || st.Bavail*uint64(st.Bsize) < uint64(size) {
		return fmt.Errorf("not enough free disk space (%d bytes needed)", size)
	}
	return nil
}

func (r *stagingRun) closeFiles() {
	for _, f := range r.files {
		_ = f.Close()
	}
	r.files = nil
}

func (r *stagingRun) onlyTrustedApps() bool {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".app") {
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstatat(r.fd, e.Name(), &st, unix.AT_SYMLINK_NOFOLLOW); err != nil || !r.trusted[fileKey{uint64(st.Dev), st.Ino}] {
			return false
		}
	}
	return true
}

func (r *stagingRun) remove() {
	r.closeFiles()
	if !r.keep && !r.onlyTrustedApps() {
		r.keep = true
	}
	_ = unix.Close(r.fd)
	if r.keep {
		_ = os.Rename(r.dir, keptPath(r.dir))
		return
	}
	_ = os.RemoveAll(r.dir)
}

func verifyAppStorePackage(ctx context.Context, run *stagingRun, t appStoreTarget, planned, adamID string) (string, error) {
	pkg := run.path(stagedPkgName)
	out, _, err := appStoreTool(ctx, PkgutilPath, "--check-signature", pkg)
	if err != nil {
		return "", verifyFailed("pkgutil did not accept the signature")
	}
	if err := checkAppStorePkgSignature(parsePkgutilChain(out)); err != nil {
		return "", err
	}
	out, errOut, err := appStoreTool(ctx, SpctlPath, "-a", "-vv", "-t", "install", pkg)
	if err != nil {
		return "", verifyFailed("Gatekeeper did not accept the package")
	}
	if err := checkAppStoreSpctl(out + "\n" + errOut); err != nil {
		return "", err
	}
	d, err := checkPackageMetadata(ctx, run, t, planned)
	if err != nil {
		return "", err
	}
	expanded := run.path("expanded")
	if _, _, err := appStoreTool(ctx, PkgutilPath, "--expand-full", pkg, expanded); err != nil {
		return "", verifyFailed("the package could not be expanded")
	}
	payload, err := os.ReadDir(filepath.Join(expanded, d.ComponentPkg, "Payload"))
	if err != nil || len(payload) != 1 || payload[0].Name() != d.AppName+".app" {
		return "", verifyFailed("the payload is not exactly %s.app", d.AppName)
	}
	app := filepath.Join(expanded, d.ComponentPkg, "Payload", d.AppName+".app")
	if err := checkPayloadTree(app); err != nil {
		return "", err
	}
	if err := checkStagedApp(ctx, app, d); err != nil {
		return "", err
	}
	receipt, err := readStaged(run.path(stagedReceiptName), maxAppStoreReceiptBytes)
	if err != nil {
		return "", verifyFailed("the receipt could not be read")
	}
	if err := verifyAppStoreReceipt(receipt, adamID, d.BundleID, d.Version); err != nil {
		return "", err
	}
	if err := addReceipt(app, receipt); err != nil {
		return "", err
	}
	if err := codesignAppStoreApp(ctx, app, d.BundleID); err != nil {
		return "", verifyFailed("the app's code signature does not hold with the receipt added")
	}
	name := d.AppName + ".app"
	if err := os.Rename(app, run.path(name)); err != nil {
		return "", err
	}
	var st unix.Stat_t
	if err := unix.Fstatat(run.fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return "", err
	}
	run.trust(uint64(st.Dev), st.Ino)
	return d.Version, nil
}

func checkPackageMetadata(ctx context.Context, run *stagingRun, t appStoreTarget, planned string) (appStoreDistribution, error) {
	pkg, meta := run.path(stagedPkgName), run.path("meta")
	if err := os.Mkdir(meta, 0o700); err != nil {
		return appStoreDistribution{}, err
	}
	var components []string
	scripts := false
	err := appStoreToolLines(ctx, func(r io.Reader) error {
		return scanLines(r, func(line string) {
			if !strings.Contains(line, "/") && strings.HasSuffix(line, ".pkg") {
				components = append(components, line)
			}
			if strings.HasSuffix(line, ".pkg/Scripts") || strings.Contains(line, ".pkg/Scripts/") {
				scripts = true
			}
		})
	}, xarPath, "-tf", pkg)
	if err != nil {
		return appStoreDistribution{}, verifyFailed("the package contents could not be listed")
	}
	if _, _, err := appStoreTool(ctx, xarPath, "-xf", pkg, "-C", meta, "Distribution"); err != nil {
		return appStoreDistribution{}, verifyFailed("Distribution could not be read")
	}
	data, err := readStaged(filepath.Join(meta, "Distribution"), maxPkgMetadataBytes)
	if err != nil {
		return appStoreDistribution{}, verifyFailed("Distribution could not be read")
	}
	d, err := parseAppStoreDistribution(data)
	if err != nil {
		return d, err
	}
	switch {
	case d.BundleID != t.BundleID:
		return d, verifyFailed("the package is for %s, not %s", d.BundleID, t.BundleID)
	case d.AppName != t.Name:
		return d, verifyFailed("the package installs %s.app, not %s.app", d.AppName, t.Name)
	case CompareLooseVersions(d.Version, t.Version) <= 0:
		return d, verifyFailed("version %s is not newer than the installed %s", d.Version, t.Version)
	case planned != "" && CompareLooseVersions(d.Version, planned) < 0:
		return d, verifyFailed("version %s is older than the planned %s", d.Version, planned)
	case len(components) != 1 || components[0] != d.ComponentPkg:
		return d, verifyFailed("the package does not have exactly the one component its Distribution names")
	case scripts:
		return d, verifyFailed("the component has scripts")
	}
	if _, _, err := appStoreTool(ctx, xarPath, "-xf", pkg, "-C", meta, d.ComponentPkg+"/PackageInfo", d.ComponentPkg+"/Bom"); err != nil {
		return d, verifyFailed("PackageInfo and Bom could not be read")
	}
	data, err = readStaged(filepath.Join(meta, d.ComponentPkg, "PackageInfo"), maxPkgMetadataBytes)
	if err != nil {
		return d, verifyFailed("PackageInfo could not be read")
	}
	p, err := parseAppStorePackageInfo(data)
	if err != nil {
		return d, err
	}
	if err := checkAppStorePackageInfo(p, d); err != nil {
		return d, err
	}
	var total int64
	err = appStoreToolLines(ctx, func(r io.Reader) error {
		var cerr error
		total, cerr = checkLsbom(r, d.AppName)
		return cerr
	}, lsbomPath, "-p", "fms", filepath.Join(meta, d.ComponentPkg, "Bom"))
	var ie *AppStoreInstallError
	switch {
	case errors.As(err, &ie):
		return d, err
	case err != nil:
		return d, verifyFailed("the Bom could not be read")
	}
	if err := run.checkFree(total * 2); err != nil {
		return d, installSkip("the App Store package needs more free disk space: %v", err)
	}
	return d, nil
}

func scanLines(r io.Reader, fn func(string)) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		fn(sc.Text())
	}
	return sc.Err()
}

func readStaged(path string, limit int64) ([]byte, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("not a small regular file")
	}
	return io.ReadAll(io.LimitReader(f, limit))
}

func checkPayloadTree(app string) error {
	n := 0
	err := filepath.WalkDir(app, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if n++; n > maxPayloadEntries {
			return errors.New("too many files")
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		mode := info.Mode()
		if p == app && !mode.IsDir() {
			return errors.New("the app is not a directory")
		}
		if mode&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
			return fmt.Errorf("%s is setuid or setgid", strings.TrimPrefix(p, filepath.Dir(app)+"/"))
		}
		if !mode.IsDir() && !mode.IsRegular() && mode&fs.ModeSymlink == 0 {
			return fmt.Errorf("%s is a special file", strings.TrimPrefix(p, filepath.Dir(app)+"/"))
		}
		return nil
	})
	if err != nil {
		return verifyFailed("payload: %v", err)
	}
	return nil
}

func checkStagedApp(ctx context.Context, app string, d appStoreDistribution) error {
	if err := codesignAppStoreApp(ctx, app, d.BundleID); err != nil {
		return verifyFailed("the app is not signed by Apple for the Mac App Store as %s", d.BundleID)
	}
	data, err := readStaged(filepath.Join(app, "Contents", "Info.plist"), maxPkgMetadataBytes)
	if err != nil {
		return verifyFailed("the app's Info.plist could not be read")
	}
	xmlData, err := convertPlistToXML(data)
	if err != nil {
		return verifyFailed("the app's Info.plist could not be read")
	}
	id, version, _, err := bundleIdentity(xmlData)
	switch {
	case err != nil:
		return verifyFailed("the app's Info.plist: %v", err)
	case id != d.BundleID:
		return verifyFailed("the app's bundle id is %s, not %s", id, d.BundleID)
	case version != d.Version:
		return verifyFailed("the app's version is %s, not the package's %s", version, d.Version)
	}
	return nil
}

func codesignAppStoreApp(ctx context.Context, app, bundleID string) error {
	req, err := appStoreAppRequirement(bundleID)
	if err != nil {
		return err
	}
	_, _, err = appStoreTool(ctx, CodesignPath, "--verify", "--strict", "--deep", "-R="+req, app)
	return err
}

func addReceipt(app string, receipt []byte) error {
	err := filepath.WalkDir(app, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := appStoreChown(p, 0, 0); err != nil {
			return err
		}
		if e.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o022 != 0 {
			return os.Chmod(p, perm&^0o022)
		}
		return nil
	})
	if err != nil {
		return installSkip("could not set the new app's owner and permissions: %v", err)
	}
	dir := filepath.Join(app, "Contents", "_MASReceipt")
	if err := os.Mkdir(dir, 0o755); err != nil {
		return verifyFailed("the app already has a %s", "_MASReceipt")
	}
	fd, err := unix.Open(filepath.Join(dir, "receipt"), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o644)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "receipt")
	_, werr := f.Write(receipt)
	cerr := f.Close()
	return errors.Join(werr, cerr, os.Chmod(dir, 0o755), os.Chmod(filepath.Join(dir, "receipt"), 0o644))
}

func checkTargetInPlace(run *stagingRun, t appStoreTarget) (int, error) {
	appsFd, appsSt, err := openOwnedDir(unix.AT_FDCWD, applicationsDir, false)
	if err != nil {
		return -1, installSkip("%s: %v", applicationsDir, err)
	}
	var cur, runSt unix.Stat_t
	switch {
	case unix.Fstatat(appsFd, t.Name+".app", &cur, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameFile(cur, t.dev, t.ino):
		err = installSkip("%s changed after the update started; nothing was changed", t.Path)
	case unix.Fstat(run.fd, &runSt) != nil || runSt.Dev != appsSt.Dev:
		err = installSkip("the staging directory is not on the same volume as %s", applicationsDir)
	}
	if err != nil {
		_ = unix.Close(appsFd)
		return -1, err
	}
	return appsFd, nil
}

func placeAppStoreApp(ctx context.Context, run *stagingRun, t appStoreTarget, version string, stillOpen func(context.Context) (bool, error)) error {
	name := t.Name + ".app"
	appsFd, err := checkTargetInPlace(run, t)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(appsFd) }()
	var fresh unix.Stat_t
	if err := unix.Fstatat(run.fd, name, &fresh, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if open, err := stillOpen(ctx); err != nil || open {
		return installSkip("%s was opened again before the update could be installed", t.Name)
	}
	swap := func() error { return unix.RenameatxNp(run.fd, name, appsFd, name, unix.RENAME_SWAP) }
	if err := swap(); err != nil {
		return installSkip("could not move the new version into place: %v", err)
	}
	appStoreAfterSwap()
	isFresh := func() bool {
		var cur unix.Stat_t
		return unix.Fstatat(appsFd, name, &cur, unix.AT_SYMLINK_NOFOLLOW) == nil && cur.Dev == fresh.Dev && cur.Ino == fresh.Ino
	}
	var old unix.Stat_t
	if err := unix.Fstatat(run.fd, name, &old, unix.AT_SYMLINK_NOFOLLOW); err != nil || !sameFile(old, t.dev, t.ino) {
		if isFresh() && swap() == nil {
			return installSkip("%s changed while it was being replaced; nothing was changed", t.Path)
		}
		moved := fmt.Sprintf("%s (moved by PatchMon %d).app", t.Name, time.Now().Unix())
		if unix.RenameatxNp(run.fd, name, appsFd, moved, unix.RENAME_EXCL) == nil {
			return installFailed("%s changed while it was being replaced; the app that was there was moved back to %s", t.Path, filepath.Join(applicationsDir, moved))
		}
		run.keep = true
		return installFailed("%s changed while it was being replaced; the app that was there is kept in %s", t.Path, keptPath(run.dir))
	}
	if err := checkPlacedApp(t, version, fresh, isFresh); err != nil {
		if isFresh() && swap() == nil {
			return installFailed("the new version did not pass its checks after it was put in place (%v); the previous version was restored", err)
		}
		run.keep = true
		return installFailed("the new version did not pass its checks after it was put in place (%v) and the previous version could not be restored; it is kept in %s", err, keptPath(run.dir))
	}
	return nil
}

func sameFile(st unix.Stat_t, dev, ino uint64) bool {
	return st.Mode&unix.S_IFMT == unix.S_IFDIR && uint64(st.Dev) == dev && st.Ino == ino && ownedBy(st.Uid)
}

func checkPlacedApp(t appStoreTarget, version string, fresh unix.Stat_t, isFresh func() bool) error {
	if !isFresh() {
		return errors.New("it was replaced")
	}
	placed, err := inspectTarget(t.Path)
	if err != nil {
		return err
	}
	if placed.dev != uint64(fresh.Dev) || placed.ino != fresh.Ino {
		return errors.New("it was replaced")
	}
	if placed.BundleID != t.BundleID || placed.Version != version {
		return fmt.Errorf("it reports %s %s", placed.BundleID, placed.Version)
	}
	return nil
}

func stepCommand(ctx context.Context, cu ConsoleUser, trampoline, step string, args []string) (*exec.Cmd, error) {
	if err := CheckRootOnlyChain(ctx, trampoline); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMasUntrusted, err)
	}
	attr, err := masSysProcAttr(cu)
	if err != nil {
		return nil, err
	}
	attr.Setpgid = true
	uid := strconv.FormatUint(uint64(cu.UID), 10)
	argv := append([]string{"asuser", uid, trampoline, MasStepAsUserCommand, uid, strconv.FormatUint(uint64(cu.GID), 10), step}, args...)
	cmd := exec.CommandContext(ctx, LaunchctlPath, argv...)
	cmd.SysProcAttr = attr
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + masExecPath}
	cmd.WaitDelay = killDelay
	return cmd, nil
}

func runStepAsUser(ctx context.Context, cu ConsoleUser, trampoline, step string, args []string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := stepCommand(ctx, cu, trampoline, step, args)
	if err != nil {
		return "", err
	}
	out, errOut := &cappedBuffer{limit: 4096}, &cappedBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = out, errOut
	cmd.Cancel = func() error {
		killGroup(cmd.Process)
		return nil
	}
	if err = cmd.Run(); err != nil {
		if msg := printable(errOut.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
	}
	return out.String(), err
}

func printable(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func toolCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = []string{"PATH=" + masExecPath, "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = killDelay
	return cmd
}

func runAppStoreTool(ctx context.Context, name string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := toolCommand(ctx, name, args...)
	stdout, stderr := &cappedBuffer{limit: maxToolOutput}, &cappedBuffer{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	if err == nil && stdout.over {
		err = fmt.Errorf("%s printed more than %d bytes", filepath.Base(name), maxToolOutput)
	}
	return stdout.String(), stderr.String(), err
}

func runAppStoreToolLines(ctx context.Context, consume func(io.Reader) error, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	cmd := toolCommand(ctx, name, args...)
	cmd.Stderr = io.Discard
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	cerr := consume(out)
	if cerr != nil {
		cancel()
	}
	_, _ = io.Copy(io.Discard, out)
	return errors.Join(cerr, cmd.Wait())
}

func listProcessPaths(ctx context.Context) (string, error) {
	out, _, err := appStoreTool(ctx, psPath, "-axww", "-o", "comm=")
	return out, err
}
