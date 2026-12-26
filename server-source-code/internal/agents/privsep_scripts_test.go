package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const logStubs = "info() { echo \"INFO $*\"; }\nsuccess() { echo \"OK $*\"; }\nwarning() { echo \"WARN $*\"; }\nwarn() { echo \"WARN $*\"; }\nerror() { echo \"ERR $*\"; exit 1; }\n"

func scriptBlock(t *testing.T, script []byte, from, to string) string {
	t.Helper()
	s := string(script)
	start := strings.Index(s, from)
	if start < 0 {
		t.Fatalf("%q not found", from)
	}
	end := strings.Index(s[start:], to)
	if end < 0 {
		t.Fatalf("%q not found after %q", to, from)
	}
	return s[start : start+end]
}

type privsepCase struct {
	name     string
	env      string
	marker   string
	wantCont bool
}

var privsepCases = []privsepCase{
	{"root requested on privsep host", "1", "file", true},
	{"no request on privsep host", "", "file", false},
	{"root requested on root host", "1", "", false},
	{"root requested, marker is a symlink", "1", "symlink", false},
	{"other value on privsep host", "true", "file", false},
}

func setupPrivsepDir(t *testing.T, marker string) string {
	t.Helper()
	dir := t.TempDir()
	for _, f := range []string{"config.yml", "credentials.yml"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	switch marker {
	case "file":
		if err := os.WriteFile(filepath.Join(dir, ".privsep"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	case "symlink":
		target := filepath.Join(t.TempDir(), "privsep")
		if err := os.WriteFile(target, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, ".privsep")); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runPrivsepSnippet(t *testing.T, sh, src, env string) (string, bool) {
	t.Helper()
	cmd := exec.Command(sh, "-c", src+"\necho CONTINUED\n")
	cmd.Env = append(os.Environ(), "PATCHMON_RUN_AS_ROOT="+env)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", sh, err, out)
	}
	return string(out), strings.Contains(string(out), "CONTINUED")
}

func TestRootConversionRequestedMatchesBetweenScripts(t *testing.T) {
	if extractShellFunc(t, PatchmonInstallScript, "root_conversion_requested") != extractShellFunc(t, DirectHostAutoEnrollScript, "root_conversion_requested") {
		t.Error("root_conversion_requested differs between patchmon_install.sh and direct_host_auto_enroll.sh")
	}
}

func TestInstallScriptConvertsWorkingPrivsepHostToRoot(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "root_conversion_requested")
	block := scriptBlock(t, PatchmonInstallScript, "if [ -f /etc/patchmon/config.yml ] && [ -f /etc/patchmon/credentials.yml ]; then", "# Step 2")
	agent := filepath.Join(t.TempDir(), "patchmon-agent")
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells(t) {
		for _, c := range privsepCases {
			t.Run(filepath.Base(sh)+"/"+c.name, func(t *testing.T) {
				dir := setupPrivsepDir(t, c.marker)
				src := strings.NewReplacer("/etc/patchmon", dir, "/usr/local/bin/patchmon-agent", agent).Replace(logStubs + fn + block)
				out, cont := runPrivsepSnippet(t, sh, src, c.env)
				if cont != c.wantCont {
					t.Errorf("continued = %v, want %v\n%s", cont, c.wantCont, out)
				}
				if !c.wantCont && !strings.Contains(out, "skipping installation") {
					t.Errorf("working host was not skipped:\n%s", out)
				}
			})
		}
	}
}

func TestAutoEnrolScriptConvertsWorkingPrivsepHostToRoot(t *testing.T) {
	block := scriptBlock(t, DirectHostAutoEnrollScript, "root_conversion_requested() {", "\necho \"\"\n")
	for _, sh := range shells(t) {
		for _, c := range privsepCases {
			t.Run(filepath.Base(sh)+"/"+c.name, func(t *testing.T) {
				dir := setupPrivsepDir(t, c.marker)
				src := logStubs + "config_check=ping_success\n" + strings.ReplaceAll(block, "/etc/patchmon", dir)
				out, cont := runPrivsepSnippet(t, sh, src, c.env)
				if cont != c.wantCont {
					t.Errorf("continued = %v, want %v\n%s", cont, c.wantCont, out)
				}
				if !c.wantCont && !strings.Contains(out, "nothing to do") {
					t.Errorf("working host was not skipped:\n%s", out)
				}
			})
		}
	}
}

func TestRevertPrivsepStopsHelper(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "revert_privsep")
	stubs := logStubs + "chown() { :; }\nchmod() { :; }\nrm() { :; }\n"
	after := "stop\nreown /etc/patchmon 1\nreown /var/lib/patchmon 2\nreown /var/cache/patchmon 1\n"
	stub := filepath.Join(t.TempDir(), "stub")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho \"${0##*/} $*\" >> \"${0%/*}/calls.log\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "calls.log")
			for _, name := range []string{"systemctl", "rc-service", "rc-update"} {
				if err := os.Link(stub, filepath.Join(bin, name)); err != nil {
					t.Fatal(err)
				}
			}
			initDir := t.TempDir()
			src := stubs + "stop_patchmon_processes() { echo stop >> \"" + log + "\"; }\nreown_root() { echo \"reown $*\" >> \"" + log + "\"; }\n" + "PATH=\"" + bin + ":$PATH\"\n" + strings.ReplaceAll(fn, "/etc/init.d/patchmon-helper", filepath.Join(initDir, "patchmon-helper"))
			calls := func(arg string) string {
				t.Helper()
				_ = os.Remove(log)
				runShell(t, sh, src+"revert_privsep "+arg)
				b, _ := os.ReadFile(log)
				return string(b)
			}

			if got, want := calls("systemd"), "systemctl disable --now patchmon-helper.socket\nsystemctl disable --now patchmon-helper.service\n"+after; got != want {
				t.Errorf("systemd: calls = %q, want %q", got, want)
			}
			if got := calls("openrc"); got != after {
				t.Errorf("openrc without a helper script: calls = %q, want %q", got, after)
			}
			if err := os.WriteFile(filepath.Join(initDir, "patchmon-helper"), nil, 0o755); err != nil {
				t.Fatal(err)
			}
			if got, want := calls("openrc"), "rc-service patchmon-helper stop\nrc-update del patchmon-helper default\n"+after; got != want {
				t.Errorf("openrc: calls = %q, want %q", got, want)
			}
			if got := calls("cron"); got != after {
				t.Errorf("no init system: calls = %q, want %q", got, after)
			}
		})
	}
}

