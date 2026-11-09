package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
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
	for _, sh := range shells(t) {
		for _, c := range privsepCases {
			t.Run(filepath.Base(sh)+"/"+c.name, func(t *testing.T) {
				dir := setupPrivsepDir(t, c.marker)
				agent := filepath.Join(t.TempDir(), "patchmon-agent")
				if err := os.WriteFile(agent, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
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
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "calls.log")
			for _, name := range []string{"systemctl", "rc-service", "rc-update"} {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho \""+name+" $*\" >> \""+log+"\"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			initDir := t.TempDir()
			src := stubs + "PATH=\"" + bin + ":$PATH\"\n" + strings.ReplaceAll(fn, "/etc/init.d/patchmon-helper", filepath.Join(initDir, "patchmon-helper"))
			calls := func(arg string) string {
				t.Helper()
				_ = os.Remove(log)
				runShell(t, sh, src+"revert_privsep "+arg)
				b, _ := os.ReadFile(log)
				return string(b)
			}

			if got, want := calls("systemd"), "systemctl disable --now patchmon-helper.socket\nsystemctl disable --now patchmon-helper.service\n"; got != want {
				t.Errorf("systemd: calls = %q, want %q", got, want)
			}
			if got := calls("openrc"); got != "" {
				t.Errorf("openrc without a helper script: calls = %q, want none", got)
			}
			if err := os.WriteFile(filepath.Join(initDir, "patchmon-helper"), nil, 0o755); err != nil {
				t.Fatal(err)
			}
			if got, want := calls("openrc"), "rc-service patchmon-helper stop\nrc-update del patchmon-helper default\n"; got != want {
				t.Errorf("openrc: calls = %q, want %q", got, want)
			}
			if got := calls("cron"); got != "" {
				t.Errorf("no init system: calls = %q, want none", got)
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
