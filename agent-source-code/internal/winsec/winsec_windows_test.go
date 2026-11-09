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
	} {
		sd, err := windows.SecurityDescriptorFromString(bad)
		if err != nil {
			t.Fatal(err)
		}
		if checkPrivateDescriptor(sd, true) == nil {
			t.Errorf("%s passed the check", bad)
		}
	}

	const objectACE = "O:BAD:P(A;OICI;FA;;;SY)(OA;;FA;bf967aba-0de6-11d0-a285-00aa003049e2;;BA)"
	sd, err = windows.SecurityDescriptorFromString(objectACE)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 1, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != aceAllowedObject {
		t.Fatalf("%s parsed to ACE type %#x, want an object ACE", objectACE, ace.Header.AceType)
	}
	if checkPrivateDescriptor(sd, true) == nil {
		t.Errorf("%s passed the check", objectACE)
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
		privateDirSDDL + "S:(ML;ID;NW;;;HI)":     false,
		privateDirSDDL + "S:(ML;ID;NW;;;SI)":     false,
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
