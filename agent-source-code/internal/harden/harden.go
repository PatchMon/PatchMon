//go:build !windows

package harden

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"

	"github.com/sirupsen/logrus"
	"golang.org/x/sys/unix"
)

// Init is the service manager that runs the agent.
type Init string

// Supported service managers.
const (
	InitNone    Init = ""
	InitSystemd Init = "systemd"
	InitOpenRC  Init = "openrc"
)

const (
	systemdDir        = "/etc/systemd/system"
	agentUnitPath     = systemdDir + "/patchmon-agent.service"
	helperSocketPath  = systemdDir + "/patchmon-helper.socket"
	helperServicePath = systemdDir + "/patchmon-helper.service"
	checkUnitName     = "patchmon-agent-check.service"
	checkUnitPath     = systemdDir + "/" + checkUnitName
	lockPath          = "/run/patchmon-harden.lock"
	agentInitPath     = "/etc/init.d/patchmon-agent"
	helperInitPath    = "/etc/init.d/patchmon-helper"
	helperRunlevel    = "/etc/runlevels/default/patchmon-helper"
)

// Options configures a conversion. Zero values pick the real system.
type Options struct {
	// Root prefixes every filesystem path; empty means "/".
	Root         string
	NoRestart    bool
	Version      string
	GOOS         string
	RunAsRootEnv bool
	Logger       *logrus.Logger
	MachineID    func() string
	Run          func(name string, args ...string) error
	Output       func(name string, args ...string) (string, error)
	LookPath     func(string) (string, error)
	Chown        func(f *os.File, uid, gid int) error
	Restart      func(Init) error
	LoadPolicy   func(path string) (privileged.Policy, []string)
	WaitReady    func(Init) error

	rootOwns func(os.FileInfo) bool
}

// Result reports what Run did.
type Result struct {
	Converted bool
	Skipped   string
	Init      Init
	// ReducedSandbox is set when the agent unit was written without the options that need a mount namespace.
	ReducedSandbox bool
}

func (o *Options) defaults() {
	if o.GOOS == "" {
		o.GOOS = runtime.GOOS
	}
	if o.Logger == nil {
		o.Logger = logrus.New()
		o.Logger.SetOutput(io.Discard)
	}
	if o.Run == nil {
		o.Run = runCommand
	}
	if o.Output == nil {
		o.Output = func(name string, args ...string) (string, error) {
			out, err := exec.Command(name, args...).Output()
			return string(out), err
		}
	}
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Chown == nil {
		o.Chown = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }
	}
	if o.Restart == nil {
		o.Restart = o.restartAgent
	}
	if o.LoadPolicy == nil {
		o.LoadPolicy = privileged.LoadPolicy
	}
	if o.rootOwns == nil {
		o.rootOwns = func(info os.FileInfo) bool {
			st, ok := info.Sys().(*syscall.Stat_t)
			return ok && st.Uid == 0
		}
	}
	if o.WaitReady == nil {
		o.WaitReady = o.waitHelper
	}
}

func (o *Options) path(p string) string {
	if o.Root == "" {
		return p
	}
	return filepath.Join(o.Root, p)
}

func runCommand(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 500 {
			msg = msg[:500]
		}
		if msg != "" {
			return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, logutil.Sanitize(msg))
		}
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

// DetectInit reports which supported service manager runs the agent, if any.
func (o *Options) DetectInit() Init {
	o.defaults()
	if isDir(o.path("/run/systemd/system")) && exists(o.path(agentUnitPath)) {
		return InitSystemd
	}
	if _, err := o.LookPath("rc-service"); err == nil && exists(o.path(agentInitPath)) {
		return InitOpenRC
	}
	return InitNone
}

