package agents

import (
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const intuneDir = "../../../tools/intune/"

func readScript(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWindowsScriptsKeepNothingInTemp(t *testing.T) {
	temp := regexp.MustCompile(`(?i)(Join-Path|OutFile|FullName|LiteralPath)[^\n]*\$env:TE?MP|GetTempPath|GetTempFileName|New-TemporaryFile`)
	for name, script := range map[string]string{
		"install":          string(PatchmonWindowsInstallScript),
		"remove":           string(PatchmonWindowsRemoveScript),
		"intune install":   readScript(t, intuneDir+"install.ps1"),
		"intune uninstall": readScript(t, intuneDir+"uninstall.ps1"),
	} {
		if m := temp.FindString(script); m != "" {
			t.Errorf("%s writes under TEMP, where any local user can create files when it runs as SYSTEM: %s", name, m)
		}
	}
}

func TestWindowsInstallerOrdersItsDownload(t *testing.T) {
	script := string(PatchmonWindowsInstallScript)
	at := -1
	for _, step := range []string{
		"New-Item -ItemType Directory -Force -Path $InstallPath",
		"Import-AclHelper -BuildDir $InstallPath",
		"$downloadDir = New-DownloadDirectory -Parent $InstallPath",
		"$tempPath = Join-Path $downloadDir",
		"Invoke-WebRequest -Uri $downloadURL -OutFile $tempPath",
		"Copy-Item -Path $tempPath -Destination $targetPath",
	} {
		i := strings.Index(script, step)
		if i <= at {
			t.Fatalf("step missing or out of order: %s", step)
		}
		at = i
	}
}

func TestIntuneSetupDirectoryACL(t *testing.T) {
	for _, name := range []string{"install.ps1", "uninstall.ps1"} {
		script := readScript(t, intuneDir+name)
		for _, want := range []string{
			`SetSecurityDescriptorSddlForm("O:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")`,
			`[Environment]::GetFolderPath("ProgramFiles")`,
			`[System.IO.Directory]::CreateDirectory($path, $acl)`,
		} {
			if !strings.Contains(script, want) {
				t.Errorf("%s does not contain %s", name, want)
			}
		}
	}
}

func TestWindowsSetupDirectoryLogic(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the harness replaces the Windows-only calls to run elsewhere")
	}
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("pwsh is not installed")
	}
	out, err := exec.Command(pwsh, "-NoProfile", "-NonInteractive", "-File", "testdata/windows_setup_dirs.ps1",
		"-Root", t.TempDir(), "-Pwsh", pwsh, "-Installer", "patchmon_install_windows.ps1", "-Remover", "patchmon_remove_windows.ps1",
		"-IntuneInstall", intuneDir+"install.ps1", "-IntuneUninstall", intuneDir+"uninstall.ps1").CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	t.Logf("%s", out)
}

func TestIntuneScriptHoldsNoKey(t *testing.T) {
	script := readScript(t, intuneDir+"install.ps1")
	if m := regexp.MustCompile(`(?im)^\s*\$(Key|Secret)\s*=|patchmon_ae_`).FindString(script); m != "" {
		t.Errorf("install.ps1 holds a key, and PowerShell logs its text where every user can read it: %s", m)
	}
	limited, relaunch := strings.Index(script, "[System.IO.File]::SetAccessControl($settingsFile, $acl)"), strings.Index(script, "PROCESSOR_ARCHITEW6432")
	if !strings.Contains(script, `SetSecurityDescriptorSddlForm("D:P(A;;FA;;;SY)(A;;FA;;;BA)")`) || limited < 0 || limited > relaunch {
		t.Error("install.ps1 does not limit its settings file before anything else")
	}
	settings := readScript(t, intuneDir+"patchmon-settings.txt")
	for _, name := range []string{"Server", "Key", "Secret"} {
		if !regexp.MustCompile(`(?m)^` + name + ` = \S+$`).MatchString(settings) {
			t.Errorf("patchmon-settings.txt has no line for %s", name)
		}
	}
}
