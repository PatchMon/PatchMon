//go:build !windows

package commands

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReplacingThePolicyNeverUsesAFileSomebodyElsePrepared(t *testing.T) {
	const settings = "mode: security-only\n"
	folder := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		policy := filepath.Join(dir, "policy.yaml")
		if err := os.WriteFile(policy, []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(policy, 0o666); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	if strings.Count(replacePolicyCommand, "cd /etc/patchmon ") != 1 {
		t.Fatalf("command: %s", replacePolicyCommand)
	}
	// prepared runs in the folder before the command, and once more after the command's first rm or mktemp. The tools are
	// called by their full path: a fake that finds itself starts processes without end.
	replace := func(t *testing.T, dir, prepared string) (string, error) {
		t.Helper()
		bin, path := t.TempDir(), os.Getenv("PATH")
		for _, tool := range []string{"rm", "mktemp"} {
			full, err := exec.LookPath(tool)
			if err != nil {
				t.Fatal(err)
			}
			fakeTool(t, bin, tool, "PATH='"+path+"'; export PATH\nout=$("+full+" \"$@\") || exit 1\nif mkdir '"+bin+"/once' 2>/dev/null; then { "+prepared+"; } >/dev/null 2>&1; fi\necho \"$out\"")
		}
		if out, err := shellInOwnGroup(t, path, "cd '"+dir+"' && "+prepared); err != nil {
			t.Fatal(err, out)
		}
		return shellInOwnGroup(t, bin+string(os.PathListSeparator)+path, "umask 077; "+strings.Replace(replacePolicyCommand, "cd /etc/patchmon ", "cd '\\''"+dir+"'\\'' ", 1))
	}
	check := func(t *testing.T, dir string) {
		t.Helper()
		policy := filepath.Join(dir, "policy.yaml")
		info, err := os.Lstat(policy)
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if info.Mode() != 0o644 || st.Uid != uint32(os.Geteuid()) || st.Nlink != 1 {
			t.Fatalf("mode %v, owner %d, %d links", info.Mode(), st.Uid, st.Nlink)
		}
		if got, err := os.ReadFile(policy); err != nil || string(got) != settings {
			t.Fatalf("settings = %q %v", got, err)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".policy.*")); len(left) != 0 {
			t.Fatalf("the private folder stays: %v", left)
		}
	}

	target := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, prepared := range map[string]string{
		"nothing":            "true",
		"a file":             ": > policy.yaml.new",
		"a file kept open":   "{ (sleep 1; echo allow_docker_socket: true) > policy.yaml.new 2>/dev/null & } </dev/null",
		"a symlink":          "ln -sf '" + target + "' policy.yaml.new",
		"a FIFO with reader": "rm -f policy.yaml.new; mkfifo policy.yaml.new && { sleep 2 <> policy.yaml.new >/dev/null 2>&1 & }",
	} {
		t.Run(name, func(t *testing.T) {
			dir := folder(t)
			if out, err := replace(t, dir, prepared); err != nil {
				t.Fatal(err, out)
			}
			check(t, dir)
			if info, err := os.Stat(target); err != nil || info.Mode() != 0o600 || info.Size() != 6 {
				t.Fatalf("the link's target was changed: %v %v", info, err)
			}
		})
	}
	t.Run("the settings cannot be read", func(t *testing.T) {
		dir := folder(t)
		policy := filepath.Join(dir, "policy.yaml")
		if err := os.Remove(policy); err != nil {
			t.Fatal(err)
		}
		if _, err := replace(t, dir, "true"); err == nil {
			t.Fatal("the command reported success without a policy")
		}
		if _, err := os.Lstat(policy); !os.IsNotExist(err) {
			t.Fatalf("an empty policy was put in place: %v", err)
		}
	})
}

// shellInOwnGroup runs the script for at most 20 seconds. What it has left behind ends with the test.
func shellInOwnGroup(t *testing.T, path, script string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if cmd.Process != nil {
		t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	}
	return string(out), err
}
