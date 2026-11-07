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
	b, err := release.SignBundle(root, release.Bundle{Chain: chainOf(st), Serial: serial, Issued: time.Now(), Statements: st})
	if err != nil {
		t.Fatal(err)
	}
	return b.Marshal()
}

func chainOf(st []release.Statement) string {
	for _, s := range st {
		if s.Op == release.OpEndorse {
			return s.Track
		}
	}
	return release.TrackRelease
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
	first := bundle(t, rootSeed, 3, release.Statement{Op: release.OpRevoke, Key: stolen})
	_, serial, changed, err := s.Apply(first)
	if err != nil || !changed || serial != 3 {
		t.Fatalf("serial=%d changed=%v err=%v", serial, changed, err)
	}
	for p, want := range map[string]os.FileMode{s.Dir: 0o700, filepath.Join(s.Dir, stateFile): 0o600} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s mode %v, want %v (%v)", p, info.Mode().Perm(), want, err)
		}
	}
	if _, _, changed, err := s.Apply(first); err != nil || changed {
		t.Fatalf("same bundle: changed=%v err=%v", changed, err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 3)); err == nil || !strings.Contains(err.Error(), "differs") {
		t.Fatalf("a different bundle at the same serial: %v", err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 2)); !errors.Is(err, release.ErrStaleBundle) {
		t.Fatalf("older serial: %v", err)
	}
	st, err := s.Load()
	if err != nil || st.Serial(release.TrackRelease) != 3 || len(st.Revoked) != 1 || st.Revoked[0] != stolen {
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
	if _, _, _, err := s.Apply(bundle(t, otherSeed, 1)); err == nil {
		t.Fatal("bundle from another root accepted")
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Fatal("state written for a refused bundle")
	}
}

func TestUntrustedStateFailsClosed(t *testing.T) {
	rootSeed, rootPub := key(t)
	s := store(t, rootPub)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 1)); err != nil {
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

func TestFreshHelperGetsEarlierRevocationsFromACumulativeBundle(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, stolen := key(t)
	_, fresh := key(t)
	b1, err := release.ParseBundle(bundle(t, rootSeed, 1, release.Statement{Op: release.OpRevoke, Key: stolen}))
	if err != nil {
		t.Fatal(err)
	}
	next, err := release.Extend(b1.Statements, []release.Statement{{Op: release.OpEndorse, Track: release.TrackRelease, Key: fresh}})
	if err != nil {
		t.Fatal(err)
	}
	s := store(t, rootPub)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 2, next...)); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load()
	if err != nil || len(st.Revoked) != 1 || st.Revoked[0] != stolen || len(st.Endorsed) != 1 || st.Endorsed[0].Root != rootPub {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestLastFetchIsPersisted(t *testing.T) {
	_, rootPub := key(t)
	s := store(t, rootPub)
	if !s.LastFetch().IsZero() {
		t.Fatal("fresh store has a fetch time")
	}
	now := time.Now().Truncate(time.Second)
	if err := s.MarkFetched(now); err != nil {
		t.Fatal(err)
	}
	if got := s.LastFetch(); !got.Equal(now) {
		t.Fatalf("last fetch %v, want %v", got, now)
	}
	if err := os.Chmod(filepath.Join(s.Dir, lastFetchFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if !s.LastFetch().IsZero() {
		t.Fatal("a group-readable fetch record was trusted")
	}
}

func TestFetchRefusesARedirectToHTTP(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("patchmon-keys-v1\n"))
	}))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/keys", http.StatusFound)
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), srv.Client(), srv.URL); err == nil || !strings.Contains(err.Error(), "non-https") {
		t.Fatalf("err = %v", err)
	}
}

func TestReleaseBuildRefusesAnEdgeBundleWithoutAdvancingTheSerial(t *testing.T) {
	if release.EdgeKeysBuild() || release.PreviewKeysBuild() {
		t.Skip("edge or preview build")
	}
	rootSeed, rootPub := key(t)
	_, edge := key(t)
	s := store(t, rootPub)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 9, release.Statement{Op: release.OpEndorse, Track: release.TrackEdge, Key: edge})); err == nil {
		t.Fatal("a release build applied an edge bundle")
	}
	if st, err := s.Load(); err != nil || st.Serial(release.TrackRelease) != 1 {
		t.Fatalf("state %+v %v", st, err)
	}
}

func TestResetStateStartsFromTheBuiltInBundle(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, stolen := key(t)
	old := bundle(t, rootSeed, 1, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: stolen})
	builtIn := bundle(t, rootSeed, 2, release.Statement{Op: release.OpRevoke, Key: stolen})
	s := store(t, rootPub)
	s.Embedded = func() []byte { return builtIn }
	if _, _, _, err := s.Apply(old); !errors.Is(err, release.ErrStaleBundle) {
		t.Fatalf("an older bundle was replayed onto a fresh helper: %v", err)
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[stolen] {
		t.Fatalf("trust %+v %v", tr, err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 3, release.Statement{Op: release.OpRevoke, Key: stolen})); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(s.Dir, stateFile)); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load()
	if err != nil || st.Serial(release.TrackRelease) != 2 || len(st.Revoked) != 1 {
		t.Fatalf("state after reset %+v %v", st, err)
	}
	s.Embedded = func() []byte { return []byte("not a bundle\n") }
	if _, err := s.Trusted(); err == nil {
		t.Fatal("a broken built-in bundle was trusted")
	}
}

func TestBuiltInBundleIsSavedSoADowngradeKeepsIt(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, stolen := key(t)
	s := store(t, rootPub)
	s.Embedded = func() []byte { return bundle(t, rootSeed, 4, release.Statement{Op: release.OpRevoke, Key: stolen}) }
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	s.Embedded = func() []byte { return nil }
	st, err := s.Load()
	if err != nil || st.Serial(release.TrackRelease) != 4 || len(st.Revoked) != 1 || st.Revoked[0] != stolen {
		t.Fatalf("after a downgrade: %+v %v", st, err)
	}
}
