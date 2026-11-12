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

func TestInstallScriptConfigFollowsAllowDocker(t *testing.T) {
	line := scriptBlock(t, PatchmonInstallScript, "  docker: $(", "\n")
	fn := extractShellFunc(t, PatchmonInstallScript, "policy_env_bool")
	for _, sh := range shells(t) {
		for env, want := range map[string]string{"": "docker: false", "PATCHMON_ALLOW_DOCKER=0\n": "docker: false", "PATCHMON_ALLOW_DOCKER=1\n": "docker: true"} {
			out := runShell(t, sh, env+fn+"cat <<EOF\n"+line+"\nEOF\n")
			if strings.TrimSpace(out) != want {
				t.Errorf("%s with %q: config line = %q, want %q", sh, env, out, want)
			}
		}
	}
}