// Run performs the conversion idempotently; on error the agent service still runs as root.
func Run(o Options) (Result, error) {
	o.defaults()
	log := o.Logger
	if o.GOOS != "linux" {
		return Result{Skipped: "privilege separation is only available on Linux"}, nil
	}
	ini := o.DetectInit()
	if ini == InitNone {
		return Result{Skipped: "the agent is not installed as a systemd or OpenRC service"}, nil
	}
	res := Result{Init: ini}
	unlock, err := o.lock()
	if err != nil {
		return res, fmt.Errorf("waiting for another conversion: %w", err)
	}
	defer unlock()

	if o.RunAsRootEnv {
		if err := o.writePolicyIfMissing(true); err != nil {
			return res, err
		}
		res.Skipped = "PATCHMON_RUN_AS_ROOT=1 is set"
		if pol, _ := o.LoadPolicy(o.path(privileged.PolicyPath)); !pol.RunAsRoot {
			res.Skipped += ", but " + privileged.PolicyPath + " does not set run_as_root: true, so the next service start converts this host; set it there to keep the agent running as root"
		}
		return res, nil
	}
	pol, warnings := o.LoadPolicy(o.path(privileged.PolicyPath))
	for _, w := range warnings {
		log.Warn("harden: " + logutil.Sanitize(w))
	}
	if pol.Forced {
		res.Skipped = privileged.PolicyPath + " is not trusted or does not parse (" + strings.Join(warnings, "; ") + "); fix it, then run harden again"
		return res, nil
	}
	if pol.RunAsRoot {
		res.Skipped = "run_as_root is true in " + privileged.PolicyPath
		return res, nil
	}
	log.Info("harden: creating the patchmon system user")
	uid, gid, err := o.ensureUser()
	if err != nil {
		return res, fmt.Errorf("creating the patchmon user: %w", err)
	}
	// Before anything else changes hands: a host that keeps its root service keeps root's files too.
	agentService := agentInitScript
	if ini == InitSystemd {
		if agentService, res.ReducedSandbox, err = o.startableAgentUnit(); err != nil {
			return res, err
		}
	}
	if err := o.captureMachineID(gid); err != nil {
		return res, fmt.Errorf("recording the machine ID: %w", err)
	}
	if err := o.writePolicyIfMissing(false); err != nil {
		return res, err
	}
	if err := o.separatePolicy(); err != nil {
		return res, fmt.Errorf("giving %s a file of its own: %w", privileged.PolicyPath, err)
	}
	written, _ := o.LoadPolicy(o.path(privileged.PolicyPath))
	log.Info("harden: applying file ownership and modes")
	if err := o.applyLayout(uid, gid); err != nil {
		return res, fmt.Errorf("applying file ownership: %w", err)
	}
	log.WithField("init", string(ini)).Info("harden: installing the privileged helper")
	if err := o.installHelper(ini); err != nil {
		return res, fmt.Errorf("installing the privileged helper: %w", err)
	}
	if written.AllowDockerSocket {
		if _, err := GrantDocker(o); err != nil {
			return res, fmt.Errorf("adding patchmon to the docker group: %w", err)
		}
	}
	if err := o.installAgent(ini, agentService); err != nil {
		return res, fmt.Errorf("switching the agent service to the patchmon user: %w", err)
	}
	res.Converted = true
	log.Info("harden: the agent service now runs as patchmon")
	if o.NoRestart {
		return res, nil
	}
	if err := o.Restart(ini); err != nil {
		return res, fmt.Errorf("restarting the agent service: %w", err)
	}
	return res, nil
}

