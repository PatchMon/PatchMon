//go:build darwin

package vulninv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/homebrew"
	"patchmon-agent/internal/macos"
	"patchmon-agent/internal/packages"
)

const (
	socketFilterFW = "/usr/libexec/ApplicationFirewall/socketfilterfw"
	maxApps        = 5000
)

var appDirs = []string{"/Applications"}

type darwinState struct {
	osName     string
	appByPath  map[string]string
	formulaPkg map[string]string
}

func platformCollectors() []collector {
	st := &darwinState{appByPath: map[string]string{}, formulaPkg: map[string]string{}}
	return []collector{
		{"os", 30 * time.Second, st.collectOS},
		{"kernel", 90 * time.Second, st.collectKernel},
		{"applications", 3 * time.Minute, st.collectApps},
		{"homebrew", 4 * time.Minute, st.collectBrew},
		{"listening", 30 * time.Second, st.collectListening},
		{"firewall", 30 * time.Second, st.collectFirewall},
		{"users", 30 * time.Second, st.collectUsers},
	}
}

func (st *darwinState) collectOS(_ context.Context, inv *Inventory) error {
	v, err := macos.ReadSwVers()
	if err != nil {
		return err
	}
	inv.OS = OSInfo{ID: "macos", VersionID: v.ProductVersion, Family: "darwin"}
	st.osName = "macOS"
	inv.Packages = append(inv.Packages, Package{Name: st.osName, Version: v.ProductVersion, Source: "apple", CPE: MacOSCPE(v.ProductVersion)})
	return nil
}

func (st *darwinState) collectKernel(_ context.Context, inv *Inventory) error {
	rel, err := syscall.Sysctl("kern.osrelease")
	if err != nil {
		return err
	}
	inv.Kernel.Running = strings.TrimSpace(rel)
	var errs []error
	staged, err := macos.ReadStagedRestartUpdates()
	if err != nil {
		errs = append(errs, fmt.Errorf("staged updates: %w", err))
	}
	boot, err := macos.BootTime()
	if err != nil {
		errs = append(errs, fmt.Errorf("boot time: %w", err))
	}
	history, err := macos.ReadInstallHistory()
	if err != nil {
		errs = append(errs, fmt.Errorf("install history: %w", err))
	}
	inv.Kernel.RebootRequired, _ = macos.RebootRequired(staged, history, boot)
	return errors.Join(errs...)
}

func appBundles(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			p := filepath.Join(d, e.Name())
			if strings.HasSuffix(e.Name(), ".app") {
				out = append(out, p)
				continue
			}
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			subs, _ := filepath.Glob(filepath.Join(p, "*.app"))
			out = append(out, subs...)
		}
	}
	sort.Strings(out)
	if len(out) > maxApps {
		out = out[:maxApps]
	}
	return out
}

func (st *darwinState) collectApps(ctx context.Context, inv *Inventory) error {
	var failed []string
	for _, p := range appBundles(appDirs) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		v, err := macos.ReadPlistContext(ctx, filepath.Join(p, "Contents", "Info.plist"))
		if err != nil {
			failed = append(failed, filepath.Base(p))
			continue
		}
		a, ok := ParseAppInfo(v, strings.TrimSuffix(filepath.Base(p), ".app"))
		if !ok {
			continue
		}
		st.appByPath[p] = a.Name
		esr := false
		if a.ID == "org.mozilla.firefox" {
			if b, err := os.ReadFile(filepath.Join(p, "Contents", "Resources", "platform.ini")); err == nil {
				esr = FirefoxESR(string(b))
			}
		}
		inv.Packages = append(inv.Packages, withCPEs(Package{Name: a.Name, Version: a.Version, Source: a.ID}, AppCPEs(a.ID, a.Version, esr))...)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d Info.plist files unreadable, first: %s", len(failed), failed[0])
	}
	return nil
}

func (st *darwinState) collectBrew(ctx context.Context, inv *Inventory) error {
	if err := brewStatus(); err != nil {
		if errors.Is(err, homebrew.ErrNotInstalled) {
			return nil
		}
		return err
	}
	out, err := brewRun(ctx, "info", "--json=v2", "--installed")
	if err != nil {
		return err
	}
	brew, err := packages.ParseBrewInfo(out)
	if err != nil {
		return err
	}
	var outdatedErr error
	if o, err := brewRun(ctx, "outdated", "--json=v2"); err != nil {
		outdatedErr = err
	} else if err := brew.ApplyBrewOutdated(o); err != nil {
		outdatedErr = err
	}
	for _, item := range brew.Sorted() {
		p := Package{Name: brew.ReportName(item), Version: BrewVersion(item.Installed), Source: "homebrew"}
		var cpes []string
		if item.Kind == packages.BrewKindFormula {
			cpes = FormulaCPEs(item.ShortName, item.Tap, p.Version)
			st.formulaPkg[item.ShortName] = p.Name
			if item.Outdated && !item.Pinned && item.Available != "" {
				inv.PendingFixCVEs = append(inv.PendingFixCVEs, PendingFix{Package: p.Name, CandidateVersion: BrewVersion(item.Available), CVEs: []string{}, Source: "homebrew"})
			}
		}
		inv.Packages = append(inv.Packages, withCPEs(p, cpes)...)
	}
	if outdatedErr != nil {
		return fmt.Errorf("brew outdated, using brew info outdated flags: %w", outdatedErr)
	}
	return nil
}

var (
	brewStatus = homebrew.Status
	brewRun    = brewOutput
)

