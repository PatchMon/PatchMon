//go:build !windows

package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInstallerWaitsForAServiceThatKeepsRunning(t *testing.T) {
	fns := `info() { :; }; warning() { echo "WARNING: $1"; }; error() { echo "ERROR: $1"; exit 1; }
`
	for _, name := range []string{"agent_service_running", "wait_for_agent_service", "agent_service_failed"} {
		fns += extractShellFunc(t, PatchmonInstallScript, name)
	}
	// Each letter is one second: y active, n not.
	for name, tc := range map[string]struct {
		seconds string
		rc      int
	}{
		"runs":                        {"yyyyy", 0},
		"restarts once":               {"yynnnnnnnnnnyyyyy", 0},
		"starts after 40 seconds":     {strings.Repeat("n", 40) + "yyyyy", 0},
		"never starts":                {strings.Repeat("n", 60), 1},
		"active for a moment, always": {strings.Repeat("ynnnnnnnnn", 6), 1},
	} {
		for _, ini := range []string{"systemd", "openrc"} {
			for _, sh := range shells(t)[:1] {
				t.Run(name+"/"+ini+"/"+filepath.Base(sh), func(t *testing.T) {
					dir := t.TempDir()
					look := `n=$(cat '` + dir + `/n' 2>/dev/null || echo 0); n=$((n + 1)); echo $n > '` + dir + `/n'
[ "$(printf %s '` + tc.seconds + `' | cut -c$n)" = y ]`
					stubs := map[string]string{"sleep": "", "systemctl": look, "journalctl": "echo '226/NAMESPACE'", "rc-service": "", "pgrep": look, "tail": "echo '226/NAMESPACE'"}
					for n, b := range stubs {
						if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"+b+"\n"), 0o755); err != nil {
							t.Fatal(err)
						}
					}
					cmd := exec.Command(sh, "-ec", fns+`if wait_for_agent_service `+ini+`; then echo done; else agent_service_failed `+ini+`; fi`)
					cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
					out, _ := cmd.CombinedOutput()
					if rc := cmd.ProcessState.ExitCode(); rc != tc.rc {
						t.Fatalf("exit %d, want %d: %s", rc, tc.rc, out)
					}
					looks, _ := os.ReadFile(filepath.Join(dir, "n"))
					if n, _ := strconv.Atoi(strings.TrimSpace(string(looks))); n != len(tc.seconds) {
						t.Errorf("looked %d times, want %d", n, len(tc.seconds))
					}
					if failed := strings.Contains(string(out), "   226/NAMESPACE") && strings.Contains(string(out), "ERROR: ") && strings.Contains(string(out), "PATCHMON_RUN_AS_ROOT=1"); failed != (tc.rc == 1) {
						t.Errorf("output: %s", out)
					}
				})
			}
		}
	}
}

func TestInstallerSaysSuccessOnlyAfterTheServiceCheck(t *testing.T) {
	script := string(PatchmonInstallScript)
	for _, ini := range []string{"systemd", "openrc"} {
		if !strings.Contains(script, "if wait_for_agent_service "+ini+"; then\n        success \"PatchMon Agent service started successfully\"") ||
			!strings.Contains(script, "    else\n        agent_service_failed "+ini+"\n    fi\n") {
			t.Errorf("the %s install does not check that the service keeps running", ini)
		}
	}
}

func TestServiceCheckMatchesBetweenScripts(t *testing.T) {
	for _, name := range []string{"agent_service_running", "installed_service_stopped"} {
		want := extractShellFunc(t, PatchmonInstallScript, name)
		for script, body := range map[string][]byte{"direct_host_auto_enroll.sh": DirectHostAutoEnrollScript, "proxmox_auto_enroll.sh": ProxmoxAutoEnrollScript} {
			if extractShellFunc(t, body, name) != want {
				t.Errorf("%s in %s differs from patchmon_install.sh", name, script)
			}
		}
	}
	if extractShellFunc(t, DirectHostAutoEnrollScript, "agent_service_disabled") != extractShellFunc(t, ProxmoxAutoEnrollScript, "agent_service_disabled") {
		t.Error("agent_service_disabled differs between the enrolment scripts")
	}
}

func TestAServiceCountsAsStoppedOnlyAfterFifteenSeconds(t *testing.T) {
	fns := extractShellFunc(t, PatchmonInstallScript, "agent_service_running") + extractShellFunc(t, PatchmonInstallScript, "installed_service_stopped")
	for name, tc := range map[string]struct {
		seconds string
		stopped bool
	}{
		"runs":             {"yyy", false},
		"normal restart":   {strings.Repeat("n", 10) + "yyy", false},
		"stopped":          {strings.Repeat("n", 15), true},
		"failing, up once": {"nnnnynnnnnnnnny", true},
	} {
		for _, sh := range shells(t) {
			t.Run(name+"/"+filepath.Base(sh), func(t *testing.T) {
				dir := t.TempDir()
				for _, d := range []string{"run/systemd/system", "etc/systemd/system"} {
					if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				look := `n=$(cat '` + dir + `/n' 2>/dev/null || echo 0); n=$((n + 1)); echo $n > '` + dir + `/n'
[ "$(printf %s '` + tc.seconds + `' | cut -c$n)" = y ]`
				for n, b := range map[string]string{"sleep": "", "systemctl": look} {
					if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"+b+"\n"), 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.WriteFile(filepath.Join(dir, "etc/systemd/system/patchmon-agent.service"), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				src := strings.NewReplacer("/run/systemd", dir+"/run/systemd", "/etc/systemd", dir+"/etc/systemd").Replace(fns)
				cmd := exec.Command(sh, "-ec", src+"if installed_service_stopped; then echo stopped; fi")
				cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
				out, err := cmd.CombinedOutput()
				if err != nil || (strings.TrimSpace(string(out)) == "stopped") != tc.stopped {
					t.Fatalf("got %q, %v, want stopped = %v", out, err, tc.stopped)
				}
				looks, _ := os.ReadFile(filepath.Join(dir, "n"))
				if n, _ := strconv.Atoi(strings.TrimSpace(string(looks))); n != len(tc.seconds) {
					t.Errorf("looked %d times, want %d", n, len(tc.seconds))
				}
			})
		}
	}
}

// Up to 90 s for the sandbox check and 60 s for the service, on top of the package manager.
func TestProxmoxGivesTheInstallerFiveMinutes(t *testing.T) {
	if fn := extractShellFunc(t, ProxmoxAutoEnrollScript, "run_agent_install"); !strings.Contains(fn, "timeout 300 pct exec") {
		t.Errorf("the installer has less than 300 seconds:\n%s", fn)
	}
}

func TestInstallerLeavesAnAgentOfAnotherServerAlone(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "installed_for_this_server")
	for config, want := range map[string]string{
		"patchmon_server: \"https://pm.example.com/\"\n": "this",
		"patchmon_server: https://pm.example.com\n":      "this",
		"patchmon_server: https://other.example.com\n":   "other",
		"api_version: v1\n":                              "this",
	} {
		for _, sh := range shells(t) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte(config), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(sh, "-ec", strings.ReplaceAll(fn, "/etc/patchmon", dir)+"if installed_for_this_server; then echo this; else echo other; fi")
			cmd.Env = append(os.Environ(), "PATCHMON_URL=https://pm.example.com")
			if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
				t.Errorf("%s, %q: got %q, %v, want %s", sh, config, out, err, want)
			}
		}
	}
	if !strings.Contains(string(PatchmonInstallScript), "elif installed_for_this_server && installed_service_stopped; then") {
		t.Error("the installer does not look at the server before it reinstalls")
	}
}
