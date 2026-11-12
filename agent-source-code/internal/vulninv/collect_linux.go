//go:build linux

package vulninv

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	maxChangelogSources = 50
	changelogTimeout    = 30 * time.Second
	maxHashBytes        = 512 << 20
	maxBuildInfoBytes   = 256 << 20
	maxConfigBytes      = 8 << 20
)

type linuxState struct {
	owners      map[string]string
	ownersBuilt bool
	srcOf       map[string]string
}

func platformCollectors() []collector {
	st := &linuxState{srcOf: map[string]string{}}
	return []collector{
		{"os", 5 * time.Second, st.collectOS},
		{"packages", 90 * time.Second, st.collectPackages},
		{"kernel", 10 * time.Second, st.collectKernel},
		{"pending_fix_cves", 5 * time.Minute, st.collectPendingFixes},
		{"unmanaged", 90 * time.Second, st.collectUnmanaged},
		{"listening", 30 * time.Second, st.collectListening},
		{"firewall", 30 * time.Second, st.collectFirewall},
		{"users", 30 * time.Second, st.collectUsers},
		{"websites", 30 * time.Second, st.collectWebsites},
	}
}

func run(ctx context.Context, name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	cmd := groupCommand(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C", "DEBIAN_FRONTEND=noninteractive", "PAGER=cat")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return stdout.String(), fmt.Errorf("%s: %w: %s", name, err, msg)
	}
	return stdout.String(), nil
}

func has(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (st *linuxState) collectOS(_ context.Context, inv *Inventory) error {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		b, err = os.ReadFile("/usr/lib/os-release")
		if err != nil {
			return err
		}
	}
	inv.OS = ParseOSRelease(string(b))
	return nil
}

func (st *linuxState) collectPackages(ctx context.Context, inv *Inventory) error {
	switch {
	case has("dpkg-query"):
		out, err := run(ctx, "dpkg-query", "-W", "-f=${Package}\t${Version}\t${Architecture}\t${source:Package}\t${source:Version}\t${db:Status-Abbrev}\n")
		if err != nil && out == "" {
			return err
		}
		ns := "debian"
		if inv.OS.ID == "ubuntu" || inv.OS.Codename != "" && ubuntuCodename(inv.OS.Codename) {
			ns = "ubuntu"
		}
		for _, p := range ParseDpkgQuery(out) {
			p.PURL = DebPURL(ns, p, inv.OS.Codename)
			st.srcOf[p.Name] = p.Source
			inv.Packages = append(inv.Packages, p)
		}
	case has("rpm"):
		out, err := run(ctx, "rpm", "-qa", "--qf", "%{NAME}\t%{EPOCH}\t%{VERSION}-%{RELEASE}\t%{ARCH}\t%{SOURCERPM}\n")
		if err != nil && out == "" {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Split(line, "\t")
			if len(f) < 5 || f[0] == "gpg-pubkey" {
				continue
			}
			epoch := f[1]
			if epoch == "(none)" {
				epoch = ""
			}
			ver := f[2]
			if epoch != "" && epoch != "0" {
				ver = epoch + ":" + ver
			}
			src, _ := SplitNEVRA(strings.TrimSuffix(f[4], ".rpm"))
			if src == "(none)" {
				src = ""
			}
			inv.Packages = append(inv.Packages, Package{Name: f[0], Version: ver, Arch: f[3], Source: src, PURL: RPMPURL(inv.OS, f[0], epoch, f[2], f[3])})
		}
	case fileExists("/lib/apk/db/installed"):
		b, err := os.ReadFile("/lib/apk/db/installed")
		if err != nil {
			return err
		}
		var p Package
		emit := func() {
			if p.Name != "" {
				p.PURL = buildPURL("apk", "alpine", p.Name, p.Version, map[string]string{"arch": p.Arch, "distro": "alpine-" + inv.OS.VersionID})
				inv.Packages = append(inv.Packages, p)
			}
			p = Package{}
		}
		for _, line := range strings.Split(string(b), "\n") {
			if line == "" {
				emit()
				continue
			}
			if len(line) < 2 || line[1] != ':' {
				continue
			}
			v := line[2:]
			switch line[0] {
			case 'P':
				p.Name = v
			case 'V':
				p.Version = v
			case 'A':
				p.Arch = v
			case 'o':
				p.Source = v
			}
		}
		emit()
	case has("pacman"):
		out, err := run(ctx, "pacman", "-Q")
		if err != nil && out == "" {
			return err
		}
		for _, line := range strings.Split(out, "\n") {
			f := strings.Fields(line)
			if len(f) == 2 {
				inv.Packages = append(inv.Packages, Package{Name: f[0], Version: f[1], PURL: buildPURL("alpm", "arch", f[0], f[1], nil)})
			}
		}
	default:
		return errors.New("no supported package manager found")
	}
	return nil
}

