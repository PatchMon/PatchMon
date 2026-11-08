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
