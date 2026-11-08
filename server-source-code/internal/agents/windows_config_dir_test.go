package agents

import (
	"os/exec"
	"runtime"
	"testing"
)

func TestWindowsInstallerConfigDirLogic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the harness plants symlinks, which needs a privilege on Windows")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", "testdata/windows_config_dir.ps1", "-Installer", "patchmon_install_windows.ps1", "-Remover", "patchmon_remove_windows.ps1").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}