func ubuntuCodename(c string) bool {
	switch c {
	case "trusty", "xenial", "bionic", "focal", "jammy", "kinetic", "lunar", "mantic", "noble", "oracular", "plucky", "questing", "resolute":
		return true
	}
	return false
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (st *linuxState) collectKernel(_ context.Context, inv *Inventory) error {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return err
	}
	inv.Kernel.Running = strings.TrimSpace(string(b))
	entries, _ := os.ReadDir("/lib/modules")
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join("/lib/modules", e.Name())
		if fileExists(filepath.Join(dir, "modules.dep")) || fileExists(filepath.Join(dir, "kernel")) || fileExists(filepath.Join(dir, "vmlinuz")) {
			inv.Kernel.Installed = append(inv.Kernel.Installed, e.Name())
		}
	}
	if len(inv.Kernel.Installed) == 0 {
		matches, _ := filepath.Glob("/boot/vmlinuz-*")
		for _, m := range matches {
			v := strings.TrimPrefix(filepath.Base(m), "vmlinuz-")
			if !strings.Contains(v, "rescue") {
				inv.Kernel.Installed = append(inv.Kernel.Installed, v)
			}
		}
	}
	sort.Slice(inv.Kernel.Installed, func(i, j int) bool {
		return CompareKernel(inv.Kernel.Installed[i], inv.Kernel.Installed[j]) > 0
	})
	inv.Kernel.RebootRequired = fileExists("/var/run/reboot-required")
	if len(inv.Kernel.Installed) > 0 && CompareKernel(inv.Kernel.Installed[0], inv.Kernel.Running) > 0 {
		inv.Kernel.RebootRequired = true
	}
	return nil
}

func (st *linuxState) collectPendingFixes(ctx context.Context, inv *Inventory) error {
	switch {
	case has("apt-get") && has("apt"):
		out, err := run(ctx, "apt", "list", "--upgradable")
		if err != nil && out == "" {
			return err
		}
		ups := ParseAptUpgradable(out)
		bySource := map[string][]int{}
		var sources []string
		base := len(inv.PendingFixCVEs)
		for _, u := range ups {
			src := st.srcOf[u.Name]
			if src == "" {
				src = u.Name
			}
			if _, ok := bySource[src]; !ok {
				sources = append(sources, src)
			}
			bySource[src] = append(bySource[src], len(inv.PendingFixCVEs))
			inv.PendingFixCVEs = append(inv.PendingFixCVEs, PendingFix{Package: u.Name, CandidateVersion: u.Candidate, CVEs: []string{}, Source: "unchecked"})
		}
		sources = KernelSourcesFirst(sources)
		var errs []error
		checked := 0
		for i, src := range sources {
			if i >= maxChangelogSources {
				break
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			idx := bySource[src]
			first := ups[idx[0]-base]
			checked++
			cctx, cancel := context.WithTimeout(ctx, changelogTimeout)
			log, err := run(cctx, "apt-get", "changelog", "--", first.Name)
			cancel()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", src, err))
				continue
			}
			cves := ChangelogCVEs(log, first.Installed)
			for _, j := range idx {
				inv.PendingFixCVEs[j].CVEs = cves
				inv.PendingFixCVEs[j].Source = "changelog"
			}
		}
		if len(errs) > 0 {
			return fmt.Errorf("%d of %d changelogs failed, first: %w", len(errs), checked, errs[0])
		}
	case has("dnf") || has("yum"):
		bin := "dnf"
		if !has("dnf") {
			bin = "yum"
		}
		out, err := run(ctx, bin, "-q", "updateinfo", "list", "--updates", "--cves")
		if err != nil && out == "" {
			out, err = run(ctx, bin, "-q", "updateinfo", "list", "cves")
			if err != nil && out == "" {
				return err
			}
		}
		inv.PendingFixCVEs = append(inv.PendingFixCVEs, ParseDnfUpdateinfoCVEs(out)...)
	}
	return nil
}