func foreignOwnedFile(t *testing.T) string {
	t.Helper()
	if os.Getuid() == 0 {
		f := filepath.Join(t.TempDir(), "foreign")
		if err := os.WriteFile(f, []byte("foreign\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(f, 65534, 65534); err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, f := range []string{"/etc/passwd", "/private/etc/passwd", "/etc/hosts", "/private/etc/hosts"} {
		if fi, err := os.Lstat(f); err == nil && fi.Mode().IsRegular() {
			return f
		}
	}
	t.Skip("no regular file owned by another user")
	return ""
}

func TestGetMachineIDWithoutFind(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "get_machine_id")
	bin := t.TempDir()
	for _, tool := range []string{"ls", "head", "tr", "cat", "mkdir", "id"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not available", tool)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	foreign := foreignOwnedFile(t)
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			pm := filepath.Join(dir, "etc-patchmon")
			store := filepath.Join(dir, "var", "patchmon", "machine-id")
			random := filepath.Join(dir, "random")
			planted := filepath.Join(dir, "planted")
			if err := os.Mkdir(pm, 0o755); err != nil {
				t.Fatal(err)
			}
			for f, body := range map[string]string{random: "11111111-2222-3333-4444-555555555555\n", planted: "planted\n", filepath.Join(pm, ".privsep"): ""} {
				if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			src := strings.NewReplacer(
				"/etc/patchmon", pm,
				"/etc/machine-id", filepath.Join(dir, "none"),
				"/var/lib/dbus/machine-id", filepath.Join(dir, "none"),
				"/var/lib/patchmon/machine-id", store,
				"/sys/class/dmi/id/product_uuid", filepath.Join(dir, "none"),
				"/proc/sys/kernel/random/uuid", random,
			).Replace(fn)
			src = "PATH=" + bin + "\nif command -v find >/dev/null; then echo FIND_ON_PATH; exit 1; fi\nuname() { echo Linux; }\n" + src + "get_machine_id"
			get := func() string { return strings.TrimSpace(runShell(t, sh, src)) }
			setRandom := func(s string) {
				if err := os.WriteFile(random, []byte(s+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			replace := func(path, target string) {
				t.Helper()
				_ = os.Remove(path)
				if target != "" {
					if err := os.Symlink(target, path); err != nil {
						t.Fatal(err)
					}
				}
			}

			first := get()
			if first != "patchmon-11111111-2222-3333-4444-555555555555" {
				t.Fatalf("first run = %q", first)
			}
			setRandom("66666666-7777-8888-9999-000000000000")
			if again := get(); again != first {
				t.Fatalf("machine ID changed between runs: %q then %q", first, again)
			}

			conv := filepath.Join(pm, "machine-id")
			if err := os.WriteFile(conv, []byte("converted\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := get(); got != "converted" {
				t.Errorf("owned converted machine-id not used: %q", got)
			}
			for name, target := range map[string]string{"symlinked": planted, "foreign-owned": foreign} {
				replace(conv, target)
				if got := get(); got != first {
					t.Errorf("%s converted machine-id: got %q, want the stored %q", name, got, first)
				}
			}
			replace(conv, "")

			for name, target := range map[string]string{"symlinked": planted, "foreign-owned": foreign} {
				replace(store, target)
				got := get()
				if got != "patchmon-66666666-7777-8888-9999-000000000000" {
					t.Errorf("%s store: got %q, want a freshly generated ID", name, got)
				}
				if b, _ := os.ReadFile(planted); string(b) != "planted\n" {
					t.Errorf("%s store: symlink target rewritten to %q", name, b)
				}
			}

			storeDir := filepath.Dir(store)
			elsewhere := t.TempDir()
			if err := os.RemoveAll(storeDir); err != nil {
				t.Fatal(err)
			}
			replace(storeDir, elsewhere)
			_ = get()
			if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
				t.Errorf("machine ID saved through a symlinked store directory: %v", entries)
			}
		})
	}
}

func TestPruneBackupsStaysInsideTheNamedDirectory(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "prune_backups")
	const pattern = "patchmon-agent.log.old.*"
	names := []string{"patchmon-agent.log.old.20260101_000000", "patchmon-agent.log.old.20260102_000000", "patchmon-agent.log.old.20260103_000000", "patchmon-agent.log.old.20260104_000000", "patchmon-agent.log.old.20260105_000000"}
	fill := func(t *testing.T, d string) {
		t.Helper()
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(d, n), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	left := func(t *testing.T, d string) []string {
		t.Helper()
		var out []string
		entries, err := os.ReadDir(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			root := t.TempDir()
			prune := func(d string) { runShell(t, sh, "set -e\n"+fn+"prune_backups \"$1\" '"+pattern+"'\necho done", d) }

			logs := filepath.Join(root, "logs")
			fill(t, logs)
			keep := filepath.Join(root, "keep")
			if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(keep, filepath.Join(logs, "patchmon-agent.log.old.20260199_000000")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(logs, "patchmon-agent.log.old.2026\n0000"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			prune(logs)
			want := []string{"patchmon-agent.log.old.2026\n0000", "patchmon-agent.log.old.20260103_000000", "patchmon-agent.log.old.20260104_000000", "patchmon-agent.log.old.20260105_000000", "patchmon-agent.log.old.20260199_000000"}
			if got := left(t, logs); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("after prune: %q, want %q", got, want)
			}
			if b, _ := os.ReadFile(keep); string(b) != "keep" {
				t.Error("symlink target was touched")
			}

			victim := filepath.Join(root, "victim")
			fill(t, victim)
			linked := filepath.Join(root, "linked-logs")
			if err := os.Symlink(victim, linked); err != nil {
				t.Fatal(err)
			}
			prune(linked)
			if got := left(t, victim); len(got) != len(names) {
				t.Errorf("prune followed a symlinked directory: %q left", got)
			}

			realParent := filepath.Join(root, "real-parent")
			fill(t, filepath.Join(realParent, "logs"))
			if err := os.Symlink(realParent, filepath.Join(root, "linked-parent")); err != nil {
				t.Fatal(err)
			}
			prune(filepath.Join(root, "linked-parent", "logs"))
			if got := left(t, filepath.Join(realParent, "logs")); len(got) != 3 {
				t.Errorf("symlinked parent directory not pruned: %q left", got)
			}

			prune(filepath.Join(root, "missing"))
		})
	}
}

func swapLoop(t *testing.T, path string, regular []byte, target string) func() {
	t.Helper()
	return swapLoopWith(t, path, regular, func(tmp string) error { return os.Symlink(target, tmp) })
}

func swapLoopWith(t *testing.T, path string, regular []byte, plant func(string) error) func() {
	t.Helper()
	stop := make(chan struct{})
	done := make(chan struct{})
	reg, odd := path+".reg", path+".odd"
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				_ = os.WriteFile(reg, regular, 0o600)
				_ = os.Rename(reg, path)
			} else {
				_ = os.Remove(odd)
				_ = plant(odd)
				_ = os.Rename(odd, path)
			}
			time.Sleep(15 * time.Millisecond)
		}
	}()
	return func() { close(stop); <-done }
}

func runShellTimeout(t *testing.T, d time.Duration, sh, src string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, append([]string{"-c", src, "_"}, args...)...)
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("%s: still running after %v\n%s", sh, d, out)
	}
	if err != nil {
		t.Fatalf("%s: %v\n%s", sh, err, out)
	}
	return string(out)
}

func noPrivateDirsLeft(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".identity.") || strings.HasPrefix(e.Name(), ".stub.") || strings.HasPrefix(e.Name(), ".move.") || strings.HasPrefix(e.Name(), ".install.") {
			t.Errorf("private directory left behind: %s", e.Name())
		}
	}
}

func ownedPolicyFuncs(t *testing.T) string {
	t.Helper()
	return extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "root_only_dir") + extractShellFunc(t, PatchmonInstallScript, "owned_policy") +
		extractShellFunc(t, PatchmonInstallScript, "require_owned_policy")
}

func TestTheInstallerRefusesAnUntrustedPolicyBeforeItChangesAnything(t *testing.T) {
	const call = "\n    require_owned_policy\nfi\n"
	script := string(PatchmonInstallScript)
	end := strings.Index(script, call)
	if end < 0 {
		t.Fatal("no check outside the functions")
	}
	start := strings.LastIndex(script[:end], "\nif ")
	block := script[start : end+len(call)]
	for _, change := range []string{"\ninstall_darwin() {", "\n    install_darwin\n", "systemctl stop", "rc-service patchmon-agent stop", "\nharden_agent() {"} {
		if i := strings.Index(script, change); i >= 0 && i < end {
			t.Errorf("%q comes before the check", change)
		}
	}
	fn := ownedPolicyFuncs(t) + extractShellFunc(t, PatchmonInstallScript, "refuse_symlink") + block
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			policy := filepath.Join(dir, "policy.yaml")
			src := logStubs + strings.ReplaceAll(fn, "/etc/patchmon", dir) + "echo goes on"
			run := func(env string) (string, bool) {
				out, err := exec.Command(sh, "-c", env+src).CombinedOutput()
				return string(out), err == nil && strings.Contains(string(out), "goes on")
			}
			if out, on := run("PATCHMON_ALLOW_REBOOT=1\n"); !on {
				t.Errorf("without a file: %s", out)
			}
			if err := os.WriteFile(policy, []byte("mode: full\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, env := range []string{"PATCHMON_ALLOW_REBOOT=0\n", "PATCHMON_ALLOW_DOCKER=1\n", "PATCHMON_RUN_AS_ROOT=1\n"} {
				if err := os.Chmod(policy, 0o644); err != nil {
					t.Fatal(err)
				}
				if out, on := run(env); !on {
					t.Errorf("%s with a trusted file: %s", env, out)
				}
				if err := os.Chmod(policy, 0o664); err != nil {
					t.Fatal(err)
				}
				if out, on := run(env); on || !strings.Contains(out, "is writable by group or others") {
					t.Errorf("%s with a file the group can write to: %s", env, out)
				}
			}
			if out, on := run(""); !on {
				t.Errorf("an install that leaves the file alone: %s", out)
			}
		})
	}
}

