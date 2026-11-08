//go:build windows

package winsec

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateDirDescriptor(t *testing.T) {
	sd, err := windows.SecurityDescriptorFromString(privateDirSDDL)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDescriptor(sd, true); err != nil {
		t.Fatalf("the agent's own descriptor fails its check: %v", err)
	}
	owner, _, _ := sd.Owner()
	if !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		t.Errorf("owner = %s, want Administrators", owner)
	}
	for _, bad := range []string{
		"O:BAD:(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)",
		"O:BUD:P(A;OICI;FA;;;SY)",
		"O:BAD:P(A;OICI;FA;;;SY)(A;OICI;0x6;;;BU)",
		"O:BAD:P(A;OICI;FA;;;WD)",
		"O:BAD:P(A;OICI;FA;;;SY)(A;OICIIO;FA;;;BU)",
		"O:BAD:P(A;OICI;FA;;;SY)(XA;;FA;;;BU;(Member_of {SID(BA)}))",
		"O:BAD:P(A;OICI;FA;;;SY)(OA;;FA;;;BU)",
		"O:BAD:P(A;OICI;FA;;;SY)(OA;;FA;;;BA)",
	} {
		sd, err := windows.SecurityDescriptorFromString(bad)
		if err != nil {
			t.Fatal(err)
		}
		if checkPrivateDescriptor(sd, true) == nil {
			t.Errorf("%s passed the check", bad)
		}
	}
}

func TestPrivateFileDescriptorMayInherit(t *testing.T) {
	inherited, err := windows.SecurityDescriptorFromString("O:SYD:(A;ID;FA;;;SY)(A;ID;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDescriptor(inherited, false); err != nil {
		t.Fatalf("a file inheriting a private DACL failed: %v", err)
	}
	if checkPrivateDescriptor(inherited, true) == nil {
		t.Fatal("an inherited DACL passed the directory check")
	}
	for _, bad := range []string{"O:BUD:(A;ID;FA;;;SY)", "O:SYD:(A;ID;FA;;;SY)(A;ID;0x6;;;BU)"} {
		sd, err := windows.SecurityDescriptorFromString(bad)
		if err != nil {
			t.Fatal(err)
		}
		if checkPrivateDescriptor(sd, false) == nil {
			t.Errorf("%s passed the file check", bad)
		}
	}
}

func TestCreatePrivateDirRefusesAnExistingDir(t *testing.T) {
	requireWindowsIntegration(t)
	dir := filepath.Join(t.TempDir(), "planted")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := CreatePrivateDir(dir); err == nil {
		t.Fatal("an existing directory was adopted")
	}
	if err := VerifySecureDir(dir); err == nil {
		t.Fatal("a directory with inherited, user-writable permissions passed verification")
	}
}

func TestSecureDirHealsAnExistingDir(t *testing.T) {
	requireWindowsIntegration(t)
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := VerifySecureDir(dir); err == nil {
		t.Fatal("an inherited, user-writable directory passed verification before healing")
	}
	if err := secureDir(dir); err != nil {
		t.Fatalf("secureDir: %v (the test must run elevated)", err)
	}
	if err := VerifySecureDir(dir); err != nil {
		t.Errorf("directory not secure after healing: %v", err)
	}
}

func TestDeniesAreAllowedInAPrivateDescriptor(t *testing.T) {
	sd, err := windows.SecurityDescriptorFromString("O:BAD:P(D;;FA;;;BU)(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDescriptor(sd, true); err != nil {
		t.Fatalf("a deny entry made a private descriptor fail: %v", err)
	}
}

func TestAgentDirLabel(t *testing.T) {
	for sddl, want := range map[string]bool{
		agentDirSDDL:                             true,
		privateDirSDDL + "S:(ML;;NW;;;SI)":       true,
		privateDirSDDL:                           false,
		privateDirSDDL + "S:(ML;;NW;;;ME)":       false,
		privateDirSDDL + "S:(ML;;NW;;;LW)":       false,
		privateDirSDDL + "S:(ML;OICIIO;NW;;;HI)": false,
	} {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if got := checkAgentLabel(sd) == nil; got != want {
			t.Errorf("%s: accepted=%v, want %v", sddl, got, want)
		}
	}
}

func TestEnsureAgentDirReplacesADirItDidNotCreate(t *testing.T) {
	requireWindowsIntegration(t)
	dir := filepath.Join(t.TempDir(), "keys")
	if err := CreatePrivateDir(dir); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, "planted")
	if err := os.WriteFile(planted, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := VerifyAgentDir(dir); err == nil {
		t.Fatal("a directory without the agent's label passed")
	}
	if err := EnsureAgentDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(planted); !os.IsNotExist(err) {
		t.Fatalf("planted file survived: %v", err)
	}
	if err := VerifyAgentDir(dir); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "kept")
	if err := os.WriteFile(kept, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnsureAgentDir(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("the agent's own directory was replaced: %v", err)
	}
}

func TestCreatePrivateFile(t *testing.T) {
	requireWindowsIntegration(t)
	p := filepath.Join(t.TempDir(), "f")
	f, err := CreatePrivateFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPrivateFile(p); err != nil {
		t.Fatal(err)
	}
	if _, err := CreatePrivateFile(p); err == nil {
		t.Fatal("an existing file was opened")
	}
}