func (st *linuxState) ownerIndex() map[string]string {
	if st.ownersBuilt {
		return st.owners
	}
	st.ownersBuilt = true
	st.owners = map[string]string{}
	switch {
	case fileExists("/var/lib/dpkg/info"):
		lists, _ := filepath.Glob("/var/lib/dpkg/info/*.list")
		for _, l := range lists {
			pkg := strings.TrimSuffix(filepath.Base(l), ".list")
			if i := strings.IndexByte(pkg, ':'); i >= 0 {
				pkg = pkg[:i]
			}
			f, err := os.Open(l)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				st.owners[sc.Text()] = pkg
			}
			_ = f.Close()
		}
	case fileExists("/lib/apk/db/installed"):
		b, _ := os.ReadFile("/lib/apk/db/installed")
		var pkg, dir string
		for _, line := range strings.Split(string(b), "\n") {
			if len(line) < 2 || line[1] != ':' {
				continue
			}
			switch line[0] {
			case 'P':
				pkg = line[2:]
			case 'F':
				dir = "/" + line[2:]
			case 'R':
				st.owners[filepath.Join(dir, line[2:])] = pkg
			}
		}
	}
	return st.owners
}

func (st *linuxState) ownerOf(ctx context.Context, paths []string) map[string]string {
	res := map[string]string{}
	idx := st.ownerIndex()
	if len(idx) > 0 {
		for _, p := range paths {
			for _, c := range pathVariants(p) {
				if pkg, ok := idx[c]; ok {
					res[p] = pkg
					break
				}
			}
		}
		return res
	}
	if has("rpm") && len(paths) > 0 {
		out, _ := run(ctx, "rpm", append([]string{"-qf", "--qf", "%{NAME}\n"}, paths...)...)
		lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
		if len(lines) == len(paths) {
			for i, l := range lines {
				if !strings.Contains(l, " ") && l != "" {
					res[paths[i]] = l
				}
			}
		}
	}
	return res
}

func pathVariants(p string) []string {
	v := []string{p}
	if strings.HasPrefix(p, "/usr/") {
		v = append(v, strings.TrimPrefix(p, "/usr"))
	} else {
		v = append(v, "/usr"+p)
	}
	if r, err := filepath.EvalSymlinks(p); err == nil && r != p {
		v = append(v, r)
	}
	return v
}

type procInfo struct {
	pid  int
	path string
	comm string
	uid  string
	ns   string
}

func listProcs() []procInfo {
	entries, _ := os.ReadDir("/proc")
	selfNS, _ := os.Readlink("/proc/1/ns/mnt")
	var procs []procInfo
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		base := "/proc/" + e.Name()
		exe, err := os.Readlink(base + "/exe")
		if err != nil || exe == "" {
			continue
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		comm, _ := os.ReadFile(base + "/comm")
		ns, _ := os.Readlink(base + "/ns/mnt")
		p := procInfo{pid: pid, path: exe, comm: strings.TrimSpace(string(comm))}
		if ns != selfNS && inContainer(base) {
			p.ns = ns
		}
		if st, err := os.ReadFile(base + "/status"); err == nil {
			for _, l := range strings.Split(string(st), "\n") {
				if strings.HasPrefix(l, "Uid:") {
					if f := strings.Fields(l); len(f) > 1 {
						p.uid = f[1]
					}
					break
				}
			}
		}
		procs = append(procs, p)
	}
	return procs
}

func inContainer(procDir string) bool {
	b, err := os.ReadFile(procDir + "/cgroup")
	if err != nil {
		return false
	}
	c := string(b)
	for _, m := range []string{"docker", "containerd", "kubepods", "libpod", "podman", "/lxc", "crio-"} {
		if strings.Contains(c, m) {
			return true
		}
	}
	return false
}

