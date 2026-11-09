package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/windows"

	"patchmon-agent/internal/winsec"
)

func keyStoreDir(t *testing.T) string {
	t.Helper()
	if os.Getenv("PATCHMON_WINDOWS_INTEGRATION") != "1" {
		return filepath.Join(t.TempDir(), "helper")
	}
	parent := filepath.Join(t.TempDir(), "PatchMon")
	if err := winsec.CreateAgentDir(parent); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(parent, "keys")
}

func TestInProcessUpdateRefusesAKeyStateParentAUserOwns(t *testing.T) {
	c := newInProcessCase(t, "2.1.7")
	sig := c.sign(t, runtime.GOOS, runtime.GOARCH, "2.2.0", c.data)
	if _, err := verifyUpdateInProcess(c.data, sig, c.endorse(t, 1, "")); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		t.Skip("the test account is SYSTEM")
	}
	parent := filepath.Dir(c.f.store.Dir)
	if err := windows.SetNamedSecurityInfo(parent, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user.User.Sid, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := verifyUpdateInProcess(c.data, sig, ""); err == nil || !strings.Contains(err.Error(), "key state cannot be trusted") {
		t.Fatalf("a key state whose parent a user owns: err = %v", err)
	}
}
