//go:build !windows

package keystore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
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

func pub(t *testing.T, k string) ed25519.PublicKey {
	t.Helper()
	p, err := release.ParsePublicKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return p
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
	if err != nil || st.Serial(release.TrackRelease, pub(t, rootPub)) != 3 || len(st.Revoked) != 1 || st.Revoked[0] != stolen {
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
	for _, body := range []string{`{"revoked":"x"}`, `{"revoked":[]} {}`, `{"revoked":[`} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Trusted(); err == nil {
			t.Fatalf("malformed state %s trusted", body)
		}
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
	if st, err := s.Load(); err != nil || st.Serial(release.TrackRelease, pub(t, rootPub)) != 1 {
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
	if err != nil || st.Serial(release.TrackRelease, pub(t, rootPub)) != 2 || len(st.Revoked) != 1 {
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
	if err != nil || st.Serial(release.TrackRelease, pub(t, rootPub)) != 4 || len(st.Revoked) != 1 || st.Revoked[0] != stolen {
		t.Fatalf("after a downgrade: %+v %v", st, err)
	}
}

func writeState(t *testing.T, s Store, body string) {
	t.Helper()
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, stateFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOlderStateFormatsAreUpgraded(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, revoked := key(t)
	_, endorsed := key(t)
	for name, body := range map[string]string{
		"single serial": `{"serial":7,"revoked":["` + revoked + `"],"endorsed":[{"track":"release","key":"` + endorsed + `","root":"` + rootPub + `"}]}`,
		"chain map":     `{"chains":{"release":{"serial":3,"digest":"` + strings.Repeat("a", 64) + `"}},"revoked":["` + revoked + `"],"endorsed":[{"track":"release","key":"` + endorsed + `","root":"` + rootPub + `"}]}`,
	} {
		s := store(t, rootPub)
		writeState(t, s, body)
		st, err := s.Load()
		wantChains := map[string]int{"single serial": 0, "chain map": 1}[name]
		if err != nil || len(st.Chains) != wantChains || len(st.Revoked) != 1 || st.Revoked[0] != revoked || len(st.Endorsed) != 1 {
			t.Fatalf("%s: %+v %v", name, st, err)
		}
		if wantChains == 1 && (st.Chains[0].Root != rootPub || st.Serial(release.TrackRelease, pub(t, rootPub)) != 3) {
			t.Fatalf("%s: the chain serial was not kept for the compiled root: %+v", name, st.Chains)
		}
		data, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
		if err != nil || strings.Contains(string(data), `"serial":7`) || strings.Contains(string(data), `"chains":{`) || !strings.Contains(string(data), revoked) {
			t.Fatalf("%s: not re-saved in the current format: %s %v", name, data, err)
		}
		if tr, err := s.Trusted(); err != nil || !tr.Revoked[revoked] {
			t.Fatalf("%s: trust %v", name, err)
		}
	}
	s := store(t, rootPub)
	writeState(t, s, `{"chains":{"release":{"serial":3,"digest":"`+strings.Repeat("a", 64)+`"}},"revoked":[],"endorsed":[]}`)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 2)); !errors.Is(err, release.ErrStaleBundle) {
		t.Fatalf("an older bundle after upgrading a chain map: %v", err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 3)); !errors.Is(err, release.ErrConflictingBundle) {
		t.Fatalf("a different bundle at the kept serial: %v", err)
	}
	s = store(t, rootPub)
	writeState(t, s, `{"serial":1,"chains":[],"revoked":[],"endorsed":[]}`)
	if _, err := s.Load(); err == nil {
		t.Fatal("a state mixing both formats was accepted")
	}
}

func TestChainEntriesAreValidated(t *testing.T) {
	_, rootPub := key(t)
	for name, entry := range map[string]string{
		"digest not hex": `{"chain":"release","root":"` + rootPub + `","serial":1,"digest":"` + strings.Repeat("z", 64) + `"}`,
		"short digest":   `{"chain":"release","root":"` + rootPub + `","serial":1,"digest":"abcd"}`,
		"bad root":       `{"chain":"release","root":"x","serial":1,"digest":"` + strings.Repeat("a", 64) + `"}`,
		"unknown chain":  `{"chain":"nightly","root":"` + rootPub + `","serial":1,"digest":"` + strings.Repeat("a", 64) + `"}`,
	} {
		s := store(t, rootPub)
		writeState(t, s, `{"chains":[`+entry+`],"revoked":[],"endorsed":[]}`)
		if _, err := s.Load(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRotatedRootStartsAtSerialOne(t *testing.T) {
	oldSeed, oldPub := key(t)
	newSeed, newPub := key(t)
	_, stolen := key(t)
	s := store(t, oldPub)
	if _, _, _, err := s.Apply(bundle(t, oldSeed, ^uint64(0), release.Statement{Op: release.OpRevoke, Key: stolen})); err != nil {
		t.Fatal(err)
	}
	s.Roots = func() []ed25519.PublicKey { return []ed25519.PublicKey{pub(t, newPub)} }
	if _, serial, changed, err := s.Apply(bundle(t, newSeed, 1)); err != nil || !changed || serial != 1 {
		t.Fatalf("first bundle from the new root: serial=%d changed=%v err=%v", serial, changed, err)
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[stolen] {
		t.Fatalf("a revocation from the removed root was lost: %v", err)
	}
}

func TestConflictingBuiltInBundleStillAppliesItsRevocations(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, k := key(t)
	_, other := key(t)
	s := store(t, rootPub)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 2, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: k})); err != nil {
		t.Fatal(err)
	}
	s.Embedded = func() []byte {
		return bundle(t, rootSeed, 2, release.Statement{Op: release.OpRevoke, Key: k}, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: other})
	}
	if _, skipped, err := s.LoadReport(); err != nil || !errors.Is(skipped, release.ErrConflictingBundle) {
		t.Fatalf("the conflict was not reported: skipped=%v err=%v", skipped, err)
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[k] {
		t.Fatalf("trust %+v %v", tr.Revoked, err)
	}
	for _, p := range tr.Release {
		if e := release.EncodePublicKey(p); e == k || e == other {
			t.Fatalf("an endorsement from the conflicting bundle or a revoked key is trusted: %s", e)
		}
	}
	s.Embedded = func() []byte { return nil }
	if tr, err := s.Trusted(); err != nil || !tr.Revoked[k] {
		t.Fatalf("the merged revocation was not saved: %v", err)
	}
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 3, release.Statement{Op: release.OpRevoke, Key: k})); err != nil {
		t.Fatalf("the next bundle after a conflict: %v", err)
	}
}

func TestStateFromAnotherVersionLoadsAndOrdersRootsByTheBuild(t *testing.T) {
	r1Seed, r1 := key(t)
	r2Seed, r2 := key(t)
	_, k := key(t)
	s := store(t, r1)
	s.Roots = func() []ed25519.PublicKey { return []ed25519.PublicKey{pub(t, r1), pub(t, r2)} }
	digest := strings.Repeat("a", 64)
	writeState(t, s, `{"chains":[{"chain":"release","root":"`+r1+`","serial":5,"digest":"`+digest+`","first_seen":2},`+
		`{"chain":"release","root":"`+r2+`","serial":1,"digest":"`+digest+`","first_seen":1}],"revoked":[],`+
		`"endorsed":[{"track":"release","key":"`+k+`","min_version":"2.0.0","root":"`+r1+`"}],"format_note":"newer"}`)
	if _, err := s.Load(); err != nil {
		t.Fatalf("a state with fields this release does not know: %v", err)
	}
	raise := release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: k, MinVersion: "2.1.0"}
	if _, _, _, err := s.Apply(bundle(t, r2Seed, 2, raise)); err != nil {
		t.Fatalf("the later root in the build's list taking over an endorsement: %v", err)
	}
	if _, _, _, err := s.Apply(bundle(t, r1Seed, 6, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: k, MinVersion: "2.2.0"})); err != nil {
		t.Fatalf("the earlier root's bundle: %v", err)
	}
	tr, err := s.Trusted()
	if err != nil || tr.MinVersion[release.TrackRelease+" "+k] != "2.1.0" {
		t.Fatalf("trust %+v %v", tr.MinVersion, err)
	}
}