func TestASecondLinkToThePolicyOnlyCountsWhereOthersCanAddFiles(t *testing.T) {
	me := strconv.Itoa(os.Getuid())
	src := `id() { echo 0; }
ls() { command ls "$@" | sed "s/ ` + me + ` / 0 /"; }
` + ownedPolicyFuncs(t) + `if owned_policy "$1"; then echo yes; else echo no; fi`
	closed := func(dir string) bool {
		for p := dir; p != "/"; p = filepath.Dir(p) {
			if fi, err := os.Stat(p); err != nil || fi.Mode().Perm()&0o022 != 0 {
				return false
			}
		}
		return true
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !closed(base) { // /tmp is open to everybody on Linux
		home, _ := os.UserHomeDir()
		if base, err = os.MkdirTemp(home, ".patchmon-test-"); err != nil || !closed(base) {
			t.Skipf("no folder only this user can write to: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(base) })
	}
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			above, err := os.MkdirTemp(base, "etc-")
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(above, "patchmon")
			policy := filepath.Join(dir, "policy.yaml")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(policy, []byte("mode: full\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			check := func(when, path, want string) {
				t.Helper()
				if got := strings.TrimSpace(runShell(t, sh, src, path)); got != want {
					t.Errorf("%s: %q, want %q", when, got, want)
				}
			}
			check("one link", policy, "yes")
			for mode, want := range map[os.FileMode]string{0o666: "no", 0o664: "no", 0o646: "no", 0o600: "yes", 0o755: "yes"} {
				if err := os.Chmod(policy, mode); err != nil {
					t.Fatal(err)
				}
				check("mode "+mode.String(), policy, want)
			}
			if err := os.Chmod(policy, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(policy, filepath.Join(above, "elsewhere")); err != nil {
				t.Fatal(err)
			}
			check("a second link, folders only root writes to", policy, "yes")
			if err := os.Symlink("policy.yaml", filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}
			check("a symlink", filepath.Join(dir, "link"), "no")
			for _, open := range []string{dir, above} {
				if err := os.Chmod(open, 0o777); err != nil {
					t.Fatal(err)
				}
				check("a second link, others write to "+filepath.Base(open), policy, "no")
				if err := os.Chmod(open, 0o755); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestOwnedEntry(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			check := func(kind, path string) bool {
				t.Helper()
				return strings.TrimSpace(runShell(t, sh, fn+`if owned_entry "$1" "$2"; then echo yes; else echo no; fi`, kind, path)) == "yes"
			}
			file := filepath.Join(dir, "f")
			if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if !check("-", file) {
				t.Error("plain owned file rejected")
			}
			if err := os.Link(file, filepath.Join(dir, "f2")); err != nil {
				t.Fatal(err)
			}
			if check("-", file) {
				t.Error("file with two links accepted")
			}
			if err := os.Symlink(file, filepath.Join(dir, "l")); err != nil {
				t.Fatal(err)
			}
			if check("-", filepath.Join(dir, "l")) || check("d", filepath.Join(dir, "l")) {
				t.Error("symlink accepted")
			}
			for _, c := range []struct {
				mode  os.FileMode
				d, dt bool
			}{
				{0o700, true, true},
				{0o755, true, true},
				{0o770, false, false},
				{0o707, false, false},
				{0o770 | os.ModeSticky, false, true},
			} {
				sub := filepath.Join(dir, "d")
				_ = os.Remove(sub)
				if err := os.Mkdir(sub, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(sub, c.mode); err != nil {
					t.Fatal(err)
				}
				if got := check("d", sub); got != c.d {
					t.Errorf("d %v: got %v, want %v", c.mode, got, c.d)
				}
				if got := check("dt", sub); got != c.dt {
					t.Errorf("dt %v: got %v, want %v", c.mode, got, c.dt)
				}
				if check("-", sub) {
					t.Errorf("directory %v accepted as a file", c.mode)
				}
			}
		})
	}
}

func machineIDScript(t *testing.T, dir string) (src, pm, store string) {
	t.Helper()
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "get_machine_id")
	pm = filepath.Join(dir, "etc-patchmon")
	store = filepath.Join(dir, "var", "patchmon", "machine-id")
	if err := os.MkdirAll(pm, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "random"), []byte("11111111-2222-3333-4444-555555555555\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src = strings.NewReplacer(
		"/etc/patchmon", pm,
		"/etc/machine-id", filepath.Join(dir, "none"),
		"/var/lib/dbus/machine-id", filepath.Join(dir, "none"),
		"/var/lib/patchmon/machine-id", store,
		"/sys/class/dmi/id/product_uuid", filepath.Join(dir, "none"),
		"/proc/sys/kernel/random/uuid", filepath.Join(dir, "random"),
	).Replace(fn)
	return "uname() { echo Linux; }\n" + src + "get_machine_id", pm, store
}

func TestGetMachineIDIgnoresAWritableStoreDirectory(t *testing.T) {
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			src, pm, store := machineIDScript(t, dir)
			get := func() string { return strings.TrimSpace(runShell(t, sh, src)) }
			storeDir := filepath.Dir(store)
			if err := os.MkdirAll(storeDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(store, []byte("planted\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(storeDir, 0o777); err != nil {
				t.Fatal(err)
			}
			if got := get(); got != "patchmon-11111111-2222-3333-4444-555555555555" {
				t.Errorf("writable store directory: got %q, want a generated ID", got)
			}
			if b, _ := os.ReadFile(store); string(b) != "planted\n" {
				t.Errorf("store rewritten through a writable directory: %q", b)
			}
			if err := os.WriteFile(filepath.Join(pm, "machine-id"), []byte("converted\n"), 0o640); err != nil {
				t.Fatal(err)
			}
			if got := get(); got != "converted" {
				t.Errorf("writable store directory with a converted ID: got %q", got)
			}
			if err := os.Chmod(pm, 0o777); err != nil {
				t.Fatal(err)
			}
			if got := get(); got == "converted" {
				t.Error("converted ID read from a writable, non-sticky directory")
			}
			if err := os.Chmod(pm, 0o777|os.ModeSticky); err != nil {
				t.Fatal(err)
			}
			if got := get(); got != "converted" {
				t.Errorf("sticky directory: got %q, want the converted ID", got)
			}
		})
	}
}

func TestGetMachineIDStoreSwapRace(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("SECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			src, _, store := machineIDScript(t, dir)
			if err := os.MkdirAll(filepath.Dir(store), 0o777); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Dir(store), 0o777); err != nil {
				t.Fatal(err)
			}
			stop := swapLoop(t, store, []byte("patchmon-stored\n"), secret)
			defer stop()
			for i := 0; i < 100; i++ {
				if got := runShell(t, sh, src); strings.Contains(got, "SECRET") {
					t.Fatalf("run %d read the swapped-in target: %q", i, got)
				}
			}
		})
	}
}

