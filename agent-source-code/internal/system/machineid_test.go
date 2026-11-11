//go:build !windows

package system

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/sirupsen/logrus"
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

func TestGetMachineIDUsesSourceThenFallsBack(t *testing.T) {
	d := New(logrus.New())
	t.Cleanup(func() { SetMachineIDSource(nil) })
	calls := 0
	SetMachineIDSource(func() (string, error) { calls++; return "from-helper", nil })
	first, second := d.GetMachineID(), d.GetMachineID()
	if first != "from-helper" || second != "from-helper" || calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	SetMachineIDSource(func() (string, error) { return "", errors.New("helper down") })
	if got := d.GetMachineID(); got == "" || got == "from-helper" {
		t.Fatalf("fallback gave %q", got)
	}
}
