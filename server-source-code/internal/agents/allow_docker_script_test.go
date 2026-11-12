//go:build !windows

package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyPolicyEnvWritesAllowDockerSocket(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "refuse_symlink") +
		extractShellFunc(t, PatchmonInstallScript, "policy_env_bool") + extractShellFunc(t, PatchmonInstallScript, "apply_policy_env")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			src := logStubs + "chown() { :; }\n" + strings.ReplaceAll(fn, "/etc/patchmon", dir)
			policy := filepath.Join(dir, "policy.yaml")
			if err := os.WriteFile(policy, []byte("mode: full\nrun_as_root: true\nallow_docker_socket: false\nallow_reboot: true\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			runShell(t, sh, "PATCHMON_ALLOW_DOCKER=1\n"+src+"apply_policy_env")
			if b, _ := os.ReadFile(policy); string(b) != "mode: full\nrun_as_root: true\nallow_docker_socket: true\nallow_reboot: true\n" {
				t.Errorf("existing policy became %q", b)
			}
			runShell(t, sh, "PATCHMON_ALLOW_DOCKER=0\n"+src+"apply_policy_env")
			if b, _ := os.ReadFile(policy); !strings.Contains(string(b), "allow_docker_socket: false\n") || strings.Count(string(b), "allow_docker_socket") != 1 {
				t.Errorf("PATCHMON_ALLOW_DOCKER=0 gave %q", b)
			}

			_ = os.Remove(policy)
			runShell(t, sh, "PATCHMON_ALLOW_DOCKER=1\n"+src+"apply_policy_env")
			if b, _ := os.ReadFile(policy); string(b) != "allow_docker_socket: true\n" {
				t.Errorf("a missing policy must get only the key given, got %q", b)
			}

			_ = os.Remove(policy)
			runShell(t, sh, src+"apply_policy_env")
			if _, err := os.Stat(policy); !os.IsNotExist(err) {
				t.Errorf("no PATCHMON_ALLOW_* variable must leave policy.yaml alone: %v", err)
			}
		})
	}
}

func TestInstallScriptRefusesABadAllowDocker(t *testing.T) {
	loop := scriptBlock(t, PatchmonInstallScript, `for _pv in "PATCHMON_ALLOW_REBOOT=`, "\ninstall_darwin()")
	for _, sh := range shells(t) {
		out, err := exec.Command(sh, "-c", logStubs+"PATCHMON_ALLOW_DOCKER=yes\n"+loop+"echo after").CombinedOutput()
		if err == nil || !strings.Contains(string(out), "PATCHMON_ALLOW_DOCKER must be 0 or 1") || strings.Contains(string(out), "after") {
			t.Errorf("%s: %v %s", sh, err, out)
		}
	}
}

func TestInstallScriptConfigIgnoresAllowDocker(t *testing.T) {
	block := scriptBlock(t, PatchmonInstallScript, "install_file /etc/patchmon/config.yml 600", "\nEOF\n")
	if strings.Contains(block, "PATCHMON_ALLOW_DOCKER") {
		t.Fatal("config.yml must not follow PATCHMON_ALLOW_DOCKER: the server owns the Docker integration setting")
	}
	if !strings.Contains(block, "\n  docker: false\n") {
		t.Fatalf("config.yml must start with the Docker integration off:\n%s", block)
	}
}

func TestApplyPolicyEnvHandlesSpacingAndRefusesUnsafeLines(t *testing.T) {
	fn := extractShellFunc(t, PatchmonInstallScript, "owned_entry") + extractShellFunc(t, PatchmonInstallScript, "refuse_symlink") +
		extractShellFunc(t, PatchmonInstallScript, "policy_env_bool") + extractShellFunc(t, PatchmonInstallScript, "apply_policy_env")
	for _, sh := range shells(t) {
		t.Run(filepath.Base(sh), func(t *testing.T) {
			dir := t.TempDir()
			src := logStubs + "chown() { :; }\n" + strings.ReplaceAll(fn, "/etc/patchmon", dir)
			policy := filepath.Join(dir, "policy.yaml")
			write := func(s string) {
				t.Helper()
				if err := os.WriteFile(policy, []byte(s), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			write("mode: full # allow_docker_socket is set below\n\tallow_docker_socket\t:   false   # set by hand\n# allow_reboot: false was tried\nallow_reboot:true\nallow_hooks_note: 1\n")
			runShell(t, sh, "PATCHMON_ALLOW_DOCKER=1\nPATCHMON_ALLOW_REBOOT=0\nPATCHMON_ALLOW_HOOKS=0\n"+src+"apply_policy_env")
			want := "mode: full # allow_docker_socket is set below\n\tallow_docker_socket: true\n# allow_reboot: false was tried\nallow_reboot: false\nallow_hooks_note: 1\nallow_hooks: false\n"
			if b, _ := os.ReadFile(policy); string(b) != want {
				t.Errorf("spaced keys became %q, want %q", b, want)
			}

			for name, body := range map[string]string{
				"quoted key":    "mode: full\n\"allow_docker_socket\": false\n",
				"single quoted": "mode: full\n'allow_docker_socket': false\n",
				"no colon":      "allow_docker_socket = false\n",
				"flow mapping":  "{mode: full, allow_docker_socket: false}\n",
				"duplicate key": "allow_docker_socket: false\nallow_docker_socket: false\n",
			} {
				write(body)
				out, err := exec.Command(sh, "-c", "PATCHMON_ALLOW_DOCKER=1\n"+src+"apply_policy_env; echo after").CombinedOutput()
				if err == nil || strings.Contains(string(out), "after") || strings.Contains(string(out), "Applied") {
					t.Errorf("%s: not refused: %v %s", name, err, out)
				}
				if !strings.Contains(string(out), "cannot change safely") {
					t.Errorf("%s: no explanation: %s", name, out)
				}
				if b, _ := os.ReadFile(policy); string(b) != body {
					t.Errorf("%s: policy changed to %q", name, b)
				}
				noPrivateDirsLeft(t, dir)
			}
		})
	}
}

func TestApplyPolicyEnvAvoidsPOSIXCharacterClasses(t *testing.T) {
	if fn := extractShellFunc(t, PatchmonInstallScript, "apply_policy_env"); strings.Contains(fn, "[[:") {
		t.Fatal("mawk 1.3.3 (Ubuntu 18.04, Debian 10) has no POSIX character classes; use [ \\t]")
	}
}