func identityScripts(t *testing.T) map[string]string {
	t.Helper()
	direct := extractShellFunc(t, DirectHostAutoEnrollScript, "patchmon_identity")
	out := map[string]string{"direct": direct}
	if bash, err := exec.LookPath("bash"); err == nil {
		declared, err := exec.Command(bash, "-c", extractShellFunc(t, ProxmoxAutoEnrollScript, "patchmon_identity")+"declare -f patchmon_identity").Output()
		if err != nil {
			t.Fatal(err)
		}
		out["declared"] = string(declared) + "\n"
	}
	return out
}

func TestPatchmonIdentityRefusesRedirectedFiles(t *testing.T) {
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "secret.yml")
	if err := os.WriteFile(secret, []byte("api_id: patchmon_secret\napi_key: secretkey\npatchmon_server: https://pm\nhost_id: secret-host\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const ok = "api_id=patchmon_ok\napi_key=okkey\nhost_id=ok-host\nserver=https://pm\n"
	const none = "api_id=\napi_key=\nhost_id=\nserver=\n"
	for _, sh := range shells(t) {
		for form, fn := range identityScripts(t) {
			for _, c := range []struct {
				mode os.FileMode
				safe bool
			}{{0o700, true}, {0o755, true}, {0o777 | os.ModeSticky, true}, {0o777, false}, {0o770, false}} {
				t.Run(filepath.Base(sh)+"/"+form+"/"+c.mode.String(), func(t *testing.T) {
					dir := t.TempDir()
					if err := os.Chmod(dir, c.mode); err != nil {
						t.Fatal(err)
					}
					get := func() string { return runShellTimeout(t, 20*time.Second, sh, fn+`patchmon_identity "$1"`, dir) }
					cred, cfg := filepath.Join(dir, "credentials.yml"), filepath.Join(dir, "config.yml")
					write := func(p, body string) {
						t.Helper()
						_ = os.Remove(p)
						if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					write(cred, "api_id: patchmon_ok\napi_key: okkey\n")
					write(cfg, "patchmon_server: https://pm\nhost_id: ok-host\n")
					want := ok
					if !c.safe {
						want = none
					}
					if got := get(); got != want {
						t.Fatalf("plain files: got %q, want %q", got, want)
					}
					noPrivateDirsLeft(t, dir)

					for _, p := range []string{cred, cfg} {
						_ = os.Remove(p)
						if err := os.Symlink(secret, p); err != nil {
							t.Fatal(err)
						}
					}
					if got := get(); got != none {
						t.Errorf("symlinked files: got %q", got)
					}

					for _, p := range []string{cred, cfg} {
						_ = os.Remove(p)
						if err := os.Link(secret, p); err != nil {
							t.Fatal(err)
						}
					}
					if got := get(); got != none {
						t.Errorf("hard-linked files: got %q", got)
					}

					for _, p := range []string{cred, cfg} {
						_ = os.Remove(p)
						if err := syscall.Mkfifo(p, 0o600); err != nil {
							t.Fatal(err)
						}
					}
					if got := get(); got != none {
						t.Errorf("FIFOs: got %q", got)
					}
					_ = os.Remove(cred)
					_ = os.Remove(cfg)

					write(filepath.Join(dir, "credentials.yml.backup.9 secret.yml"), "x")
					write(filepath.Join(dir, "config.yml.backup.9 secret.yml"), "x")
					cmd := exec.Command(sh, "-c", fn+`patchmon_identity "$1"`, "_", dir)
					cmd.Dir = secretDir
					if out, err := cmd.CombinedOutput(); err != nil || string(out) != none {
						t.Errorf("backup names carrying a second path: got %q, %v", out, err)
					}
					write(filepath.Join(dir, "credentials.yml.backup.9\n- 1 0"), "api_id: patchmon_newline\napi_key: nlkey\n")
					write(filepath.Join(dir, "credentials.yml.backup.20260101_0000x"), "api_id: patchmon_badname\napi_key: bnkey\n")
					if got := get(); got != none {
						t.Errorf("backup names outside the timestamp charset: got %q", got)
					}
					noPrivateDirsLeft(t, dir)
				})
			}
		}
	}
}

func TestPatchmonIdentitySwapRace(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.yml")
	if err := os.WriteFile(secret, []byte("api_id: patchmon_secret\napi_key: secretkey\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	planters := map[string]func(string) error{
		"symlink": func(p string) error { return os.Symlink(secret, p) },
		"fifo":    func(p string) error { return syscall.Mkfifo(p, 0o600) },
	}
	for _, sh := range shells(t) {
		for form, fn := range identityScripts(t) {
			for name, plant := range planters {
				t.Run(filepath.Base(sh)+"/"+form+"/"+name, func(t *testing.T) {
					t.Parallel()
					dir := t.TempDir()
					if err := os.Chmod(dir, 0o777|os.ModeSticky); err != nil {
						t.Fatal(err)
					}
					stop := sync.OnceFunc(swapLoopWith(t, filepath.Join(dir, "credentials.yml"), []byte("api_id: patchmon_ok\napi_key: okkey\n"), plant))
					defer stop()
					read := 0
					for i := 0; i < 60; i++ {
						got := runShellTimeout(t, 20*time.Second, sh, fn+`patchmon_identity "$1"`, dir)
						if strings.Contains(got, "secret") {
							stop()
							t.Fatalf("run %d read the swapped-in target: %q", i, got)
						}
						if strings.Contains(got, "patchmon_ok") {
							read++
						}
					}
					stop()
					noPrivateDirsLeft(t, dir)
					t.Logf("%d/60 runs read the regular file", read)
				})
			}
		}
	}
}

func posixShells(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, sh := range shells(t) {
		out[filepath.Base(sh)] = []string{sh, "-e"}
	}
	if bash, err := exec.LookPath("bash"); err == nil {
		out["bash-posix"] = []string{bash, "--posix", "-e"}
	}
	return out
}

func TestIdentityHelpersSurviveSetE(t *testing.T) {
	fns := extractShellFunc(t, DirectHostAutoEnrollScript, "patchmon_identity") +
		extractShellFunc(t, DirectHostAutoEnrollScript, "owned_entry") +
		extractShellFunc(t, DirectHostAutoEnrollScript, "get_machine_id") +
		extractShellFunc(t, DirectHostAutoEnrollScript, "write_stub_config")
	for name, argv := range posixShells(t) {
		for form, pi := range identityScripts(t) {
			t.Run(name+"/"+form, func(t *testing.T) {
				dir := t.TempDir()
				missing := filepath.Join(dir, "missing")
				src := strings.NewReplacer(
					"/etc/patchmon", missing,
					"/etc/machine-id", filepath.Join(dir, "none"),
					"/var/lib/dbus/machine-id", filepath.Join(dir, "none"),
					"/var/lib/patchmon/machine-id", filepath.Join(dir, "var", "machine-id"),
				).Replace(fns) + pi + `
identity=$(patchmon_identity "$1")
mid=$(get_machine_id)
write_stub_config "$1/stubdir" https://pm abc-1
echo "REACHED [$identity]"
`
				out, err := exec.Command(argv[0], append(argv[1:], "-c", src, "_", missing)...).CombinedOutput()
				if err != nil || !strings.Contains(string(out), "REACHED [api_id=\napi_key=\nhost_id=\nserver=]") {
					t.Fatalf("%v: %v\n%s", argv, err, out)
				}
			})
		}
	}
}

func TestAutoEnrolScriptReachesEnrolmentOnAFreshHost(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\nexit 7\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, argv := range posixShells(t) {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			src := strings.NewReplacer(
				"/etc/patchmon", filepath.Join(dir, "etc-patchmon"),
				"/var/lib/patchmon", filepath.Join(dir, "var-patchmon"),
				"/etc/machine-id", filepath.Join(dir, "none"),
				"/var/lib/dbus/machine-id", filepath.Join(dir, "none"),
				`if [ "$(id -u)" -ne 0 ]; then`, `if false; then`,
			).Replace(string(DirectHostAutoEnrollScript))
			cmd := exec.Command(argv[0], append(argv[1:], "-c", src)...)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "AUTO_ENROLLMENT_KEY=k", "AUTO_ENROLLMENT_SECRET=s", "PATCHMON_URL=https://pm.invalid")
			out, _ := cmd.CombinedOutput()
			if !strings.Contains(string(out), "Enrolling") {
				t.Fatalf("fresh host never reached enrolment:\n%s", out)
			}
		})
	}
}

