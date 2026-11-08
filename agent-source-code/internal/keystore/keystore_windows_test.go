package keystore

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"patchmon-agent/internal/release"
	"patchmon-agent/internal/winsec"
)

func requireWindowsIntegration(t *testing.T) {
	t.Helper()
	if os.Getenv("PATCHMON_WINDOWS_INTEGRATION") != "1" {
		t.Skip("set PATCHMON_WINDOWS_INTEGRATION=1 to run the elevated key store tests")
	}
}

func windowsStore(t *testing.T) (Store, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(t.TempDir(), "PatchMon")
	if err := winsec.CreateAgentDir(parent); err != nil {
		t.Fatal(err)
	}
	return Store{Dir: filepath.Join(parent, "keys"), Roots: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} }}, priv.Seed()
}

func revokeBundle(t *testing.T, root []byte, serial uint64) ([]byte, string) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k := release.EncodePublicKey(pub)
	b, err := release.SignBundle(root, release.Bundle{Chain: release.TrackRelease, Serial: serial, Issued: time.Now(), Statements: []release.Statement{{Op: release.OpRevoke, Key: k}}})
	if err != nil {
		t.Fatal(err)
	}
	return b.Marshal(), k
}

func TestWindowsStoreKeepsRevocationsInAPrivateDir(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	b, k := revokeBundle(t, root, 1)
	if _, _, changed, err := s.Apply(b); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	st, err := s.Load()
	if err != nil || len(st.Revoked) != 1 || st.Revoked[0] != k {
		t.Fatalf("state=%+v err=%v", st, err)
	}
	if _, err := s.Trusted(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Apply(b); err != nil {
		t.Fatalf("the same bundle again: %v", err)
	}
}

func plantedState(t *testing.T, s Store) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := `{"format":1,"revoked":[],"endorsed":[{"track":"release","key":"` + release.EncodePublicKey(pub) + `","root":"` + release.EncodePublicKey(s.roots()[0]) + `"}]}`
	if err := os.WriteFile(filepath.Join(s.Dir, stateFile), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertReplaced(t *testing.T, s Store, root []byte) {
	t.Helper()
	st, err := s.Load()
	if err != nil {
		t.Fatalf("an untrusted directory was not replaced: %v", err)
	}
	if len(st.Endorsed) != 0 {
		t.Fatalf("a planted endorsement was trusted: %+v", st.Endorsed)
	}
	if err := winsec.VerifyAgentDir(s.Dir); err != nil {
		t.Fatalf("the replacement directory: %v", err)
	}
	b, k := revokeBundle(t, root, 1)
	if _, _, changed, err := s.Apply(b); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if st, err := s.Load(); err != nil || len(st.Revoked) != 1 || st.Revoked[0] != k {
		t.Fatalf("state=%+v err=%v", st, err)
	}
}

func TestWindowsStoreReplacesADirWithInheritedPermissions(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	if err := os.Mkdir(s.Dir, 0o777); err != nil {
		t.Fatal(err)
	}
	plantedState(t, s)
	assertReplaced(t, s, root)
}

func TestWindowsStoreReplacesAPrivateDirItDidNotCreate(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	if err := winsec.CreatePrivateDir(s.Dir); err != nil {
		t.Fatal(err)
	}
	plantedState(t, s)
	if err := winsec.VerifySecureDir(s.Dir); err != nil {
		t.Fatalf("the planted directory should look private: %v", err)
	}
	assertReplaced(t, s, root)
}

func TestWindowsStoreWritesKeyStateOwnedByAdministrators(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	b, _ := revokeBundle(t, root, 1)
	if _, _, _, err := s.Apply(b); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.Dir, stateFile)
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil || !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		t.Fatalf("keys.state owner = %v err=%v, want Administrators", owner, err)
	}
}

func setOwnerToTestUser(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if user.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		t.Skip("the test account is SYSTEM")
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, user.User.Sid, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsStoreRefusesKeyStateAUserOwns(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	b, _ := revokeBundle(t, root, 1)
	if _, _, _, err := s.Apply(b); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.Dir, stateFile)
	setOwnerToTestUser(t, p)
	if _, err := s.Load(); err == nil {
		t.Fatal("keys.state owned by a user was trusted")
	}
	if !winsec.IsPlainDir(s.Dir) {
		t.Fatal("the agent's own directory was replaced over one file")
	}
}

func TestWindowsStoreRefusesAParentAUserOwns(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	b, _ := revokeBundle(t, root, 1)
	if _, _, _, err := s.Apply(b); err != nil {
		t.Fatal(err)
	}
	setOwnerToTestUser(t, filepath.Dir(s.Dir))
	if _, err := s.Load(); !winsec.IsUntrusted(err) {
		t.Fatalf("a parent a user owns: err=%v", err)
	}
	if _, _, _, err := s.Apply(b); err == nil {
		t.Fatal("a bundle was recorded under a parent a user owns")
	}
}

func TestWindowsStoreReplacesAJunction(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	target := filepath.Join(filepath.Dir(filepath.Dir(s.Dir)), "elsewhere")
	if err := winsec.CreateAgentDir(target); err != nil {
		t.Fatal(err)
	}
	planted := Store{Dir: filepath.Join(target, "keys"), Roots: s.Roots}
	if err := winsec.CreateAgentDir(planted.Dir); err != nil {
		t.Fatal(err)
	}
	plantedState(t, planted)
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", s.Dir, planted.Dir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	assertReplaced(t, s, root)
	if _, err := os.Stat(filepath.Join(planted.Dir, stateFile)); err != nil {
		t.Fatalf("the junction's target was changed: %v", err)
	}
}
