package commands

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func becomeRootWithEffectiveUID(uid int) {
	if err := syscall.Setresuid(0, uid, 0); err != nil {
		os.Exit(4)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestKillUserProcessesLeavesARootProcessWithThatEffectiveUID(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root on Linux to change the effective uid")
	}
	root := exec.Command(os.Args[0], "-test.run=^TestKillUserHelperProcess$")
	root.Env = []string{"PATCHMON_KILL_HELPER=euid"}
	if err := root.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Process.Kill(); _ = root.Wait() })
	time.Sleep(300 * time.Millisecond)
	if n, _ := processesOf(54321); n != 0 {
		t.Fatalf("a process with real and saved uid 0 was counted as uid 54321's")
	}
	dir, err := os.MkdirTemp("", "killuser-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(dir, "commands.test")
	if err := os.WriteFile(self, bin, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := killUserChild
	killUserChild = func() (*exec.Cmd, error) {
		cmd := exec.Command(self, "-test.run=^TestKillUserHelperProcess$")
		cmd.Env = []string{"PATCHMON_KILL_HELPER=1"}
		return cmd, nil
	}
	t.Cleanup(func() { killUserChild = prev })
	if err := killUserProcesses(54321); err != nil {
		t.Fatal(err)
	}
	if err := root.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("the root process with effective uid 54321 was killed: %v", err)
	}
}