func TestWriteStubConfigNeverWritesThroughALink(t *testing.T) {
	fn := extractShellFunc(t, DirectHostAutoEnrollScript, "write_stub_config")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			victim := filepath.Join(t.TempDir(), "nologin")
			if err := os.Symlink(victim, filepath.Join(dir, "config.yml")); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, fn+`write_stub_config "$1" https://pm abc-1`, dir)
			if _, err := os.Lstat(victim); err == nil {
				t.Error("stub written through a dangling symlink")
			}
			_ = os.Remove(filepath.Join(dir, "config.yml"))
			runShell(t, sh, fn+`write_stub_config "$1" https://pm abc-1`, dir)
			fi, err := os.Lstat(filepath.Join(dir, "config.yml"))
			if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
				t.Errorf("stub config: %v %v", fi, err)
			}
			noPrivateDirsLeft(t, dir)
		})
	}
}

func TestMoveAsideNeverMovesIntoAPlantedDirectory(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "move_aside")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			elsewhere := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("cfg"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, filepath.Join(dir, "config.yml.backup.1")); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, fn+`move_aside "$1/config.yml" config.yml.backup.1`, dir)
			if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
				t.Errorf("moved into a planted directory: %v", entries)
			}
			if b, err := os.ReadFile(filepath.Join(dir, "config.yml.backup.1")); err != nil || string(b) != "cfg" {
				t.Errorf("backup = %q, %v", b, err)
			}
			if err := os.Mkdir(filepath.Join(dir, "real-dir.yml"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "c2"), []byte("c2"), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(sh, "-c", fn+`move_aside "$1/c2" real-dir.yml`, "_", dir).CombinedOutput(); err == nil {
				t.Errorf("move onto a directory succeeded: %s", out)
			}
			if entries, _ := os.ReadDir(filepath.Join(dir, "real-dir.yml")); len(entries) != 0 {
				t.Errorf("moved into a real directory: %v", entries)
			}
			if b, err := os.ReadFile(filepath.Join(dir, "c2")); err != nil || string(b) != "c2" {
				t.Errorf("original not put back after a failed move: %q, %v", b, err)
			}
			noPrivateDirsLeft(t, dir)
		})
	}
}

func TestInstallFileReplacesThroughThePrivateDirectory(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "refuse_symlink") + extractShellFunc(t, PatchmonInstallScript, "install_file")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			src := logStubs + "chown() { :; }\n" + strings.ReplaceAll(fn, "/etc/patchmon", dir)
			runShell(t, sh, src+`printf 'a: 1\n' | install_file "$1/config.yml" 600`, dir)
			b, err := os.ReadFile(filepath.Join(dir, "config.yml"))
			if err != nil || string(b) != "a: 1\n" {
				t.Fatalf("config.yml = %q, %v", b, err)
			}
			runShell(t, sh, src+`printf 'a: 2\n' | install_file "$1/config.yml" 600`, dir)
			if b, _ := os.ReadFile(filepath.Join(dir, "config.yml")); string(b) != "a: 2\n" {
				t.Errorf("replacement = %q", b)
			}
			noPrivateDirsLeft(t, dir)
			elsewhere := t.TempDir()
			_ = os.Remove(filepath.Join(dir, "config.yml"))
			if err := os.Symlink(elsewhere, filepath.Join(dir, "config.yml")); err != nil {
				t.Fatal(err)
			}
			if out := runShell(t, sh, src+`printf 'a: 3\n' | install_file "$1/config.yml" 600; echo after`, dir); !strings.Contains(out, "ERR") {
				t.Errorf("symlink not refused: %s", out)
			}
			if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
				t.Errorf("written into the symlink target: %v", entries)
			}
		})
	}
}

func TestSetAsideIdentityRefusesAnExistingDirectory(t *testing.T) {
	fn := extractShellFunc(t, DirectHostAutoEnrollScript, "set_aside_identity")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			elsewhere := t.TempDir()
			if err := os.Symlink(elsewhere, filepath.Join(dir, "pre-force-new-20260101_000000")); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command(sh, "-c", "date() { echo 20260101_000000; }\n"+fn+`set_aside_identity "$1"`, "_", dir).CombinedOutput()
			if err == nil {
				t.Errorf("set_aside_identity reused an existing entry: %s", out)
			}
			if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
				t.Errorf("files moved into a planted directory: %v", entries)
			}
			if _, err := os.Stat(filepath.Join(dir, "config.yml")); err != nil {
				t.Errorf("config.yml moved: %v", err)
			}
		})
	}
}

func TestPruneBackupsKeepsThreePerOwner(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to create files owned by another user")
	}
	fn := extractShellFunc(t, PatchmonInstallScript, "prune_backups")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			mk := func(name string, uid int) {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chown(p, uid, uid); err != nil {
					t.Fatal(err)
				}
			}
			mk("config.yml.backup.20260101_000000", 0)
			mk("config.yml.backup.20260102_000000", 0)
			for _, n := range []string{"99990101", "99990102", "99990103", "99990104"} {
				mk("config.yml.backup."+n+"_000000", 999)
			}
			runShell(t, sh, fn+`prune_backups "$1" 'config.yml.backup.*'`, dir)
			for _, n := range []string{"20260101", "20260102", "99990102", "99990103", "99990104"} {
				if _, err := os.Lstat(filepath.Join(dir, "config.yml.backup."+n+"_000000")); err != nil {
					t.Errorf("%s removed: %v", n, err)
				}
			}
			if _, err := os.Lstat(filepath.Join(dir, "config.yml.backup.99990101_000000")); err == nil {
				t.Error("oldest planted backup kept")
			}
		})
	}
}