func userName(uid string) string {
	if u, err := user.LookupId(uid); err == nil {
		return u.Username
	}
	return uid
}

func (st *linuxState) collectUnmanaged(ctx context.Context, inv *Inventory) error {
	procs := listProcs()
	seen := map[string]procInfo{}
	var paths []string
	for _, p := range procs {
		key := p.ns + p.path
		if _, ok := seen[key]; ok || strings.HasPrefix(p.path, "/snap/") {
			continue
		}
		seen[key] = p
		if p.ns == "" {
			paths = append(paths, p.path)
		}
	}
	owners := st.ownerOf(ctx, paths)
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p := seen[k]
		if p.ns == "" {
			if _, owned := owners[p.path]; owned {
				continue
			}
		}
		u := Unmanaged{Path: p.path, PID: p.pid, Process: p.comm, User: userName(p.uid), Kind: "elf", PURLs: []string{}}
		if p.ns != "" {
			u.Kind = "container"
		}
		exe := fmt.Sprintf("/proc/%d/exe", p.pid)
		fi, err := os.Stat(exe)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxHashBytes {
			inv.Unmanaged = append(inv.Unmanaged, u)
			continue
		}
		u.SHA256 = hashFile(ctx, exe)
		if fi.Size() > maxBuildInfoBytes {
			inv.Unmanaged = append(inv.Unmanaged, u)
			continue
		}
		if bi, err := buildinfo.ReadFile(exe); err == nil {
			if u.Kind != "container" {
				u.Kind = "go"
			}
			if sv := GoStdlibVersion(bi.GoVersion); sv != "" {
				u.PURLs = append(u.PURLs, GoPURL("stdlib", sv))
				u.Version = bi.GoVersion
			}
			if bi.Main.Path != "" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
				u.PURLs = append(u.PURLs, GoPURL(bi.Main.Path, bi.Main.Version))
				u.Version = bi.Main.Version
			}
			for _, d := range bi.Deps {
				if d.Replace != nil {
					d = d.Replace
				}
				if d.Version != "" && !strings.HasPrefix(d.Path, ".") && !strings.HasPrefix(d.Path, "/") {
					u.PURLs = append(u.PURLs, GoPURL(d.Path, d.Version))
				}
			}
		}
		inv.Unmanaged = append(inv.Unmanaged, u)
	}
	return nil
}

