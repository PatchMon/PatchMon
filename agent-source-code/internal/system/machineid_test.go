//go:build !windows

package system

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAgentMachineIDOnlyTrustsRootOwnedFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "machine-id")
	if err := os.WriteFile(p, []byte("4c4c4544-0042\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	prev := agentMachineIDPath
	agentMachineIDPath = p
	t.Cleanup(func() { agentMachineIDPath = prev })

	id, ok := agentMachineID()
	want := runtime.GOOS == "linux" && os.Geteuid() == 0
	if ok != want || (ok && id != "4c4c4544-0042") {
		t.Fatalf("id=%q ok=%v, want ok=%v", id, ok, want)
	}
	if err := os.Chmod(p, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, ok := agentMachineID(); ok {
		t.Fatal("trusted a machine ID file others can write")
	}
}
