//go:build windows

package winsec

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

func dataDirForTest(t *testing.T) *Dir {
	t.Helper()
	d, err := OpenDataDir(filepath.Join(t.TempDir(), "PatchMon"), true)
	if err != nil {
		t.Fatalf("OpenDataDir: %v (the test must run elevated)", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func ownedByTestUser(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if isPrivilegedSID(user.User.Sid) {
		t.Skip("the test account is a privileged SID")
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user.User.Sid, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDataDirCreatesALabelledDir(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	if err := VerifyAgentDir(d.Path()); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDataDirLocksAnAdministratorsDirWithoutLabelling(t *testing.T) {
	requireWindowsIntegration(t)
	dir := filepath.Join(t.TempDir(), "PatchMon")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(dir, "credentials.yml")
	if err := os.WriteFile(child, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, admins, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if !IsUntrusted(VerifyAgentDir(dir)) {
		t.Fatal("an inherited, unlabelled directory passed")
	}
	d, err := OpenDataDir(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	if err := VerifySecureDir(dir); err != nil {
		t.Fatalf("not locked: %v", err)
	}
	if !IsUntrusted(VerifyAgentDir(dir)) {
		t.Fatal("the agent added a label to a directory it did not create")
	}
	sd, err := windows.GetNamedSecurityInfo(child, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPrivateDACL(sd, false); err != nil {
		t.Fatalf("the private DACL did not reach a file inside: %v", err)
	}
}

func TestDataDirLabelledReportsAMissingLabel(t *testing.T) {
	requireWindowsIntegration(t)
	t.Setenv("ProgramData", t.TempDir())
	if err := os.Mkdir(dataDir(), 0o777); err != nil {
		t.Fatal(err)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dataDir(), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, admins, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if labelled, err := DataDirLabelled(); err != nil || labelled {
		t.Fatalf("an installer-less directory: labelled=%v err=%v", labelled, err)
	}
	if err := os.Remove(dataDir()); err != nil {
		t.Fatal(err)
	}
	if err := EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	if labelled, err := DataDirLabelled(); err != nil || !labelled {
		t.Fatalf("a directory the agent created: labelled=%v err=%v", labelled, err)
	}
}

func TestOpenDataDirRefusesADirAUserOwns(t *testing.T) {
	requireWindowsIntegration(t)
	dir := filepath.Join(t.TempDir(), "PatchMon")
	if err := os.Mkdir(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	ownedByTestUser(t, dir)
	if _, err := OpenDataDir(dir, true); !IsUntrusted(err) {
		t.Fatalf("a user-owned directory: err=%v, want an untrusted verdict", err)
	}
	if VerifySecureDir(dir) == nil {
		t.Fatal("the refused directory was re-permissioned")
	}
}

func TestOpenDataDirAndOpenTrustedDirRefuseAJunction(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	link := filepath.Join(filepath.Dir(d.Path()), "link")
	junction(t, link, d.Path())
	if _, err := OpenDataDir(link, true); !IsUntrusted(err) {
		t.Fatalf("OpenDataDir followed a junction: %v", err)
	}
	if _, err := OpenTrustedDir(link); !IsUntrusted(err) {
		t.Fatalf("OpenTrustedDir followed a junction: %v", err)
	}
}

func TestEnsureAgentDirMovesAsideADirItDidNotCreate(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	keys := filepath.Join(d.Path(), "keys")
	if err := CreatePrivateDir(keys); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keys, "planted"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.OpenAgentDir("keys"); !IsUntrusted(err) {
		t.Fatalf("an unlabelled directory: err=%v", err)
	}
	c, err := d.EnsureAgentDir("keys")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if _, err := os.Stat(filepath.Join(keys, "planted")); !os.IsNotExist(err) {
		t.Fatalf("planted file is in the new directory: %v", err)
	}
	entries, err := os.ReadDir(d.Path())
	if err != nil {
		t.Fatal(err)
	}
	aside := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "keys.untrusted-") {
			aside++
		}
	}
	if aside != 1 {
		t.Fatalf("%d directories moved aside, want 1", aside)
	}
	if err := os.WriteFile(filepath.Join(keys, "kept"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err = d.EnsureAgentDir("keys")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if _, err := os.Stat(filepath.Join(keys, "kept")); err != nil {
		t.Fatalf("the agent's own directory was replaced: %v", err)
	}
}

func TestEnsureAgentDirRemovesAJunctionWithoutTouchingItsTarget(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	target := filepath.Join(filepath.Dir(d.Path()), "target")
	if err := CreateAgentDir(target); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(target, "victim")
	if err := os.WriteFile(victim, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	junction(t, filepath.Join(d.Path(), "update"), target)
	if _, err := d.OpenAgentDir("update"); !IsUntrusted(err) {
		t.Fatalf("a junction to a labelled directory: err=%v", err)
	}
	c, err := d.EnsureAgentDir("update")
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Close()
	if !IsPlainDir(filepath.Join(d.Path(), "update")) {
		t.Fatal("update is still a link")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("the junction's target was changed: %v", err)
	}
	if err := VerifyAgentDir(target); err != nil {
		t.Fatalf("the junction's target was re-permissioned: %v", err)
	}
}

func TestEnsureAgentDirReturnsACheckFailureWithoutMovingAnything(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	locked := filepath.Join(d.Path(), "keys")
	if err := os.Mkdir(locked, 0o700); err != nil {
		t.Fatal(err)
	}
	deny, err := windows.SecurityDescriptorFromString("D:P(D;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := deny.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(locked, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		open, _ := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;WD)")
		a, _, _ := open.DACL()
		_ = windows.SetNamedSecurityInfo(locked, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, a, nil)
	})
	_, err = d.EnsureAgentDir("keys")
	if err == nil || IsUntrusted(err) {
		t.Fatalf("err=%v, want a failure to check, not a verdict", err)
	}
	if _, err := os.Lstat(locked); err != nil {
		t.Fatalf("the directory it could not check was moved: %v", err)
	}
}

func TestReadPrivateFileChecksTheHandleItReads(t *testing.T) {
	requireWindowsIntegration(t)
	d := dataDirForTest(t)
	c, err := d.EnsureAgentDir("keys")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.ReadPrivateFile("keys.state", 64); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if err := c.WritePrivateFile("keys.state", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := c.WritePrivateFile("keys.state", []byte("two")); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadPrivateFile("keys.state", 64)
	if err != nil || string(got) != "two" {
		t.Fatalf("got %q err=%v", got, err)
	}
	if err := VerifyPrivateFile(filepath.Join(c.Path(), "keys.state")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadPrivateFile("keys.state", 2); !IsUntrusted(err) {
		t.Fatalf("an oversized file: %v", err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("planted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(c.Path(), "linked")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ReadPrivateFile("linked", 64); !IsUntrusted(err) {
		t.Fatalf("a symlink was followed: %v", err)
	}
	theirs := filepath.Join(c.Path(), "theirs")
	if err := os.WriteFile(theirs, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	ownedByTestUser(t, theirs)
	if _, err := c.ReadPrivateFile("theirs", 64); !IsUntrusted(err) {
		t.Fatalf("a file a user owns was read: %v", err)
	}
}