func TestStateFromANewerFormatTakesOnlyRevocations(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, revoked := key(t)
	_, floorRevoked := key(t)
	_, endorsed := key(t)
	_, sent := key(t)
	_, newKey := key(t)
	s := store(t, rootPub)
	writeState(t, s, `{"format":99,"chains":[],"revoked":["`+revoked+`"],"endorsed":[{"track":"release","key":"`+endorsed+`","root":"`+rootPub+`"}],"something_new":{"nested":[1,"two"]}}`)
	s.Embedded = func() []byte {
		return bundle(t, rootSeed, 1, release.Statement{Op: release.OpRevoke, Key: floorRevoked})
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[revoked] || !tr.Revoked[floorRevoked] {
		t.Fatalf("trust %+v %v", tr.Revoked, err)
	}
	if !s.WrittenByNewerRelease() {
		t.Fatal("a newer format was not reported")
	}
	_, serial, changed, err := s.Apply(bundle(t, rootSeed, 2, release.Statement{Op: release.OpRevoke, Key: endorsed}, release.Statement{Op: release.OpRevoke, Key: sent}, release.Statement{Op: release.OpEndorse, Track: release.TrackRelease, Key: newKey}))
	if !errors.Is(err, ErrNewerState) || !changed || serial != 1 {
		t.Fatalf("serial=%d changed=%v err=%v", serial, changed, err)
	}
	s.Embedded = func() []byte { return nil }
	tr, err = s.Trusted()
	if err != nil || !tr.Revoked[endorsed] || !tr.Revoked[sent] || !tr.Revoked[floorRevoked] || !tr.Revoked[revoked] {
		t.Fatalf("a revocation sent to a rolled-back host was not kept: %+v %v", tr.Revoked, err)
	}
	for _, p := range tr.Release {
		if release.EncodePublicKey(p) == newKey {
			t.Fatal("an endorsement was recorded over a newer state")
		}
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["format"] != float64(99) || !reflect.DeepEqual(got["something_new"], map[string]any{"nested": []any{float64(1), "two"}}) ||
		!reflect.DeepEqual(got["chains"], []any{}) || len(got["endorsed"].([]any)) != 1 || len(got["revoked"].([]any)) != 4 {
		t.Fatalf("the newer state was not kept as written apart from its revocations: %s", data)
	}
	if _, _, changed, err := s.Apply(bundle(t, rootSeed, 2, release.Statement{Op: release.OpRevoke, Key: sent})); !errors.Is(err, ErrNewerState) || changed {
		t.Fatalf("a bundle with nothing new: changed=%v err=%v", changed, err)
	}
}

func TestStateWithoutAFormatIsRewrittenWithOne(t *testing.T) {
	_, rootPub := key(t)
	_, revoked := key(t)
	s := store(t, rootPub)
	writeState(t, s, `{"chains":[],"revoked":["`+revoked+`"],"endorsed":[]}`)
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
	if err != nil || !strings.HasPrefix(string(data), `{"format":1,`) || !strings.Contains(string(data), revoked) {
		t.Fatalf("saved %s %v", data, err)
	}
}

func TestStateIsSavedWithItsFormat(t *testing.T) {
	rootSeed, rootPub := key(t)
	s := store(t, rootPub)
	if _, _, _, err := s.Apply(bundle(t, rootSeed, 1)); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
	if err != nil || !strings.HasPrefix(string(data), `{"format":1,`) {
		t.Fatalf("saved %s %v", data, err)
	}
	if s.WrittenByNewerRelease() {
		t.Fatal("the current format was reported as newer")
	}
}

func TestNewerStateWithACaseVariantRevokedFieldFailsClosed(t *testing.T) {
	_, rootPub := key(t)
	_, revoked := key(t)
	s := store(t, rootPub)
	body := `{"format":99,"chains":[],"REVOKED":["` + revoked + `"]}`
	writeState(t, s, body)
	if _, err := s.Trusted(); err == nil {
		t.Fatal("a state whose revocations sit under a case variant of revoked was trusted")
	}
	data, err := os.ReadFile(filepath.Join(s.Dir, stateFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != body {
		t.Fatalf("the state was rewritten: %s", data)
	}
}

func TestNewerStateReportsNoChangeWhenTheFloorAlreadyRecordedTheRevocation(t *testing.T) {
	rootSeed, rootPub := key(t)
	_, revoked := key(t)
	s := store(t, rootPub)
	writeState(t, s, `{"format":99,"chains":[],"revoked":[]}`)
	s.Embedded = func() []byte {
		return bundle(t, rootSeed, 1, release.Statement{Op: release.OpRevoke, Key: revoked})
	}
	_, _, changed, err := s.Apply(bundle(t, rootSeed, 2, release.Statement{Op: release.OpRevoke, Key: revoked}))
	if !errors.Is(err, ErrNewerState) || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	tr, err := s.Trusted()
	if err != nil || !tr.Revoked[revoked] {
		t.Fatalf("trust %+v %v", tr.Revoked, err)
	}
}