// lock lets one conversion run at a time: they share the check service, and one could take the other's result for its own.
func (o *Options) lock() (func(), error) {
	p := o.path(lockPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		if err = unix.Flock(int(f.Fd()), unix.LOCK_EX); !errors.Is(err, unix.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

func (o *Options) writePolicyIfMissing(runAsRoot bool) error {
	p := o.path(privileged.PolicyPath)
	if _, err := os.Lstat(p); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return o.writeFile(p, privileged.DefaultPolicyYAML(runAsRoot, false), 0o644, 0, 0)
}

// separatePolicy replaces a policy.yaml that has a second hard link with a copy. The link is harmless only until
// applyLayout lets the agent's account add files to the folder. That account can already do so on a converted host,
// so the copy is made from the open file, and only when root owns it and nobody else can write to it.
func (o *Options) separatePolicy() error {
	p := o.path(privileged.PolicyPath)
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink == 1 || !o.rootOwns(info) || info.Mode().Perm()&0o022 != 0 {
		return nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	return o.writeFile(p, data, 0o644, 0, 0)
}

type account struct {
	name    string
	id      int
	gid     int
	shell   string
	members []string
}

func readAccounts(path string, group bool) ([]account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []account
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, ":")
		if len(parts) < 4 {
			continue
		}
		id, err := strconv.Atoi(parts[2])
		if err != nil {
			continue
		}
		a := account{name: parts[0], id: id}
		if group {
			if parts[3] != "" {
				a.members = strings.Split(parts[3], ",")
			}
		} else {
			if gid, err := strconv.Atoi(parts[3]); err == nil {
				a.gid = gid
			}
			if len(parts) >= 7 {
				a.shell = parts[6]
			}
		}
		out = append(out, a)
	}
	return out, sc.Err()
}

func (o *Options) lookup(name string, group bool) (account, bool) {
	file := "/etc/passwd"
	if group {
		file = "/etc/group"
	}
	accts, err := readAccounts(o.path(file), group)
	if err != nil {
		return account{}, false
	}
	for _, a := range accts {
		if a.name == name {
			return a, true
		}
	}
	return account{}, false
}

// LookupAgentUser returns the patchmon uid and gid from the passwd and group files.
func LookupAgentUser(o Options) (uid, gid int, ok bool) {
	o.defaults()
	u, ok := o.lookup(privileged.User, false)
	if !ok {
		return 0, 0, false
	}
	g, ok := o.lookup(privileged.Group, true)
	if !ok {
		return 0, 0, false
	}
	return u.id, g.id, true
}

func (o *Options) nologin() string {
	for _, p := range []string{"/usr/sbin/nologin", "/sbin/nologin", "/usr/bin/nologin"} {
		if exists(o.path(p)) {
			return p
		}
	}
	return "/bin/false"
}

func (o *Options) ensureUser() (int, int, error) {
	if uid, gid, ok := LookupAgentUser(*o); ok {
		if uid == 0 || gid == 0 {
			return 0, 0, errors.New("an existing patchmon account has uid or gid 0; refusing to use it")
		}
		if u, _ := o.lookup(privileged.User, false); !strings.HasSuffix(u.shell, "nologin") && u.shell != "/bin/false" && u.shell != "/usr/bin/false" {
			o.Logger.WithField("shell", logutil.Sanitize(u.shell)).Warn("harden: the existing patchmon account has a login shell")
		}
		for _, g := range []string{"docker", "wheel", "sudo", "disk", "adm"} {
			if acct, ok := o.lookup(g, true); ok && slices.Contains(acct.members, privileged.User) {
				o.Logger.WithField("group", g).Warn("harden: the existing patchmon account is in a privileged group")
			}
		}
		return uid, gid, nil
	}
	_, haveGroup := o.lookup(privileged.Group, true)
	_, haveUser := o.lookup(privileged.User, false)
	shell := o.nologin()
	if _, err := o.LookPath("useradd"); err == nil {
		if !haveGroup {
			if err := o.Run("groupadd", "-r", privileged.Group); err != nil {
				return 0, 0, err
			}
		}
		if !haveUser {
			if err := o.Run("useradd", "-r", "-g", privileged.Group, "-d", privileged.StateDir, "-M",
				"-s", shell, "-c", "PatchMon agent", privileged.User); err != nil {
				return 0, 0, err
			}
		}
	} else if _, err := o.LookPath("adduser"); err == nil {
		if !haveGroup {
			if err := o.Run("addgroup", "-S", privileged.Group); err != nil {
				return 0, 0, err
			}
		}
		if !haveUser {
			if err := o.Run("adduser", "-S", "-D", "-H", "-h", privileged.StateDir,
				"-s", shell, "-G", privileged.Group, "-g", "PatchMon agent", privileged.User); err != nil {
				return 0, 0, err
			}
		}
	} else {
		return 0, 0, errors.New("neither useradd nor adduser is available")
	}
	uid, gid, ok := LookupAgentUser(*o)
	if !ok {
		return 0, 0, errors.New("the patchmon user or group is still missing after creating it")
	}
	return uid, gid, nil
}

func (o *Options) captureMachineID(gid int) error {
	p := o.path(privileged.MachineIDPath)
	if info, err := os.Lstat(p); err == nil && privileged.OwnedByRoot(info) {
		return nil
	}
	if o.MachineID == nil {
		return errors.New("no machine ID source")
	}
	id := strings.TrimSpace(o.MachineID())
	if id == "" || strings.ContainsAny(id, "\r\n") {
		return errors.New("machine ID is empty")
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return o.writeFile(p, []byte(id+"\n"), 0o640, 0, gid)
}

func (o *Options) applyLayout(uid, gid int) error {
	cfg, err := o.openManagedDir("/etc", []string{"patchmon"}, 0o750)
	if err != nil {
		return err
	}
	defer func() { _ = cfg.Close() }()
	if err := o.secureDir(cfg, 0, gid, os.ModeSticky|0o770); err != nil {
		return err
	}
	for name, spec := range map[string]struct {
		uid, gid int
		mode     os.FileMode
	}{
		"config.yml":             {uid, gid, 0o600},
		"credentials.yml":        {uid, gid, 0o600},
		"known_hosts":            {uid, gid, 0o600},
		"guest-jobs.json":        {uid, gid, 0o600},
		"guest-proof":            {uid, gid, 0o600},
		"guest-list-sent":        {uid, gid, 0o600},
		".last_update_timestamp": {uid, gid, 0o644},
		"machine-id":             {0, gid, 0o640},
	} {
		if err := o.secureEntry(cfg, name, spec.uid, spec.gid, spec.mode, uid); err != nil {
			return err
		}
	}
	for _, d := range []struct {
		base     string
		rel      []string
		uid, gid int
		mode     os.FileMode
		files    bool
	}{
		{"/etc", []string{"patchmon", "logs"}, uid, gid, 0o750, true},
		{"/var/lib", []string{"patchmon"}, uid, gid, 0o700, false},
		{"/var/lib", []string{"patchmon", "update"}, uid, gid, 0o700, false},
		{"/var/cache", []string{"patchmon"}, 0, 0, 0o755, false},
		{"/var/cache", []string{"patchmon", "apk-secdb"}, uid, gid, 0o755, true},
	} {
		if err := o.applyDir(d.base, d.rel, d.uid, d.gid, d.mode, d.files, uid); err != nil {
			return err
		}
	}
	return o.applyPatchResults(uid, gid)
}

// applyPatchResults hands the kept patch results and run notes to the agent: one folder per enrolment, with files in it.
func (o *Options) applyPatchResults(uid, gid int) error {
	const name = "pending-patch-results"
	if err := o.applyDir("/etc", []string{"patchmon", name}, uid, gid, 0o700, false, uid); err != nil {
		return err
	}
	entries, err := os.ReadDir(o.path(filepath.Join(privileged.ConfigDir, name)))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := o.applyDir("/etc", []string{"patchmon", name, e.Name()}, uid, gid, 0o700, true, uid); err != nil {
			return err
		}
	}
	return nil
}

func (o *Options) applyDir(base string, rel []string, uid, gid int, mode os.FileMode, files bool, agentUID int) error {
	dir, err := o.openManagedDir(base, rel, mode)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err := o.secureDir(dir, uid, gid, mode); err != nil {
		return err
	}
	if !files {
		return nil
	}
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := o.secureEntry(dir, name, uid, gid, 0, agentUID); err != nil {
			return err
		}
	}
	return nil
}

// openManagedDir walks rel below base with O_NOFOLLOW, so a symlink the agent user
// planted in a directory it owns aborts the conversion instead of being followed.
func (o *Options) openManagedDir(base string, rel []string, mode os.FileMode) (*os.File, error) {
	root := o.path(base)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, err
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	name := root
	for _, part := range rel {
		name = filepath.Join(name, part)
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENOENT) {
			if merr := unix.Mkdirat(fd, part, uint32(mode.Perm())); merr != nil && !errors.Is(merr, unix.EEXIST) {
				_ = unix.Close(fd)
				return nil, merr
			}
			next, err = unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		}
		_ = unix.Close(fd)
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.ENOTDIR) {
			return nil, fmt.Errorf("%s is a symlink or not a directory; refusing to convert", name)
		}
		if err != nil {
			return nil, err
		}
		fd = next
	}
	return os.NewFile(uintptr(fd), name), nil
}

