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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/privileged"

	"github.com/sirupsen/logrus"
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
	LookPath     func(string) (string, error)
	Chown        func(f *os.File, uid, gid int) error
	Restart      func(Init) error
	WaitReady    func(Init) error
}

// Result reports what Run did.
type Result struct {
	Converted bool
	Skipped   string
	Init      Init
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
	if o.LookPath == nil {
		o.LookPath = exec.LookPath
	}
	if o.Chown == nil {
		o.Chown = func(f *os.File, uid, gid int) error { return f.Chown(uid, gid) }
	}
	if o.Restart == nil {
		o.Restart = o.restartAgent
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

	if o.RunAsRootEnv {
		if err := o.writePolicyIfMissing(true); err != nil {
			return res, err
		}
		res.Skipped = "PATCHMON_RUN_AS_ROOT=1 is set"
		return res, nil
	}
	pol, warnings := privileged.LoadPolicy(o.path(privileged.PolicyPath))
	for _, w := range warnings {
		log.Warn("harden: " + logutil.Sanitize(w))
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
	if err := o.captureMachineID(gid); err != nil {
		return res, fmt.Errorf("recording the machine ID: %w", err)
	}
	if err := o.writePolicyIfMissing(false); err != nil {
		return res, err
	}
	log.Info("harden: applying file ownership and modes")
	if err := o.applyLayout(uid, gid); err != nil {
		return res, fmt.Errorf("applying file ownership: %w", err)
	}
	log.WithField("init", string(ini)).Info("harden: installing the privileged helper")
	if err := o.installHelper(ini); err != nil {
		return res, fmt.Errorf("installing the privileged helper: %w", err)
	}
	if pol.AllowDockerSocket {
		if _, err := GrantDocker(o); err != nil {
			return res, fmt.Errorf("adding patchmon to the docker group: %w", err)
		}
	}
	if err := o.writeMarker(); err != nil {
		return res, fmt.Errorf("writing %s: %w", privileged.MarkerPath, err)
	}
	if err := o.installAgent(ini); err != nil {
		_ = os.Remove(o.path(privileged.MarkerPath))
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

func (o *Options) writePolicyIfMissing(runAsRoot bool) error {
	p := o.path(privileged.PolicyPath)
	if _, err := os.Lstat(p); err == nil {
		if runAsRoot {
			pol, _ := privileged.LoadPolicy(p)
			if !pol.RunAsRoot {
				o.Logger.Warn("harden: PATCHMON_RUN_AS_ROOT=1 is set but " + privileged.PolicyPath + " already exists without run_as_root: true; leaving it unchanged")
			}
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return o.writeFile(p, privileged.DefaultPolicyYAML(runAsRoot), 0o644, 0, 0)
}

type account struct {
	name    string
	id      int
	gid     int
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
		} else if gid, err := strconv.Atoi(parts[3]); err == nil {
			a.gid = gid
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
		return o.secure(p, 0, gid, 0o640)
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
	cfg := o.path(privileged.ConfigDir)
	if err := os.MkdirAll(cfg, 0o750); err != nil {
		return err
	}
	if err := o.secure(cfg, 0, gid, os.ModeSticky|0o770); err != nil {
		return err
	}
	for name, mode := range map[string]os.FileMode{
		"config.yml":             0o600,
		"credentials.yml":        0o600,
		"known_hosts":            0o600,
		".last_update_timestamp": 0o644,
	} {
		if err := o.secureIfExists(filepath.Join(cfg, name), uid, gid, mode); err != nil {
			return err
		}
	}
	logs := filepath.Join(cfg, "logs")
	if err := o.ownTree(logs, uid, gid, 0o750); err != nil {
		return err
	}
	for _, d := range []string{privileged.StateDir, privileged.UpdateDir} {
		p := o.path(d)
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
		if err := o.secure(p, uid, gid, 0o700); err != nil {
			return err
		}
	}
	cache := o.path(privileged.CacheDir)
	if err := os.MkdirAll(cache, 0o755); err != nil {
		return err
	}
	if err := o.secure(cache, 0, 0, 0o755); err != nil {
		return err
	}
	return o.ownTree(o.path(privileged.APKSecDBDir), uid, gid, 0o755)
}

func (o *Options) ownTree(dir string, uid, gid int, dirMode os.FileMode) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	if err := o.secure(dir, uid, gid, dirMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := o.secure(filepath.Join(dir, e.Name()), uid, gid, 0); err != nil {
			return err
		}
	}
	return nil
}

func (o *Options) secureIfExists(p string, uid, gid int, mode os.FileMode) error {
	if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return o.secure(p, uid, gid, mode)
}

// O_NOFOLLOW: the agent user can plant symlinks in the directories it owns. A zero mode keeps the mode.
func (o *Options) secure(p string, uid, gid int, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			o.Logger.WithField("path", p).Warn("harden: skipping a symlink")
			return nil
		}
		return err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		o.Logger.WithField("path", p).Warn("harden: skipping a file that is neither regular nor a directory")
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

func (o *Options) installAgent(ini Init) error {
	p, content, mode := o.path(agentUnitPath), agentUnit, os.FileMode(0o644)
	if ini == InitOpenRC {
		p, content, mode = o.path(agentInitPath), agentInitScript, 0o755
	}
	old, readErr := os.ReadFile(p)
	if err := o.writeFile(p, []byte(content), mode, 0, 0); err != nil {
		return err
	}
	if ini != InitSystemd {
		return nil
	}
	if err := o.Run("systemctl", "daemon-reload"); err != nil {
		if readErr == nil {
			if rerr := o.writeFile(p, old, mode, 0, 0); rerr != nil {
				return errors.Join(err, rerr)
			}
			_ = o.Run("systemctl", "daemon-reload")
		}
		return err
	}
	return nil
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
	pol, warnings := privileged.LoadPolicy(o.path(privileged.PolicyPath))
	fmt.Fprintf(&b, "Policy:          mode %s, run_as_root %t, allow_compliance %t, allow_remediation %t, allow_docker_socket %t\n",
		pol.Mode, pol.RunAsRoot, pol.AllowCompliance, pol.AllowRemediation, pol.AllowDockerSocket)
	for _, w := range warnings {
		fmt.Fprintf(&b, "  warning: %s\n", w)
	}
	if data, err := os.ReadFile(o.path(privileged.MarkerPath)); err == nil {
		fmt.Fprintf(&b, "Converted by:    %s\n", strings.TrimSpace(string(data)))
	} else {
		fmt.Fprintf(&b, "Converted by:    not converted\n")
	}
	fmt.Fprintf(&b, "Agent runs as:   %s\n", o.agentUser(ini))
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