func brewOutput(ctx context.Context, args ...string) ([]byte, error) {
	cmd, release, err := homebrew.Command(ctx, args...)
	defer release()
	if err != nil {
		return nil, err
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("brew %s: %w", args[0], err)
	}
	return out, nil
}

// withCPEs repeats p once per CPE, because NVD can file one product under several names.
func withCPEs(p Package, cpes []string) []Package {
	if len(cpes) == 0 {
		return []Package{p}
	}
	out := make([]Package, 0, len(cpes))
	for _, c := range cpes {
		q := p
		q.CPE = c
		out = append(out, q)
	}
	return out
}

func (st *darwinState) ownerOf(exe string) string {
	switch {
	case exe == "":
		return ""
	case strings.HasPrefix(exe, "/System/"), strings.HasPrefix(exe, "/usr/") && !strings.HasPrefix(exe, "/usr/local/"),
		strings.HasPrefix(exe, "/bin/"), strings.HasPrefix(exe, "/sbin/"), strings.HasPrefix(exe, "/Library/Apple/"):
		return st.osName
	}
	for _, prefix := range []string{"/opt/homebrew/Cellar/", "/usr/local/Cellar/", "/opt/homebrew/opt/", "/usr/local/opt/"} {
		if rest, ok := strings.CutPrefix(exe, prefix); ok {
			name, _, _ := strings.Cut(rest, "/")
			return st.formulaPkg[name]
		}
	}
	if i := strings.Index(exe, ".app/"); i >= 0 {
		return st.appByPath[exe[:i+4]]
	}
	return ""
}

func (st *darwinState) collectListening(ctx context.Context, inv *Inventory) error {
	out, err := run(ctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-iUDP", "-FpcPtn")
	if err != nil && out == "" {
		return err
	}
	exes := map[int]string{}
	if ps, err := run(ctx, "ps", "-axo", "pid=,comm="); err == nil {
		exes = ParsePsComm(ps)
	}
	seen := map[string]bool{}
	for _, l := range ParseLsof(out) {
		key := fmt.Sprintf("%s|%s|%d", l.Proto, l.Address, l.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		if exe := exes[l.PID]; exe != "" {
			l.Process = filepath.Base(exe)
			l.Package = st.ownerOf(exe)
		}
		inv.Listening = append(inv.Listening, l)
	}
	return nil
}

func (st *darwinState) collectFirewall(ctx context.Context, inv *Inventory) error {
	var errs []error
	global, err := run(ctx, socketFilterFW, "--getglobalstate", "--getblockall", "--getstealthmode", "--getallowsigned")
	if err != nil && global == "" {
		errs = append(errs, err)
	} else {
		apps, _ := run(ctx, socketFilterFW, "--listapps")
		inv.Firewall = ParseSocketFilterFW(global, apps)
	}
	pfOut, err := run(ctx, "/sbin/pfctl", "-s", "info")
	pfOn, pfKnown := ParsePfInfo(pfOut)
	switch {
	case !pfKnown:
		if os.Geteuid() == 0 && err != nil {
			errs = append(errs, err)
		}
	case pfOn && !inv.Firewall.Active:
		inv.Firewall = Firewall{Backend: "pf", Active: true, DefaultInbound: "unknown", Rules: []FirewallRule{}}
	case pfOn:
		inv.Firewall.Rules = append(inv.Firewall.Rules, FirewallRule{Raw: "pf: enabled"})
	}
	if inv.Firewall.Backend == "none" && len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (st *darwinState) collectUsers(ctx context.Context, inv *Inventory) error {
	out, err := run(ctx, "dscl", "-plist", ".", "-readall", "/Users", "RecordName", "UniqueID", "PrimaryGroupID", "UserShell", "NFSHomeDirectory", "AuthenticationAuthority")
	if err != nil {
		return err
	}
	v, err := macos.ParsePlistXML([]byte(out))
	if err != nil {
		return fmt.Errorf("dscl users: %w", err)
	}
	admins := map[string]bool{}
	if g, err := run(ctx, "dscl", "-plist", ".", "-read", "/Groups/admin", "GroupMembership"); err == nil {
		if gv, err := macos.ParsePlistXML([]byte(g)); err == nil {
			for _, m := range ParseDsclGroupMembers(gv) {
				admins[m] = true
			}
		}
	}
	files := []string{"/etc/sudoers"}
	extra, _ := filepath.Glob("/etc/sudoers.d/*")
	for _, f := range append(files, extra...) {
		if b, err := os.ReadFile(f); err == nil {
			for _, u := range ParseSudoersUsers(string(b)) {
				if u != "root" && u != "ALL" {
					admins[u] = true
				}
			}
		}
	}
	last := map[string]string{}
	if l, err := run(ctx, "last", "-y"); err == nil {
		last = ParseMacLast(l, time.Local)
	}
	for _, d := range ParseDsclUsers(v) {
		pw := MacPasswordState(d.Auth)
		interactive := loginShell(d.Shell)
		keys := d.Home != "" && hasKeys(d.Home)
		include := d.UID == 0 || (d.UID >= 500 && !strings.HasPrefix(d.Name, "_")) || (d.UID > 0 && interactive && (pw == "set" || keys))
		if !include {
			continue
		}
		u := User{Name: d.Name, UID: d.UID, Shell: d.Shell, Password: pw, Sudo: d.UID == 0 || d.GID == 80 || admins[d.Name], HasAuthorizedKeys: keys}
		if t, ok := last[d.Name]; ok {
			u.LastLogin = &t
		}
		inv.Users = append(inv.Users, u)
	}
	return nil
}