func (o *Options) secureDir(dir *os.File, uid, gid int, mode os.FileMode) error {
	if err := o.Chown(dir, uid, gid); err != nil {
		return err
	}
	return dir.Chmod(mode)
}

// secureEntry only changes single-link regular files owned by root or the agent user;
// anything else in a directory the agent owns may be a link to a file of another user.
func (o *Options) secureEntry(dir *os.File, name string, uid, gid int, mode os.FileMode, agentUID int) error {
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	path := filepath.Join(dir.Name(), name)
	if errors.Is(err, unix.ELOOP) {
		o.Logger.WithField("path", path).Warn("harden: skipping a symlink")
		return nil
	}
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), path)
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	owner := int(st.Uid)
	switch {
	case st.Mode&unix.S_IFMT != unix.S_IFREG:
		o.Logger.WithField("path", path).Warn("harden: skipping a file that is not regular")
		return nil
	case st.Nlink != 1:
		o.Logger.WithField("path", path).Warn("harden: skipping a file with more than one link")
		return nil
	case owner != 0 && owner != agentUID && owner != os.Geteuid():
		o.Logger.WithField("path", path).Warn("harden: skipping a file owned by another user")
		return nil
	}
	if err := o.Chown(f, uid, gid); err != nil {
		return err
	}
	if mode != 0 {
		return f.Chmod(mode)
	}
	return nil
}

