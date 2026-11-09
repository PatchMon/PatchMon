//go:build !windows

package commands

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
)

func TestKillUserHelperProcess(t *testing.T) {
	if os.Getenv("PATCHMON_KILL_HELPER") == "euid" {
		becomeRootWithEffectiveUID(54321)
	}
	if os.Getenv("PATCHMON_KILL_HELPER") != "1" {
		t.Skip("helper process for TestKillUserProcessesStopsAForkingLoop")
	}
	if err := killAllAsSelf(); err != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestKillUserProcessesRefusesUIDZeroAndNonRoot(t *testing.T) {
	if err := killUserProcesses(0); !errors.Is(err, errKillUserRoot) {
		t.Errorf("uid 0: err = %v", err)
	}
	if os.Geteuid() != 0 {
		if err := killUserProcesses(54321); !errors.Is(err, errKillUserRoot) {
			t.Errorf("a non-root caller: err = %v", err)
		}
		return
	}
	if err := killAllAsSelf(); !errors.Is(err, errKillUserRoot) {
		t.Errorf("signalling every process as root: err = %v", err)
	}
}

func TestKillUserProcessesStopsAForkingLoop(t *testing.T) {
	if os.Geteuid() != 0 || runtime.GOOS != "linux" {
		t.Skip("needs root on Linux to run processes as another uid")
	}
	const uid = 54321
	dir, err := os.MkdirTemp("", "killuser-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	hop := filepath.Join(dir, "hop.sh")
	if err := os.WriteFile(hop, []byte("sleep 0.05\nsh "+hop+" &\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	loop := exec.Command("/bin/sh", hop)
	loop.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid, Groups: []uint32{}}}
	if err := loop.Start(); err != nil {
		t.Fatal(err)
	}
	_ = loop.Wait()
	time.Sleep(200 * time.Millisecond)
	if n, _ := processesOf(uid); n == 0 {
		t.Fatal("the forking loop did not start")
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
	if err := killUserProcesses(uid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n, _ := processesOf(uid); n != 0 {
		t.Fatalf("%d processes of uid %d survived", n, uid)
	}
}