func stubBin(t *testing.T, scripts map[string]string) string {
	t.Helper()
	bin := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

func TestPatchmonIdentityFallsBackOnlyWhereNoOneElseCanWrite(t *testing.T) {
	realLn, err := exec.LookPath("ln")
	if err != nil {
		t.Skip("no ln")
	}
	const ok = "api_id=patchmon_ok\napi_key=okkey\nhost_id=ok-host\nserver=https://pm\n"
	const none = "api_id=\napi_key=\nhost_id=\nserver=\n"
	failures := map[string]string{
		"ln fails":     stubBin(t, map[string]string{"ln": "exit 1"}),
		"mktemp fails": stubBin(t, map[string]string{"mktemp": "exit 1"}),
	}
	following := stubBin(t, map[string]string{"ln": `[ "$1" = -P ] && exit 1; exec ` + realLn + ` "$@"`})
	for _, sh := range shells(t) {
		for form, fn := range identityScripts(t) {
			t.Run(filepath.Base(sh)+"/"+form, func(t *testing.T) {
				for name, bin := range failures {
					for _, c := range []struct {
						mode os.FileMode
						want string
					}{{0o700, ok}, {0o755, ok}, {0o777 | os.ModeSticky, none}, {0o770 | os.ModeSticky, none}} {
						dir := t.TempDir()
						if err := os.WriteFile(filepath.Join(dir, "credentials.yml"), []byte("api_id: patchmon_ok\napi_key: okkey\n"), 0o600); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("patchmon_server: https://pm\nhost_id: ok-host\n"), 0o600); err != nil {
							t.Fatal(err)
						}
						if err := os.Chmod(dir, c.mode); err != nil {
							t.Fatal(err)
						}
						src := "PATH=" + bin + ":$PATH\n" + fn + `patchmon_identity "$1"`
						if got := runShellTimeout(t, 20*time.Second, sh, src, dir); got != c.want {
							t.Errorf("%s, %v: got %q, want %q", name, c.mode, got, c.want)
						}
						noPrivateDirsLeft(t, dir)
						if c.want == ok {
							_ = os.Remove(filepath.Join(dir, "credentials.yml"))
							if err := os.Symlink(filepath.Join(dir, "config.yml"), filepath.Join(dir, "credentials.yml")); err != nil {
								t.Fatal(err)
							}
							if got := runShellTimeout(t, 20*time.Second, sh, src, dir); strings.Contains(got, "api_id=patchmon") {
								t.Errorf("%s, %v: fallback read through a symlink: %q", name, c.mode, got)
							}
						}
					}
				}
				for osName, want := range map[string]string{"Linux": ok, "FreeBSD": none, "Darwin": none} {
					dir := t.TempDir()
					if err := os.WriteFile(filepath.Join(dir, "credentials.yml"), []byte("api_id: patchmon_ok\napi_key: okkey\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("patchmon_server: https://pm\nhost_id: ok-host\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(dir, 0o777|os.ModeSticky); err != nil {
						t.Fatal(err)
					}
					src := "PATH=" + following + ":$PATH\nuname() { echo " + osName + "; }\n" + fn + `patchmon_identity "$1"`
					if got := runShellTimeout(t, 20*time.Second, sh, src, dir); got != want {
						t.Errorf("ln without -P on %s: got %q, want %q", osName, got, want)
					}
				}
			})
		}
	}
}

func TestPatchmonIdentitySweepsAndCleansUpPrivateDirectories(t *testing.T) {
	bin := stubBin(t, map[string]string{"dd": "sleep 30"})
	for _, sh := range shells(t) {
		for form, fn := range identityScripts(t) {
			t.Run(filepath.Base(sh)+"/"+form, func(t *testing.T) {
				dir := t.TempDir()
				cred := filepath.Join(dir, "credentials.yml")
				if err := os.WriteFile(cred, []byte("api_id: patchmon_ok\napi_key: okkey\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				for _, d := range []string{".identity.stale1", ".stub.stale2"} {
					if err := os.Mkdir(filepath.Join(dir, d), 0o700); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Link(cred, filepath.Join(dir, ".identity.stale1", "f")); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(dir, ".identity.open"), 0o755); err != nil {
					t.Fatal(err)
				}
				if got := runShell(t, sh, fn+`patchmon_identity "$1"`, dir); !strings.Contains(got, "patchmon_ok") {
					t.Fatalf("stale hard link blocked the read: %q", got)
				}
				for _, d := range []string{".identity.stale1", ".stub.stale2"} {
					if _, err := os.Lstat(filepath.Join(dir, d)); err == nil {
						t.Errorf("%s not swept", d)
					}
				}
				if _, err := os.Lstat(filepath.Join(dir, ".identity.open")); err != nil {
					t.Error("a directory that is not 0700 was swept")
				}
				_ = os.Remove(filepath.Join(dir, ".identity.open"))

				cmd := exec.Command(sh, "-c", "PATH="+bin+":$PATH\n"+fn+`patchmon_identity "$1"`, "_", dir)
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					entries, _ := os.ReadDir(dir)
					found := false
					for _, e := range entries {
						if strings.HasPrefix(e.Name(), ".identity.") {
							found = true
						}
					}
					if found || time.Now().After(deadline) {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
				time.Sleep(200 * time.Millisecond)
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
				_ = cmd.Wait()
				for deadline = time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
					if left, _ := filepath.Glob(filepath.Join(dir, ".identity.*")); len(left) == 0 {
						break
					}
				}
				noPrivateDirsLeft(t, dir)
			})
		}
	}
}

func TestSweepPrivateDirs(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "sweep_private_dirs")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			for name, mode := range map[string]os.FileMode{".move.a": 0o700, ".install.b": 0o700, ".policy.c": 0o700, ".identity.d": 0o700, ".stub.e": 0o700, ".move.open": 0o755, "keep": 0o700} {
				if err := os.Mkdir(filepath.Join(dir, name), mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Join(dir, name), mode); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, ".install.file"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), filepath.Join(dir, ".move.link")); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, fn+`sweep_private_dirs "$1"`, dir)
			var left []string
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				left = append(left, e.Name())
			}
			if got := strings.Join(left, " "); got != ".install.file .move.link .move.open keep" {
				t.Errorf("left %q", got)
			}
		})
	}
}

func TestWriteRunAsRootPolicy(t *testing.T) {
	fn := ownedPolicyFuncs(t) + extractShellFunc(t, PatchmonInstallScript, "refuse_symlink") + extractShellFunc(t, PatchmonInstallScript, "write_run_as_root_policy")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			src := logStubs + "chown() { :; }\n" + strings.ReplaceAll(fn, "/etc/patchmon", dir) + "write_run_as_root_policy"
			policy := filepath.Join(dir, "policy.yaml")
			if err := os.WriteFile(policy, []byte("mode: full\nrun_as_root: false\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, src)
			if b, _ := os.ReadFile(policy); string(b) != "mode: full\nrun_as_root: true\n" {
				t.Errorf("updated policy = %q", b)
			}
			secret := filepath.Join(t.TempDir(), "secret")
			if err := os.WriteFile(secret, []byte("SECRET\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(policy)
			if err := os.Link(secret, policy); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(sh, "-c", src+"; echo after").CombinedOutput(); err == nil || !strings.Contains(string(out), "ERR") || strings.Contains(string(out), "after") {
				t.Errorf("hard-linked policy was not refused: %v %s", err, out)
			}
			if fi, err := os.Lstat(policy); err != nil || fi.Sys().(*syscall.Stat_t).Nlink != 2 {
				t.Errorf("hard-linked policy replaced: %v %v", fi, err)
			}
			if b, _ := os.ReadFile(secret); string(b) != "SECRET\n" {
				t.Errorf("hard-link target changed: %q", b)
			}
			noPrivateDirsLeft(t, dir)
			for _, n := range []string{".policy."} {
				entries, _ := os.ReadDir(dir)
				for _, e := range entries {
					if strings.HasPrefix(e.Name(), n) {
						t.Errorf("left %s", e.Name())
					}
				}
			}
		})
	}
}

func TestPrivateDirectoryCleanupNeverRecurses(t *testing.T) {
	install := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "sweep_private_dirs")
	for _, sh := range shells(t) {
		for form, pi := range identityScripts(t) {
			t.Run(filepath.Base(sh)+"/"+form, func(t *testing.T) {
				dir := t.TempDir()
				victim := t.TempDir()
				if err := os.WriteFile(filepath.Join(victim, "target"), []byte("keep"), 0o600); err != nil {
					t.Fatal(err)
				}
				mk := func(rel string) string {
					t.Helper()
					p := filepath.Join(dir, rel)
					if err := os.MkdirAll(p, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(p, 0o700); err != nil {
						t.Fatal(err)
					}
					return p
				}
				for _, d := range []string{".move.x.a/config.yml", ".identity.x.b/sub", ".stub.x.c/sub", ".install.x.d/sub"} {
					if err := os.Symlink(victim, filepath.Join(mk(d), "link")); err != nil {
						t.Fatal(err)
					}
				}
				orig := filepath.Join(mk(".move.x.e"), "config.yml.backup.1")
				if err := os.WriteFile(orig, []byte("original"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(mk(".identity.x.f"), "f"), []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				live := mk(".move." + strconv.Itoa(os.Getpid()) + ".g")

				out := runShell(t, sh, logStubs+install+`sweep_private_dirs "$1"`, dir)
				runShell(t, sh, pi+`patchmon_identity "$1" >/dev/null`, dir)

				if b, err := os.ReadFile(filepath.Join(victim, "target")); err != nil || string(b) != "keep" {
					t.Fatalf("victim touched: %q %v", b, err)
				}
				for _, d := range []string{".move.x.a", ".identity.x.b", ".stub.x.c", ".install.x.d"} {
					if _, err := os.Lstat(filepath.Join(dir, d)); err != nil {
						t.Errorf("%s holding a directory was removed", d)
					}
				}
				if b, err := os.ReadFile(orig); err != nil || string(b) != "original" {
					t.Errorf("moved-aside original removed: %v", err)
				}
				if _, err := os.Lstat(filepath.Join(dir, ".identity.x.f")); err == nil {
					t.Error("stale .identity holding only its link was not swept")
				}
				if _, err := os.Lstat(live); err != nil {
					t.Error("private directory of a running process was swept")
				}
				if !strings.Contains(out, "WARN Left") {
					t.Errorf("no warning for a directory left in place: %s", out)
				}
			})
		}
	}
}

func TestMoveAsideOnlyMovesARegularFile(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "move_aside")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			for name, plant := range map[string]func(string) error{
				"directory": func(p string) error { return os.Mkdir(p, 0o700) },
				"symlink":   func(p string) error { return os.Symlink("/etc/hosts", p) },
				"fifo":      func(p string) error { return syscall.Mkfifo(p, 0o600) },
				"hard link": func(p string) error {
					if err := os.WriteFile(p+".other", []byte("x"), 0o600); err != nil {
						return err
					}
					return os.Link(p+".other", p)
				},
			} {
				dir := t.TempDir()
				src := filepath.Join(dir, "config.yml")
				if err := plant(src); err != nil {
					t.Fatal(err)
				}
				before, _ := os.Lstat(src)
				if out, err := exec.Command(sh, "-c", fn+`move_aside "$1/config.yml" config.yml.backup.1`, "_", dir).CombinedOutput(); err == nil {
					t.Errorf("%s: move_aside succeeded: %s", name, out)
				}
				after, err := os.Lstat(src)
				if err != nil || after.Mode().Type() != before.Mode().Type() {
					t.Errorf("%s: not put back: %v", name, err)
				}
				if _, err := os.Lstat(filepath.Join(dir, "config.yml.backup.1")); err == nil {
					t.Errorf("%s: backup created", name)
				}
				noPrivateDirsLeft(t, dir)
			}
		})
	}
}

