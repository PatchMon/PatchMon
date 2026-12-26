//go:build !windows

package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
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
	// afterRemoval runs in the folder between the command's rm and its cat.
	replace := func(t *testing.T, dir, afterRemoval string) (string, error) {
		t.Helper()
		bin := t.TempDir()
		if err := os.WriteFile(filepath.Join(bin, "rm"), []byte("#!/bin/sh\n/bin/rm \"$@\" && "+afterRemoval+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", "umask 077; "+strings.Replace(replacePolicyCommand, "cd /etc/patchmon ", "cd '\\''"+dir+"'\\'' ", 1))
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		return string(out), err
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
		if _, err := os.Lstat(policy + ".new"); !os.IsNotExist(err) {
			t.Fatalf("policy.yaml.new stays: %v", err)
		}
	}

	t.Run("nothing prepared", func(t *testing.T) {
		dir := folder(t)
		if out, err := replace(t, dir, "true"); err != nil {
			t.Fatal(err, out)
		}
		check(t, dir)
	})
	t.Run("a file kept open", func(t *testing.T) {
		dir := folder(t)
		open, err := os.Create(filepath.Join(dir, "policy.yaml.new"))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = open.Close() }()
		if out, err := replace(t, dir, "true"); err != nil {
			t.Fatal(err, out)
		}
		if _, err := open.WriteString("allow_docker_socket: true\n"); err != nil {
			t.Fatal(err)
		}
		check(t, dir)
	})
	t.Run("a symlink", func(t *testing.T) {
		dir, target := folder(t), filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(target, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "policy.yaml.new")); err != nil {
			t.Fatal(err)
		}
		if out, err := replace(t, dir, "true"); err != nil {
			t.Fatal(err, out)
		}
		check(t, dir)
		if info, err := os.Stat(target); err != nil || info.Mode() != 0o600 || info.Size() != 6 {
			t.Fatalf("the link's target was changed: %v %v", info, err)
		}
	})
	for name, prepare := range map[string]string{"a file": ": > policy.yaml.new", "a symlink": "ln -s policy.yaml policy.yaml.new"} {
		t.Run(name+" put back after the removal", func(t *testing.T) {
			dir := folder(t)
			policy := filepath.Join(dir, "policy.yaml")
			before, err := os.Lstat(policy)
			if err != nil {
				t.Fatal(err)
			}
			out, err := replace(t, dir, prepare)
			if err == nil || !strings.Contains(out, "policy.yaml.new") {
				t.Fatalf("the command must stop at the file that is in its way: %v %s", err, out)
			}
			if _, err := os.Lstat(policy + ".new"); err != nil {
				t.Fatalf("the file was never put back, so this shows nothing: %v", err)
			}
			after, err := os.Lstat(policy)
			if err != nil || !os.SameFile(before, after) || after.Mode() != 0o666 {
				t.Fatalf("policy.yaml was touched: %v %v", after, err)
			}
			if got, err := os.ReadFile(policy); err != nil || string(got) != settings {
				t.Fatalf("settings = %q %v", got, err)
			}
		})
	}
}