func hashFile(ctx context.Context, p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	r := io.LimitReader(f, maxHashBytes)
	for {
		if ctx.Err() != nil {
			return ""
		}
		n, err := r.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return ""
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// groupCommand runs the child in its own process group and kills the whole group on timeout, so helpers it spawns do not outlive it.
func groupCommand(ctx context.Context, path string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

func (st *linuxState) collectListening(ctx context.Context, inv *Inventory) error {
	var ls []Listener
	out, err := run(ctx, "ss", "-H", "-tulnp")
	if err == nil {
		ls = ParseSS(out)
	} else {
		ls = procNetListeners()
		if len(ls) == 0 {
			return err
		}
	}
	seen := map[string]bool{}
	var exes []string
	exeOf := map[int]string{}
	for _, l := range ls {
		if l.PID > 0 {
			if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", l.PID)); err == nil {
				exe = strings.TrimSuffix(exe, " (deleted)")
				exeOf[l.PID] = exe
				exes = append(exes, exe)
			}
		}
	}
	owners := st.ownerOf(ctx, exes)
	for _, l := range ls {
		key := fmt.Sprintf("%s|%s|%d", l.Proto, l.Address, l.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		if exe, ok := exeOf[l.PID]; ok {
			l.Package = owners[exe]
		}
		inv.Listening = append(inv.Listening, l)
	}
	return nil
}

func procNetListeners() []Listener {
	inodePID := map[string]int{}
	for _, p := range listProcs() {
		fds, _ := os.ReadDir(fmt.Sprintf("/proc/%d/fd", p.pid))
		for _, fd := range fds {
			if t, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/%s", p.pid, fd.Name())); err == nil && strings.HasPrefix(t, "socket:[") {
				inodePID[strings.TrimSuffix(strings.TrimPrefix(t, "socket:["), "]")] = p.pid
			}
		}
	}
	var ls []Listener
	for _, src := range []struct{ file, proto string }{{"/proc/net/tcp", "tcp"}, {"/proc/net/tcp6", "tcp"}, {"/proc/net/udp", "udp"}, {"/proc/net/udp6", "udp"}} {
		b, err := os.ReadFile(src.file)
		if err != nil {
			continue
		}
		ls = append(ls, ParseProcNet(string(b), src.proto, inodePID)...)
	}
	for i := range ls {
		if ls[i].PID > 0 {
			if c, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", ls[i].PID)); err == nil {
				ls[i].Process = strings.TrimSpace(string(c))
			}
		}
	}
	return ls
}

func (st *linuxState) collectFirewall(ctx context.Context, inv *Inventory) error {
	var errs []error
	try := func(fw Firewall, err error) bool {
		if err != nil {
			errs = append(errs, err)
			return false
		}
		if fw.Active {
			inv.Firewall = fw
			return true
		}
		if inv.Firewall.Backend == "none" {
			inv.Firewall = fw
		}
		return false
	}
	if has("ufw") {
		out, err := run(ctx, "ufw", "status", "verbose")
		if try(ParseUFWStatus(out), err) {
			return nil
		}
	}
	if has("firewall-cmd") {
		state, _ := run(ctx, "firewall-cmd", "--state")
		if strings.TrimSpace(state) == "running" {
			out, err := run(ctx, "firewall-cmd", "--list-all")
			if try(ParseFirewalldListAll(out), err) {
				return nil
			}
		}
	}
	if has("nft") {
		out, err := run(ctx, "nft", "list", "ruleset")
		if try(ParseNftRuleset(out), err) {
			return nil
		}
	}
	if has("iptables") {
		out, err := run(ctx, "iptables", "-S", "INPUT")
		if try(ParseIptables(out), err) {
			return nil
		}
	}
	if inv.Firewall.Backend == "none" && len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (st *linuxState) collectUsers(ctx context.Context, inv *Inventory) error {
	passwd, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return err
	}
	shadow := map[string]string{}
	var shadowErr error
	if b, err := os.ReadFile("/etc/shadow"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.SplitN(line, ":", 3)
			if len(f) >= 2 {
				shadow[f[0]] = ShadowPasswordState(f[1])
			}
		}
	} else {
		shadowErr = err
	}
	uidMin := loginDefsInt("UID_MIN", 1000)
	sudoers := sudoUsers()
	last := map[string]string{}
	if out, err := run(ctx, "lastlog"); err == nil {
		last = ParseLastlog(out)
	}
	if len(last) == 0 {
		if out, err := run(ctx, "last", "-F", "-w"); err == nil {
			last = ParseLast(out, time.Local)
		}
	}
	for _, line := range strings.Split(string(passwd), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 {
			continue
		}
		uid, err := strconv.Atoi(f[2])
		if err != nil {
			continue
		}
		name, home, shell := f[0], f[5], f[6]
		pw, ok := shadow[name]
		if !ok {
			pw = "none"
			if shadowErr != nil {
				pw = "unknown"
			}
			if f[1] == "" {
				pw = "empty"
			}
		}
		interactive := loginShell(shell)
		keys := hasKeys(home)
		include := uid == 0 || (uid >= uidMin && uid != 65534) || (interactive && (pw == "set" || pw == "empty" || keys || sudoers[name]))
		if !include {
			continue
		}
		u := User{Name: name, UID: uid, Shell: shell, Password: pw, Sudo: uid == 0 || sudoers[name], HasAuthorizedKeys: keys}
		if t, ok := last[name]; ok {
			t := t
			u.LastLogin = &t
		}
		inv.Users = append(inv.Users, u)
	}
	if shadowErr != nil {
		return fmt.Errorf("password states unknown: %w", shadowErr)
	}
	return nil
}

func loginShell(s string) bool {
	return s != "" && !strings.HasSuffix(s, "/nologin") && !strings.HasSuffix(s, "/false") && s != "/bin/sync"
}

func hasKeys(home string) bool {
	for _, n := range []string{"authorized_keys", "authorized_keys2"} {
		if fi, err := os.Stat(filepath.Join(home, ".ssh", n)); err == nil && fi.Size() > 0 {
			return true
		}
	}
	return false
}

func loginDefsInt(key string, def int) int {
	b, err := os.ReadFile("/etc/login.defs")
	if err != nil {
		return def
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && f[0] == key {
			if n, err := strconv.Atoi(f[1]); err == nil {
				return n
			}
		}
	}
	return def
}

func sudoUsers() map[string]bool {
	res := map[string]bool{}
	gids := map[string]bool{}
	if b, err := os.ReadFile("/etc/group"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Split(line, ":")
			if len(f) < 4 {
				continue
			}
			if f[0] == "sudo" || f[0] == "wheel" || f[0] == "admin" {
				gids[f[2]] = true
				for _, m := range strings.Split(f[3], ",") {
					if m != "" {
						res[m] = true
					}
				}
			}
		}
	}
	if b, err := os.ReadFile("/etc/passwd"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if f := strings.Split(line, ":"); len(f) >= 4 && gids[f[3]] {
				res[f[0]] = true
			}
		}
	}
	files := []string{"/etc/sudoers"}
	extra, _ := filepath.Glob("/etc/sudoers.d/*")
	files = append(files, extra...)
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			for _, u := range ParseSudoersUsers(string(b)) {
				if u != "root" && u != "ALL" {
					res[u] = true
				}
			}
		}
	}
	return res
}