func TestSweepsTreatReusedOrOldPIDsAsStale(t *testing.T) {
	install := logStubs + extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "sweep_private_dirs")
	for _, sh := range shells(t) {
		for form, pi := range identityScripts(t) {
			t.Run(filepath.Base(sh)+"/"+form, func(t *testing.T) {
				sweeps := map[string]string{
					"installer": install + `sweep_private_dirs "$1"`,
					"identity":  pi + `patchmon_identity "$1" >/dev/null`,
				}
				for name, sweep := range sweeps {
					dir := t.TempDir()
					cred := filepath.Join(dir, "credentials.yml")
					if err := os.WriteFile(cred, []byte("api_id: patchmon_ok\napi_key: okkey\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					before := exec.Command("sleep", "60")
					if err := before.Start(); err != nil {
						t.Fatal(err)
					}
					defer func() { _ = before.Process.Kill(); _ = before.Wait() }()
					mk := func(pid int, age time.Duration) string {
						t.Helper()
						p := filepath.Join(dir, ".identity."+strconv.Itoa(pid)+"."+strconv.Itoa(int(age.Seconds())))
						if err := os.Mkdir(p, 0o700); err != nil {
							t.Fatal(err)
						}
						if err := os.Link(cred, filepath.Join(p, "f")); err != nil {
							t.Fatal(err)
						}
						ts := time.Now().Add(-age)
						if err := os.Chtimes(p, ts, ts); err != nil {
							t.Fatal(err)
						}
						return p
					}
					fresh := mk(before.Process.Pid, 0)
					old := mk(before.Process.Pid, 10*time.Minute)
					var reused string
					if runtime.GOOS == "linux" {
						reused = mk(os.Getpid(), 0)
						ts := time.Now().Add(-time.Hour * 24 * 365)
						_ = os.Chtimes(reused, ts, ts)
					}
					src := `mkdir -m 700 "$1/.identity.$$.self" && ln "$1/credentials.yml" "$1/.identity.$$.self/f" && ` + sweep
					out, err := exec.Command(sh, "-c", src, "_", dir).CombinedOutput()
					if err != nil {
						t.Fatalf("%s: %v\n%s", name, err, out)
					}
					if _, err := os.Lstat(old); err == nil {
						t.Errorf("%s: a ten-minute-old directory of a live PID was kept", name)
					}
					if _, err := os.Lstat(fresh); err != nil {
						t.Errorf("%s: a fresh directory of a live PID was swept", name)
					}
					if !strings.Contains(string(out), "Skipped "+fresh) {
						t.Errorf("%s: no warning naming the skipped directory: %s", name, out)
					}
					entries, _ := os.ReadDir(dir)
					for _, e := range entries {
						if strings.HasSuffix(e.Name(), ".self") {
							t.Errorf("%s: a directory carrying this run's own PID was kept", name)
						}
					}
					if reused != "" {
						if _, err := os.Lstat(reused); err == nil {
							t.Errorf("%s: a directory older than its PID's process was kept", name)
						}
					}
				}
			})
		}
	}
}

func TestReownRootOnlyKeepsSinglyLinkedFilesAndDirectories(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to change owners")
	}
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "fresh_root_copy") + extractShellFunc(t, PatchmonInstallScript, "reown_root")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			elsewhere := t.TempDir()
			foreign := filepath.Join(elsewhere, "alice")
			mkf := func(p string, uid int, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(p, []byte("x"), mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(p, mode); err != nil {
					t.Fatal(err)
				}
				if err := os.Lchown(p, uid, uid); err != nil {
					t.Fatal(err)
				}
			}
			mkf(foreign, 998, 0o600)
			mkf(filepath.Join(dir, "config.yml"), 999, 0o666)
			mkf(filepath.Join(dir, "state"), 999, 0o666)
			if err := os.Link(foreign, filepath.Join(dir, "planted")); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o666); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(filepath.Join(dir, "logs"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("/etc/profile.d/zz-planted.sh", filepath.Join(dir, "logs", "patchmon-agent.log")); err != nil {
				t.Fatal(err)
			}
			mkf(filepath.Join(dir, "logs", "old.log"), 999, 0o644)
			if err := os.MkdirAll(filepath.Join(dir, "logs", "deep"), 0o750); err != nil {
				t.Fatal(err)
			}
			mkf(filepath.Join(dir, "logs", "deep", "x"), 999, 0o600)
			for _, p := range []string{dir, filepath.Join(dir, "logs"), filepath.Join(dir, "logs", "deep")} {
				if err := os.Chown(p, 999, 999); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(dir, 0o1770|os.ModeSticky); err != nil {
				t.Fatal(err)
			}
			mkf(filepath.Join(dir, "known_hosts"), 999, 0o600)
			mkf(filepath.Join(dir, "tool"), 999, 0o755)
			inodes := map[string]os.FileInfo{}
			for _, n := range []string{"config.yml", "known_hosts", "state", "tool", filepath.Join("logs", "old.log")} {
				fi, err := os.Lstat(filepath.Join(dir, n))
				if err != nil {
					t.Fatal(err)
				}
				inodes[n] = fi
			}
			before := inodes["config.yml"]
			src := strings.ReplaceAll(fn, "/etc/patchmon", dir) + `reown_root "$1" 1`
			out := runShell(t, sh, src, dir)
			stat := func(p string) (os.FileInfo, *syscall.Stat_t) {
				t.Helper()
				fi, err := os.Lstat(p)
				if err != nil {
					t.Fatalf("%s: %v", p, err)
				}
				return fi, fi.Sys().(*syscall.Stat_t)
			}
			for _, p := range []string{dir, filepath.Join(dir, "logs"), filepath.Join(dir, "config.yml"), filepath.Join(dir, "state"), filepath.Join(dir, "logs", "old.log")} {
				fi, st := stat(p)
				if st.Uid != 0 || fi.Mode().Perm()&0o022 != 0 {
					t.Errorf("%s: uid %d mode %v, want root and no group or other write", p, st.Uid, fi.Mode())
				}
			}
			for _, p := range []string{filepath.Join(dir, "state"), filepath.Join(dir, "config.yml"), filepath.Join(dir, "logs", "old.log")} {
				if fi, _ := stat(p); fi.Mode().Perm()&0o077 != 0 {
					t.Errorf("%s keeps group or other access: %v", p, fi.Mode())
				}
			}
			after, _ := stat(filepath.Join(dir, "config.yml"))
			if os.SameFile(before, after) {
				t.Error("config.yml was chowned in place instead of copied to a new inode")
			}
			for n, fi := range inodes {
				if now, _ := stat(filepath.Join(dir, n)); os.SameFile(fi, now) {
					t.Errorf("%s was handed back in place instead of as a fresh copy", n)
				}
			}
			if fi, _ := stat(filepath.Join(dir, "tool")); fi.Mode().Perm() != 0o700 {
				t.Errorf("tool mode = %v, want 0700", fi.Mode())
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "config.yml")); string(b) != "x" {
				t.Errorf("config.yml content = %q", b)
			}
			for _, p := range []string{"planted", "fifo", filepath.Join("logs", "patchmon-agent.log")} {
				if _, err := os.Lstat(filepath.Join(dir, p)); err == nil {
					t.Errorf("%s was kept", p)
				}
			}
			if _, st := stat(foreign); st.Uid != 998 {
				t.Errorf("the hard-link target changed owner to %d", st.Uid)
			}
			if _, st := stat(filepath.Join(dir, "logs", "deep")); st.Uid != 999 {
				t.Error("a directory below the depth limit was changed")
			}
			for _, w := range []string{"planted", "fifo", "patchmon-agent.log", "deep"} {
				if !strings.Contains(out, w) {
					t.Errorf("no warning naming %s: %s", w, out)
				}
			}
			noPrivateDirsLeft(t, dir)
		})
	}
}

