package keystore

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/release"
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
	return Store{Dir: filepath.Join(t.TempDir(), "keys"), Roots: func() []ed25519.PublicKey { return []ed25519.PublicKey{pub} }}, priv.Seed()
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

func TestWindowsStoreRefusesADirWithInheritedPermissions(t *testing.T) {
	requireWindowsIntegration(t)
	s, root := windowsStore(t)
	if err := os.Mkdir(s.Dir, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, stateFile), []byte(`{"format":1,"revoked":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Trusted(); err == nil || !strings.Contains(err.Error(), "cannot be trusted") {
		t.Fatalf("err = %v", err)
	}
	b, _ := revokeBundle(t, root, 1)
	if _, _, _, err := s.Apply(b); err == nil {
		t.Fatal("a bundle was recorded into a directory other users can write")
	}
}
