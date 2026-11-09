package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestHelperEffectiveUIDProcess(t *testing.T) {
	if os.Getenv("PATCHMON_EUID_HELPER") != "1" {
		t.Skip("helper process for TestKillUIDProcessesLeavesARootProcessWithThatEffectiveUID")
	}
	if err := syscall.Setresuid(0, 54321, 0); err != nil {
		os.Exit(4)
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestKillUIDProcessesLeavesARootProcessWithThatEffectiveUID(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root on Linux to change the effective uid")
	}
	fn := logStubs + extractShellFunc(t, PatchmonInstallScript, "kill_uid_processes")
	root := exec.Command(os.Args[0], "-test.run=^TestHelperEffectiveUIDProcess$")
	root.Env = []string{"PATCHMON_EUID_HELPER=1"}
	if err := root.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Process.Kill(); _ = root.Wait() })
	time.Sleep(300 * time.Millisecond)
	for _, sh := range shells(t) {
		src := strings.ReplaceAll(fn, "/usr/local/bin/patchmon-agent", filepath.Join(t.TempDir(), "none")) + "kill_uid_processes 54321"
		runShell(t, sh, src)
		if err := root.Process.Signal(syscall.Signal(0)); err != nil {
			t.Fatalf("%s: the root process with effective uid 54321 was killed: %v", sh, err)
		}
	}
}