func TestStopPatchmonProcessesUsesARecordedUIDAndNeverRoot(t *testing.T) {
	if os.Getuid() != 0 || runtime.GOOS != "linux" {
		t.Skip("needs root on Linux: the fallback scans and kills by uid")
	}
	if err := exec.Command("id", "-u", "patchmon").Run(); err == nil {
		t.Skip("a patchmon user exists here")
	}
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "kill_uid_processes") + extractShellFunc(t, PatchmonInstallScript, "stop_patchmon_processes")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "calls.log")
			agent := filepath.Join(dir, "patchmon-agent")
			if err := os.WriteFile(agent, []byte("#!/bin/sh\necho \"agent $*\" >> \""+log+"\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(dir, "var-lib-patchmon")
			if err := os.Mkdir(state, 0o700); err != nil {
				t.Fatal(err)
			}
			src := strings.NewReplacer("/usr/local/bin/patchmon-agent", agent, "/var/lib/patchmon", state, "/etc/patchmon/logs", filepath.Join(dir, "none")).Replace(fn) + "stop_patchmon_processes"
			run := func() string {
				t.Helper()
				_ = os.Remove(log)
				runShell(t, sh, src)
				b, _ := os.ReadFile(log)
				return string(b)
			}
			if got := run(); got != "" {
				t.Errorf("a root-owned state directory: calls = %q, want none", got)
			}
			if err := os.Chown(state, 54321, 54321); err != nil {
				t.Fatal(err)
			}
			if got, want := run(), "agent kill-user-processes --uid 54321\nagent kill-user-processes --uid 54321\n"; got != want {
				t.Errorf("a recorded uid: calls = %q, want %q", got, want)
			}
			if err := os.Chown(state, 1, 1); err != nil {
				t.Fatal(err)
			}
			if got := run(); got != "" {
				t.Errorf("a recorded uid that now belongs to another account: calls = %q, want none", got)
			}
		})
	}
}

func TestReownRootDropsAFileItCannotCopy(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to change owners")
	}
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "fresh_root_copy") + extractShellFunc(t, PatchmonInstallScript, "drop_unhandable") + extractShellFunc(t, PatchmonInstallScript, "reown_root")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "cp"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			state := filepath.Join(dir, "state")
			if err := os.WriteFile(state, []byte("x"), 0o666); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(state, 999, 999); err != nil {
				t.Fatal(err)
			}
			src := "PATH=" + bin + ":$PATH\n" + strings.ReplaceAll(fn, "/etc/patchmon", filepath.Join(dir, "etc"))
			out := runShell(t, sh, src+`reown_root "$1" 1`, dir)
			if _, err := os.Lstat(state); err == nil {
				t.Errorf("a file that could not be copied was kept: %s", out)
			}
			if !strings.Contains(out, "Removed "+state) {
				t.Errorf("no warning naming the removed file: %s", out)
			}
			etc := filepath.Join(dir, "etc")
			if err := os.Mkdir(etc, 0o755); err != nil {
				t.Fatal(err)
			}
			cfg := filepath.Join(etc, "config.yml")
			if err := os.WriteFile(cfg, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chown(cfg, 999, 999); err != nil {
				t.Fatal(err)
			}
			res, err := exec.Command(sh, "-c", src+`reown_root "$1" 1; echo after`, "_", etc).CombinedOutput()
			if err == nil || !strings.Contains(string(res), "ERR Could not replace "+cfg) || strings.Contains(string(res), "after") {
				t.Errorf("config.yml that could not be copied did not stop the installer: %v %s", err, res)
			}
			if fi, err := os.Lstat(cfg); err == nil {
				if st := fi.Sys().(*syscall.Stat_t); st.Uid != 0 || fi.Mode().Perm() != 0o600 {
					t.Errorf("config.yml left as uid %d mode %v, want root 0600", st.Uid, fi.Mode())
				}
			}
		})
	}
}

func TestDenyCronUserOnlyAppendsToAnExistingDenyFile(t *testing.T) {
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "deny_cron_user")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			cron, at := filepath.Join(dir, "cron.deny"), filepath.Join(dir, "at.deny")
			src := strings.NewReplacer("/etc/cron.deny", cron, "/etc/at.deny", at).Replace(fn) + "deny_cron_user patchmon"
			runShell(t, sh, src)
			for _, p := range []string{cron, at} {
				if _, err := os.Lstat(p); err == nil {
					t.Errorf("%s was created", filepath.Base(p))
				}
			}
			if err := os.WriteFile(cron, []byte("guest"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(at, []byte("daemon\npatchmon\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, src)
			runShell(t, sh, src)
			if b, _ := os.ReadFile(cron); string(b) != "guest\npatchmon\n" {
				t.Errorf("cron.deny = %q, want %q", b, "guest\npatchmon\n")
			}
			if b, _ := os.ReadFile(at); string(b) != "daemon\npatchmon\n" {
				t.Errorf("at.deny = %q, want it unchanged", b)
			}
			target := filepath.Join(dir, "target")
			if err := os.WriteFile(target, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(at)
			if err := os.Symlink(target, at); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, src)
			if b, _ := os.ReadFile(target); string(b) != "x\n" {
				t.Errorf("written through a symlinked at.deny: %q", b)
			}
		})
	}
}