func (o *Options) writeFile(p string, data []byte, mode os.FileMode, uid, gid int) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), ".patchmon-harden-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := o.Chown(tmp, uid, gid); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, p)
}

func (o *Options) installHelper(ini Init) error {
	switch ini {
	case InitSystemd:
		if err := o.writeFile(o.path(helperSocketPath), []byte(helperSocketUnit), 0o644, 0, 0); err != nil {
			return err
		}
		if err := o.writeFile(o.path(helperServicePath), []byte(helperServiceUnit), 0o644, 0, 0); err != nil {
			return err
		}
		if err := o.Run("systemctl", "daemon-reload"); err != nil {
			return err
		}
		if err := o.Run("systemctl", "enable", "--now", "patchmon-helper.socket"); err != nil {
			return err
		}
	case InitOpenRC:
		if err := o.writeFile(o.path(helperInitPath), []byte(helperInitScript), 0o755, 0, 0); err != nil {
			return err
		}
		if !exists(o.path(helperRunlevel)) {
			if err := o.Run("rc-update", "add", privileged.HelperService, "default"); err != nil {
				return err
			}
		}
		if err := o.Run("rc-service", privileged.HelperService, "restart"); err != nil {
			return err
		}
	}
	return o.WaitReady(ini)
}

func (o *Options) waitHelper(ini Init) error {
	if ini == InitSystemd {
		return o.Run("systemctl", "is-active", "--quiet", "patchmon-helper.socket")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if info, err := os.Lstat(o.path(privileged.SocketPath)); err == nil && info.Mode()&os.ModeSocket != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not appear", privileged.SocketPath)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// startableAgentUnit returns the agent unit this host can start, checked together with the agent's drop-ins: the
// full one, or without mount options (reduced) when systemd cannot set those up. Any other failure is an error,
// because a unit that does not start would leave the host without an agent.
func (o *Options) startableAgentUnit() (unit string, reduced bool, err error) {
	defer func() {
		_ = o.Run("systemctl", "reset-failed", checkUnitName)
		_ = os.Remove(o.path(checkUnitPath))
		_ = o.Run("systemctl", "daemon-reload")
	}()
	dropIns, err := o.agentDropIns()
	if err != nil {
		return "", false, err
	}
	full := agentUnitFor(o.systemdVersion())
	noMounts, fullErr := o.tryUnit(full, dropIns)
	if fullErr == nil {
		return full, false, nil
	}
	if !noMounts {
		return "", false, fullErr
	}
	without := withoutMounts(full)
	if _, err := o.tryUnit(without, dropIns); err != nil {
		return "", false, err
	}
	o.Logger.WithError(fullErr).Warn("harden: this host does not let a service set up its own mounts, so the agent runs as patchmon with a reduced sandbox. In an LXC container, nesting is usually off. After changing that, run patchmon-agent harden as root")
	return without, true, nil
}

func cannotStart(err error) error {
	return fmt.Errorf("the agent's service would not start as the patchmon user, see journalctl -u %s; a drop-in in %s.d/ may need root: %w", checkUnitName, agentUnitPath, err)
}

// agentDropIns returns the contents of the drop-ins systemd applies to the agent's service, in order.
func (o *Options) agentDropIns() ([]string, error) {
	if err := o.Run("systemctl", "daemon-reload"); err != nil {
		return nil, err
	}
	out, err := o.Output("systemctl", "show", "-p", "DropInPaths", "patchmon-agent.service")
	if err != nil {
		return nil, fmt.Errorf("reading the agent service's drop-ins: %w", err)
	}
	var all []string
	for _, p := range strings.Fields(strings.TrimPrefix(strings.TrimSpace(out), "DropInPaths=")) {
		data, err := os.ReadFile(o.path(p))
		if err != nil {
			return nil, fmt.Errorf("reading a drop-in of the agent service: %w", err)
		}
		if line := privilegedExecLine(string(data)); line != "" {
			return nil, privilegedExecError(line)
		}
		all = append(all, string(data))
	}
	return all, nil
}

// tryUnit starts the check service for unit. noMounts is set only when systemd itself reports that it could not set up the mounts.
func (o *Options) tryUnit(unit string, dropIns []string) (noMounts bool, err error) {
	check, err := checkUnitFor(unit, dropIns)
	if err != nil {
		return false, err
	}
	if err := o.writeFile(o.path(checkUnitPath), []byte(check), 0o644, 0, 0); err != nil {
		return false, err
	}
	if err := o.Run("systemctl", "daemon-reload"); err != nil {
		return false, err
	}
	if err := o.checkEffectiveUser(checkUnitName); err != nil {
		return false, err
	}
	if err := o.Run("systemctl", "start", checkUnitName); err != nil {
		out, showErr := o.Output("systemctl", "show", "-p", "ExecMainStatus", "-p", "ExecCondition", "-p", "ExecStartPre", checkUnitName)
		return showErr == nil && namespaceStatus.MatchString(out), cannotStart(err)
	}
	return false, nil
}

// namespaceStatus is systemd's exit code 226/NAMESPACE, of the main process or of one that runs before it.
var namespaceStatus = regexp.MustCompile(`(?m)(^ExecMainStatus=|\bstatus=)226\b`)

// Sandbox describes the sandbox of the agent's systemd service, or returns "" on a host without one.
func Sandbox(o Options) string {
	o.defaults()
	if o.DetectInit() != InitSystemd {
		return ""
	}
	switch o.agentUser(InitSystemd) {
	case "unknown":
		return "unknown"
	case privileged.User:
	default:
		return "none, the service runs as root"
	}
	if data, err := os.ReadFile(o.path(agentUnitPath)); err == nil && strings.Contains(string(data), reducedSandboxNote) {
		return "reduced: this host does not let a service set up its own mounts (in an LXC container, nesting is usually off). After changing that, run patchmon-agent harden as root"
	}
	return "full"
}

func (o *Options) installAgent(ini Init, content string) error {
	p, mode := o.path(agentUnitPath), os.FileMode(0o644)
	if ini == InitOpenRC {
		p, mode = o.path(agentInitPath), 0o755
	}
	old, readErr := os.ReadFile(p)
	if err := o.writeFile(p, []byte(content), mode, 0, 0); err != nil {
		return err
	}
	var err error
	if ini == InitSystemd {
		if err = o.Run("systemctl", "daemon-reload"); err == nil {
			err = o.checkEffectiveUser("patchmon-agent.service")
		}
	}
	if err == nil {
		// Last: a marker next to a root service makes the agent refuse to start.
		if err = o.writeMarker(); err != nil {
			err = fmt.Errorf("writing %s: %w", privileged.MarkerPath, err)
		}
	}
	if err != nil && readErr == nil {
		if rerr := o.writeFile(p, old, mode, 0, 0); rerr != nil {
			return errors.Join(err, rerr)
		}
		if ini == InitSystemd {
			_ = o.Run("systemctl", "daemon-reload")
		}
	}
	return err
}

// systemdVersion returns the running systemd's version, or 0 when it cannot be read.
func (o *Options) systemdVersion() int {
	out, err := o.Output("systemctl", "--version")
	n := 0
	if err == nil {
		if f := strings.Fields(strings.SplitN(out, "\n", 2)[0]); len(f) >= 2 && f[0] == "systemd" {
			n, err = strconv.Atoi(strings.SplitN(f[1], ".", 2)[0])
		} else {
			err = errors.New("unexpected systemctl --version output")
		}
	}
	if err != nil {
		o.Logger.WithError(err).Warn("harden: could not read the systemd version; writing the agent unit for systemd 232 and later")
		return 0
	}
	return n
}

// checkEffectiveUser catches a drop-in that keeps the agent root through User= or a privileged Exec prefix.
func (o *Options) checkEffectiveUser(name string) error {
	out, err := o.Output("systemctl", "show", "-p", "User", name)
	if err != nil {
		return fmt.Errorf("reading the agent service's effective user: %w", err)
	}
	if user := strings.TrimPrefix(strings.TrimSpace(out), "User="); user != privileged.User {
		return fmt.Errorf("patchmon-agent.service would still run as %q; a drop-in in /etc/systemd/system/patchmon-agent.service.d/ probably sets User=. Remove it and run patchmon-agent harden again", user)
	}
	unit, err := o.Output("systemctl", "cat", name)
	if err != nil {
		return fmt.Errorf("reading the agent service's unit files: %w", err)
	}
	if line := privilegedExecLine(unit); line != "" {
		return privilegedExecError(line)
	}
	return nil
}

func privilegedExecError(line string) error {
	return fmt.Errorf("patchmon-agent.service has %q, which runs as root despite User=; a drop-in in /etc/systemd/system/patchmon-agent.service.d/ probably sets it. Remove it and run patchmon-agent harden again", line)
}

var execDirectives = map[string]bool{
	"ExecCondition": true, "ExecStartPre": true, "ExecStart": true, "ExecStartPost": true,
	"ExecReload": true, "ExecStop": true, "ExecStopPost": true,
}

func privilegedExecLine(unit string) string {
	for _, line := range unitLines(unit) {
		key, val, ok := strings.Cut(line, "=")
		if !ok || !execDirectives[strings.TrimSpace(key)] {
			continue
		}
		val = strings.TrimSpace(val)
		prefix := val[:len(val)-len(strings.TrimLeft(val, "@-:+!| \t"))]
		if strings.ContainsAny(prefix, "+!") {
			return line
		}
	}
	return ""
}

func (o *Options) writeMarker() error {
	v := o.Version
	if v == "" {
		v = "unknown"
	}
	return o.writeFile(o.path(privileged.MarkerPath), []byte(v+"\n"), 0o644, 0, 0)
}

func (o *Options) restartAgent(ini Init) error {
	if ini == InitSystemd {
		return o.Run("systemctl", "--no-block", "restart", "patchmon-agent.service")
	}
	cmd := exec.Command("rc-service", privileged.AgentService, "restart")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// GrantDocker adds patchmon to the docker group when that group exists.
func GrantDocker(o Options) (bool, error) {
	o.defaults()
	g, ok := o.lookup("docker", true)
	if !ok {
		return false, nil
	}
	for _, m := range g.members {
		if strings.TrimSpace(m) == privileged.User {
			return false, nil
		}
	}
	if _, err := o.LookPath("usermod"); err == nil {
		return true, o.Run("usermod", "-a", "-G", "docker", privileged.User)
	}
	if _, err := o.LookPath("addgroup"); err == nil {
		return true, o.Run("addgroup", privileged.User, "docker")
	}
	return false, errors.New("neither usermod nor addgroup is available")
}

// RevokeDocker removes patchmon from the docker group when it is a member.
func RevokeDocker(o Options) (bool, error) {
	o.defaults()
	g, ok := o.lookup("docker", true)
	if !ok {
		return false, nil
	}
	member := false
	for _, m := range g.members {
		if strings.TrimSpace(m) == privileged.User {
			member = true
		}
	}
	if !member {
		return false, nil
	}
	if _, err := o.LookPath("gpasswd"); err == nil {
		return true, o.Run("gpasswd", "-d", privileged.User, "docker")
	}
	if _, err := o.LookPath("delgroup"); err == nil {
		return true, o.Run("delgroup", privileged.User, "docker")
	}
	if _, err := o.LookPath("deluser"); err == nil {
		return true, o.Run("deluser", privileged.User, "docker")
	}
	return false, errors.New("none of gpasswd, delgroup or deluser is available")
}

// Marked reports whether a root-owned conversion marker exists.
func Marked(o Options) bool {
	info, err := os.Lstat(o.path(privileged.MarkerPath))
	return err == nil && privileged.OwnedByRoot(info)
}

// Status describes the privilege separation state.
func Status(o Options) string {
	o.defaults()
	var b bytes.Buffer
	ini := o.DetectInit()
	name := string(ini)
	if name == "" {
		name = "none (cron or manual start: the agent stays root)"
	}
	fmt.Fprintf(&b, "Service manager: %s\n", name)
	if uid, gid, ok := LookupAgentUser(o); ok {
		fmt.Fprintf(&b, "patchmon user:   uid %d, gid %d\n", uid, gid)
	} else {
		fmt.Fprintf(&b, "patchmon user:   missing\n")
	}
	pol, warnings := o.LoadPolicy(o.path(privileged.PolicyPath))
	fmt.Fprintf(&b, "Policy:          mode %s, run_as_root %t, allow_compliance %t, allow_remediation %t, allow_docker_socket %t, allow_reboot %t, allow_package_cleanup %t, allow_package_purge %t, allow_hooks %t, hooks_remote_managed %t\n",
		pol.Mode, pol.RunAsRoot, pol.AllowCompliance, pol.AllowRemediation, pol.AllowDockerSocket, pol.AllowReboot, pol.AllowPackageCleanup, pol.AllowPackagePurge, pol.AllowHooks, pol.HooksRemoteManaged)
	for _, w := range warnings {
		fmt.Fprintf(&b, "  warning: %s\n", w)
	}
	if data, err := os.ReadFile(o.path(privileged.MarkerPath)); err == nil {
		fmt.Fprintf(&b, "Converted by:    %s\n", strings.TrimSpace(string(data)))
	} else {
		fmt.Fprintf(&b, "Converted by:    not converted\n")
	}
	fmt.Fprintf(&b, "Agent runs as:   %s\n", o.agentUser(ini))
	if s := Sandbox(o); s != "" {
		fmt.Fprintf(&b, "Sandbox:         %s\n", s)
	}
	if info, err := os.Lstat(o.path(privileged.SocketPath)); err == nil && info.Mode()&os.ModeSocket != 0 {
		fmt.Fprintf(&b, "Helper socket:   %s (%s)\n", privileged.SocketPath, info.Mode().Perm())
	} else {
		fmt.Fprintf(&b, "Helper socket:   not present (with systemd it appears on first use)\n")
	}
	return b.String()
}

func (o *Options) agentUser(ini Init) string {
	var p, key string
	switch ini {
	case InitSystemd:
		p, key = o.path(agentUnitPath), "User="
	case InitOpenRC:
		p, key = o.path(agentInitPath), "command_user="
	default:
		return "root"
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return "unknown"
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, key) {
			return strings.Trim(strings.TrimPrefix(line, key), `"`)
		}
	}
	return "root"
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}