func (st *linuxState) collectWebsites(ctx context.Context, inv *Inventory) error {
	var errs []error
	if has("nginx") {
		vout, verr := runCombined(ctx, "nginx", "-v")
		version := ParseNginxVersion(vout)
		dump, err := run(ctx, "nginx", "-T", "-q")
		if err != nil || !strings.Contains(dump, "# configuration file") {
			dump = readConfigTree([]string{"/etc/nginx/nginx.conf", "/etc/nginx/conf.d/*.conf", "/etc/nginx/sites-enabled/*"})
			if err != nil {
				errs = append(errs, err)
			}
		} else if verr != nil && version == "" {
			errs = append(errs, verr)
		}
		for _, w := range ParseNginxDump(dump) {
			w.ServerVersion = version
			inv.Websites = append(inv.Websites, withCert(w))
		}
	}
	apacheBin := ""
	for _, b := range []string{"apache2ctl", "apachectl", "httpd"} {
		if has(b) {
			apacheBin = b
			break
		}
	}
	if apacheBin != "" {
		vout, _ := runCombined(ctx, apacheBin, "-v")
		version := ParseApacheVersion(vout)
		patterns := []string{"/etc/apache2/sites-enabled/*", "/etc/httpd/conf/httpd.conf", "/etc/httpd/conf.d/*.conf", "/etc/apache2/httpd.conf"}
		for _, pat := range patterns {
			files, _ := filepath.Glob(pat)
			for _, f := range files {
				b, err := readLimited(f)
				if err != nil {
					continue
				}
				for _, w := range ParseApacheVhosts(string(b), f) {
					w.ServerVersion = version
					inv.Websites = append(inv.Websites, withCert(w))
				}
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func runCombined(ctx context.Context, name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	cmd := groupCommand(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readLimited(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, maxConfigBytes))
}

func readConfigTree(patterns []string) string {
	var b strings.Builder
	for _, pat := range patterns {
		files, _ := filepath.Glob(pat)
		for _, f := range files {
			data, err := readLimited(f)
			if err != nil {
				continue
			}
			b.WriteString("# configuration file " + f + ":\n")
			b.Write(data)
			b.WriteString("\n")
		}
	}
	return b.String()
}

func withCert(w Website) Website {
	if w.TLS == nil || w.TLS.CertPath == "" || strings.Contains(w.TLS.CertPath, "$") {
		return w
	}
	if fi, err := os.Stat(w.TLS.CertPath); err != nil || !fi.Mode().IsRegular() {
		return w
	}
	b, err := readLimited(w.TLS.CertPath)
	if err != nil {
		return w
	}
	notAfter, issuer, err := CertInfo(b)
	if err == nil {
		w.TLS.NotAfter = notAfter.UTC().Format(time.RFC3339)
		w.TLS.Issuer = issuer
	}
	return w
}
