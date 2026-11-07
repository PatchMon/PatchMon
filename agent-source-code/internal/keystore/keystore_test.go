//go:build !windows

package keystore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/release"
)

func key(t *testing.T) ([]byte, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return priv.Seed(), release.EncodePublicKey(pub)
}

func bundle(t *testing.T, root []byte, serial uint64, st ...release.Statement) []byte {
	t.Helper()
	b, err := release.SignBundle(root, release.Bundle{Serial: serial, Issued: time.Now(), Statements: st})
	if err != nil {
		t.Fatal(err)
	}
	return b.Marshal()
}

func store(t *testing.T, rootPub string) Store {
	t.Helper()
	pk, _ := release.ParsePublicKey(rootPub)
	return Store{Dir: filepath.Join(t.TempDir(), "helper"), UID: os.Getuid(), Roots: func() []ed25519.PublicKey { return []ed25519.PublicKey{pk} }}
}

func TestApplyPersistsAndRefusesRollback(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, stolen := key(t)
	s := store(t, rootPub)
	serial, changed, err := s.Apply(bundle(t, rootSeed, 3, release.Statement{Op: release.OpRevoke, Key: stolen}))
	if err != nil || !changed || serial != 3 {
		t.Fatalf("serial=%d changed=%v err=%v", serial, changed, err)
	}
	for p, want := range map[string]os.FileMode{s.Dir: 0o700, filepath.Join(s.Dir, stateFile): 0o600} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s mode %v, want %v (%v)", p, info.Mode().Perm(), want, err)
		}
	}
	if _, changed, err := s.Apply(bundle(t, rootSeed, 3)); err != nil || changed {
		t.Fatalf("same serial: changed=%v err=%v", changed, err)
	}
	if _, _, err := s.Apply(bundle(t, rootSeed, 2)); !errors.Is(err, release.ErrStaleBundle) {
		t.Fatalf("older serial: %v", err)
	}
	st, err := s.Load()
	if err != nil || st.Serial != 3 || len(st.Revoked) != 1 || st.Revoked[0] != stolen {
		t.Fatalf("state %+v %v", st, err)
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[stolen] {
		t.Fatalf("trust %+v %v", tr, err)
	}
}

func TestApplyRefusesABundleFromAnotherRoot(t *testing.T) {
	_, rootPub := key(t)
	otherSeed, _ := key(t)
	s := store(t, rootPub)
	if _, _, err := s.Apply(bundle(t, otherSeed, 1)); err == nil {
		t.Fatal("bundle from another root accepted")
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Fatal("state written for a refused bundle")
	}
}

func TestUntrustedStateFailsClosed(t *testing.T) {
	rootSeed, rootPub := key(t)
	s := store(t, rootPub)
	if _, _, err := s.Apply(bundle(t, rootSeed, 1)); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(s.Dir, stateFile)
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Trusted(); err == nil {
		t.Fatal("group-readable state trusted")
	}
	_ = os.Chmod(p, 0o600)
	if err := os.Chmod(s.Dir, 0o770); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Trusted(); err == nil {
		t.Fatal("group-writable state directory trusted")
	}
	_ = os.Chmod(s.Dir, 0o700)
	wrong := s
	wrong.UID = os.Getuid() + 1
	if _, err := wrong.Trusted(); err == nil || !strings.Contains(err.Error(), "not owned") {
		t.Fatalf("state owned by another user: %v", err)
	}
	if err := os.WriteFile(p, []byte(`{"serial":1,"extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Trusted(); err == nil {
		t.Fatal("state with unknown fields trusted")
	}
}

func TestFetchNeedsHTTPSAndCapsSize(t *testing.T) {
	if _, err := Fetch(context.Background(), http.DefaultClient, "http://example.invalid/keys"); err == nil {
		t.Fatal("plain http accepted")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", release.MaxBundleBytes+1)))
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL); err == nil {
		t.Fatal("oversized bundle accepted")
	}
}
