package commands

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"patchmon-agent/internal/privileged"
)

func TestAStoppedStepWaitsForDpkgInASessionOfItsOwn(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("no setsid")
	}
	shortStepWait(t)
	dir := t.TempDir()
	fakeTool(t, dir, "dpkg", `: > "$D/started"; sleep 1.5; : > "$D/finished"`)
	tool := fakeTool(t, dir, "apt-get", `setsid "$D/dpkg" </dev/null >/dev/null 2>&1 &
wait`)
	took, err := stopOnceStarted(t, dir, tool, "update")
	if err == nil {
		t.Fatal("a stopped step reported success")
	}
	if _, err := os.Stat(filepath.Join(dir, "finished")); err != nil {
		t.Fatalf("the step ended after %v while dpkg was at work", took)
	}
}

func TestPackageProcess(t *testing.T) {
	const rest = " 1 2 3 0 -1 4 0 0 0 0 0 0 0 0 20 0 1 0 98765 1 2"
	for stat, want := range map[string]bool{
		"12 (dpkg) S" + rest:       true,
		"12 (apt-get) D" + rest:    true,
		"12 (dnf) R" + rest:        true,
		"12 (dpkg) Z" + rest:       false,
		"12 (bash) S" + rest:       false,
		"12 (a) (dpkg) S" + rest:   false,
		"12 (dpkg) S 1":            false,
		"":                         false,
		"12 (dpkg-query) S" + rest: false,
	} {
		name, start, ok := packageProcess(stat)
		if ok != want || ok && (start != "98765" || name == "") {
			t.Errorf("%q: %q %q %v", stat, name, start, ok)
		}
	}
}

func TestOnlyALostHelperLeavesTheWaitToTheAgent(t *testing.T) {
	prev := useHelper
	t.Cleanup(func() { useHelper = prev })
	useHelper = func() bool { return true }
	if !helperGone(privileged.ErrHelperDisconnected) || helperGone(nil) || helperGone(&privileged.RemoteError{Code: 1}) {
		t.Error("with the helper")
	}
	useHelper = func() bool { return false }
	if helperGone(errors.New("exit status 100")) {
		t.Error("an agent without the helper waited itself")
	}
}
