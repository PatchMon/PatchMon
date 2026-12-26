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
	if !strings.Contains(script, "elif installed_service_stopped; then") {
		t.Error("an installed agent whose service is stopped is reported as working")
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
}
