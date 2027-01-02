package release

import (
	"errors"
	"strings"
	"testing"
)

func TestEmbeddedBundleVerifiesAsAReleaseBundle(t *testing.T) {
	data := EmbeddedBundle()
	if len(data) == 0 {
		return
	}
	b, err := ParseBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyRoot(parseKeys(rootKeyList)); err != nil {
		t.Fatal(err)
	}
	if err := b.ReleaseSafe(); err != nil {
		t.Fatal(err)
	}
}

func TestFloorStopsAReplayOnAFreshState(t *testing.T) {
	rootSeed, _ := newKey(t)
	roots := parseKeys([]string{EncodePublicKey(rootOf(rootSeed))})
	_, k := newKey(t)
	old, _ := ParseBundle(signedBundle(t, rootSeed, 3, Statement{Op: OpEndorse, Track: TrackRelease, Key: k}))
	floor := signedBundle(t, rootSeed, 4, Statement{Op: OpRevoke, Key: k})

	st, skipped, err := KeyState{}.WithFloor(floor, roots)
	if err != nil || skipped != nil || st.Serial(TrackRelease, rootOf(rootSeed)) != 4 || len(st.Revoked) != 1 {
		t.Fatalf("floor: %+v %v", st, err)
	}
	if _, err := st.Apply(old, rootOf(rootSeed), roots); !errors.Is(err, ErrStaleBundle) {
		t.Fatalf("an older bundle replayed onto a fresh state: %v", err)
	}
	if again, _, err := (KeyState{}).WithFloor(nil, roots); err != nil || again.Serial(TrackRelease, rootOf(rootSeed)) != 0 {
		t.Fatalf("empty floor: %+v %v", again, err)
	}
	ahead := KeyState{Chains: []ChainState{{Chain: TrackRelease, Root: EncodePublicKey(rootOf(rootSeed)), Serial: 9, Digest: strings.Repeat("0", 64)}}}
	if got, skipped, err := ahead.WithFloor(floor, roots); err != nil || skipped != nil || got.Serial(TrackRelease, rootOf(rootSeed)) != 9 {
		t.Fatalf("floor below the state: %+v %v", got, err)
	}
	_, otherRoot := newKey(t)
	if _, _, err := (KeyState{}).WithFloor(floor, parseKeys([]string{otherRoot})); err == nil {
		t.Fatal("a floor from another root was accepted")
	}
}

func TestAConflictingFloorMergesItsRevocationsAndSaysWhy(t *testing.T) {
	rootSeed, _ := newKey(t)
	roots := parseKeys([]string{EncodePublicKey(rootOf(rootSeed))})
	_, k := newKey(t)
	accepted, _ := ParseBundle(signedBundle(t, rootSeed, 4, Statement{Op: OpEndorse, Track: TrackRelease, Key: k}))
	st, err := KeyState{}.Apply(accepted, rootOf(rootSeed), roots)
	if err != nil {
		t.Fatal(err)
	}
	got, skipped, err := st.WithFloor(signedBundle(t, rootSeed, 4, Statement{Op: OpRevoke, Key: k}), roots)
	if err != nil || !errors.Is(skipped, ErrConflictingBundle) || len(got.Revoked) != 1 || got.Revoked[0] != k {
		t.Fatalf("%+v skipped=%v err=%v", got, skipped, err)
	}
	if _, skipped, err := got.WithFloor(signedBundle(t, rootSeed, 3, Statement{Op: OpRevoke, Key: k}), roots); err != nil || skipped != nil {
		t.Fatalf("a stale floor: skipped=%v err=%v", skipped, err)
	}
}
