package release

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

func newKey(t *testing.T) ([]byte, string) {
	t.Helper()
	seed, pub := testKey(t)
	return seed, EncodePublicKey(pub)
}

func signedBundle(t *testing.T, root []byte, serial uint64, st ...Statement) []byte {
	t.Helper()
	b, err := SignBundle(root, Bundle{Chain: chainOf(st), Serial: serial, Issued: time.Unix(1_800_000_000, 0), Statements: st})
	if err != nil {
		t.Fatal(err)
	}
	return b.Marshal()
}

func chainOf(st []Statement) string {
	for _, s := range st {
		if s.Op == OpEndorse {
			return s.Track
		}
	}
	return TrackRelease
}

func agentSig(t *testing.T, seed []byte, version string) Signature {
	t.Helper()
	sum := sha256.Sum256([]byte("binary " + version))
	s, err := Sign(seed, TrackRelease, "linux", "amd64", version, hex.EncodeToString(sum[:]))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBundleRoundTripAndRootCheck(t *testing.T) {
	rootSeed, rootPub := newKey(t)
	_, other := newKey(t)
	_, newRel := newKey(t)
	data := signedBundle(t, rootSeed, 1, Statement{Op: OpEndorse, Track: TrackRelease, Key: newRel, MinVersion: "2.3.0"}, Statement{Op: OpRevoke, Key: other})
	b, err := ParseBundle(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyRoot(parseKeys([]string{rootPub})); err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyRoot(parseKeys([]string{other})); err == nil {
		t.Fatal("bundle verified against the wrong root key")
	}
	if err := b.VerifyRoot(nil); err == nil {
		t.Fatal("bundle verified with no root keys")
	}
	tampered := strings.Replace(string(data), "revoke "+other, "revoke "+newRel, 1)
	if tb, err := ParseBundle([]byte(tampered)); err == nil {
		if err := tb.VerifyRoot(parseKeys([]string{rootPub})); err == nil {
			t.Fatal("tampered bundle verified")
		}
	}
}

func TestBundleWrongDomainFails(t *testing.T) {
	rootSeed, rootPub := newKey(t)
	_, k := newKey(t)
	b := Bundle{Chain: TrackRelease, Serial: 3, Issued: time.Unix(1_800_000_000, 0).UTC(), Statements: []Statement{{Op: OpRevoke, Key: k}}}
	b.Sig = ed25519.Sign(ed25519.NewKeyFromSeed(rootSeed), append([]byte("patchmon-keys-v1\ncommunity\n"), b.body()...))
	parsed, err := ParseBundle(b.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if err := parsed.VerifyRoot(parseKeys([]string{rootPub})); err == nil {
		t.Fatal("a bundle signed for another channel verified")
	}
	agent := agentSig(t, rootSeed, "1.0.0")
	if err := agent.Verify(Trust{Release: parseKeys([]string{rootPub})}); err != nil {
		t.Fatal(err)
	}
	b.Sig = agent.Sig
	if parsed, err := ParseBundle(b.Marshal()); err == nil && parsed.VerifyRoot(parseKeys([]string{rootPub})) == nil {
		t.Fatal("an agent signature verified as a key bundle")
	}
}

func TestParseBundleRefusesMalformed(t *testing.T) {
	rootSeed, _ := newKey(t)
	_, k := newKey(t)
	good := string(signedBundle(t, rootSeed, 2, Statement{Op: OpRevoke, Key: k}))
	cases := map[string]string{
		"unknown statement":     strings.Replace(good, "revoke "+k, "trust "+k, 1),
		"endorse unknown track": strings.Replace(good, "revoke "+k, "endorse nightly "+k, 1),
		"extra space":           strings.Replace(good, "revoke ", "revoke  ", 1),
		"no newline":            strings.TrimSuffix(good, "\n"),
		"serial zero":           strings.Replace(good, "serial: 2", "serial: 0", 1),
		"serial padded":         strings.Replace(good, "serial: 2", "serial: 02", 1),
		"bad key":               strings.Replace(good, "revoke "+k, "revoke abc", 1),
		"old header":            strings.Replace(good, "patchmon-keys-v2", "patchmon-keys-v1", 1),
		"no chain":              strings.Replace(good, "chain: release\n", "", 1),
		"unknown chain":         strings.Replace(good, "chain: release", "chain: nightly", 1),
		"duplicate key":         strings.Replace(good, "revoke "+k+"\n", "revoke "+k+"\nrevoke "+k+"\n", 1),
		"too large":             good + strings.Repeat("x", MaxBundleBytes),
	}
	for name, data := range cases {
		if _, err := ParseBundle([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestKeyStateRefusesRollbackAndReendorsement(t *testing.T) {
	rootSeed, _ := newKey(t)
	_, stolen := newKey(t)
	b5, _ := ParseBundle(signedBundle(t, rootSeed, 5, Statement{Op: OpRevoke, Key: stolen}))
	st, err := KeyState{}.Apply(b5, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil {
		t.Fatal(err)
	}
	b4, _ := ParseBundle(signedBundle(t, rootSeed, 4))
	if _, err := st.Apply(b4, rootOf(rootSeed), rootsOf(rootSeed)); !errors.Is(err, ErrStaleBundle) {
		t.Fatalf("older serial: %v", err)
	}
	if _, err := st.Apply(b5, rootOf(rootSeed), rootsOf(rootSeed)); !errors.Is(err, ErrSameBundle) {
		t.Fatalf("same bundle: %v", err)
	}
	other5, _ := ParseBundle(signedBundle(t, rootSeed, 5))
	if _, err := st.Apply(other5, rootOf(rootSeed), rootsOf(rootSeed)); err == nil || errors.Is(err, ErrSameBundle) || errors.Is(err, ErrStaleBundle) {
		t.Fatalf("a different bundle at the accepted serial: %v", err)
	}
	b6, _ := ParseBundle(signedBundle(t, rootSeed, 6, Statement{Op: OpEndorse, Track: TrackRelease, Key: stolen}))
	st6, err := st.Apply(b6, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil || len(st6.Endorsed) != 0 || len(st6.Revoked) != 1 {
		t.Fatalf("a revoked key was endorsed again: %+v %v", st6, err)
	}
	b7, _ := ParseBundle(signedBundle(t, rootSeed, 7))
	st7, err := st6.Apply(b7, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil || len(st7.Revoked) != 1 || st7.Revoked[0] != stolen {
		t.Fatalf("revocation not kept: %+v %v", st7, err)
	}
}

func TestRevokedKeyIsRefusedAtAnyVersion(t *testing.T) {
	rootSeed, rootPub := newKey(t)
	withRoot(t, rootPub)
	oldSeed, oldPub := newKey(t)
	newSeed, newPub := newKey(t)
	base := Trust{Release: parseKeys([]string{oldPub})}
	if err := agentSig(t, oldSeed, "2.0.0").Verify(base); err != nil {
		t.Fatal(err)
	}
	b, _ := ParseBundle(signedBundle(t, rootSeed, 1,
		Statement{Op: OpRevoke, Key: oldPub},
		Statement{Op: OpEndorse, Track: TrackRelease, Key: newPub, MinVersion: "2.1.0"}))
	st, err := KeyState{}.Apply(b, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil {
		t.Fatal(err)
	}
	tr := base.With(st)
	for _, v := range []string{"2.0.0", "99.0.0"} {
		if err := agentSig(t, oldSeed, v).Verify(tr); err == nil || !strings.Contains(err.Error(), "revoked") {
			t.Fatalf("revoked key at %s: %v", v, err)
		}
	}
	if err := agentSig(t, newSeed, "2.1.0").Verify(tr); err != nil {
		t.Fatalf("endorsed key: %v", err)
	}
	if err := agentSig(t, newSeed, "2.0.9").Verify(tr); err == nil {
		t.Fatal("endorsed key verified below its minimum version")
	}
	if err := agentSig(t, newSeed, "2.1.0").Verify(base); err == nil {
		t.Fatal("an unendorsed key verified")
	}
	ssg, err := SignSSG(oldSeed, TrackRelease, "ssg-rhel9-ds.xml", "0.1.90", strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := ssg.Verify(tr); err == nil {
		t.Fatal("SCAP content signed with a revoked key verified")
	}
	ssgNew, _ := SignSSG(newSeed, TrackRelease, "ssg-rhel9-ds.xml", "0.1.90", strings.Repeat("a", 64))
	if err := ssgNew.Verify(tr); err != nil {
		t.Fatalf("SCAP content signed with the endorsed key: %v", err)
	}
}

func TestBundleMayNotNameARootKey(t *testing.T) {
	rootSeed, rootPub := newKey(t)
	prev := rootKeyList
	t.Cleanup(func() { rootKeyList = prev })
	rootKeyList = []string{rootPub}
	if _, err := SignBundle(rootSeed, Bundle{Chain: TrackRelease, Serial: 1, Statements: []Statement{{Op: OpRevoke, Key: rootPub}}}); err == nil {
		t.Fatal("a bundle revoked a root key")
	}
}

func rootOf(seed []byte) ed25519.PublicKey {
	return ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
}

func rootsOf(seeds ...[]byte) []ed25519.PublicKey {
	out := make([]ed25519.PublicKey, 0, len(seeds))
	for _, s := range seeds {
		out = append(out, rootOf(s))
	}
	return out
}

func withRoot(t *testing.T, pub string) {
	t.Helper()
	prev := rootKeyList
	t.Cleanup(func() { rootKeyList = prev })
	rootKeyList = []string{pub}
}

func TestReleaseBuildRefusesEdgeAndPreviewBundles(t *testing.T) {
	if EdgeKeysBuild() || PreviewKeysBuild() {
		t.Skip("edge or preview build")
	}
	rootSeed, rootPub := newKey(t)
	withRoot(t, rootPub)
	edgeSeed, edgePub := newKey(t)
	for _, track := range []string{TrackEdge, TrackPreview} {
		b, _ := ParseBundle(signedBundle(t, rootSeed, 5, Statement{Op: OpEndorse, Track: track, Key: edgePub}))
		if err := b.ReleaseSafe(); err == nil {
			t.Fatalf("a bundle endorsing a %s key passed the release check", track)
		}
		if _, err := (KeyState{}).Apply(b, rootOf(rootSeed), rootsOf(rootSeed)); err == nil {
			t.Fatalf("a release build applied a bundle endorsing a %s key", track)
		}
	}
	tr := Trusted().With(KeyState{Endorsed: []Endorsement{{Track: TrackEdge, Key: edgePub, Root: rootPub}}})
	sum := strings.Repeat("a", 64)
	edgeSig, err := Sign(edgeSeed, TrackEdge, "linux", "amd64", "9.0.0", sum)
	if err != nil {
		t.Fatal(err)
	}
	if err := edgeSig.Verify(tr); err == nil {
		t.Fatal("a release build accepted an edge-signed binary after an edge endorsement")
	}
	relSig, _ := Sign(edgeSeed, TrackRelease, "linux", "amd64", "9.0.0", sum)
	if err := relSig.Verify(tr); err == nil {
		t.Fatal("an edge endorsement made the key trusted for releases")
	}
}

func TestEdgeAndPreviewKeysCannotBeEndorsedForRelease(t *testing.T) {
	rootSeed, _ := newKey(t)
	for _, k := range []string{"HBkyVkMXIUtSOePt+5pF/CWZRYNNNBQ/xavuJ57Jsqc=", "p6YPKi2CcDR2XulRw6kFP1vAfl2heCuA3MeM9NS7dNA="} {
		if _, err := SignBundle(rootSeed, Bundle{Chain: TrackRelease, Serial: 1, Statements: []Statement{{Op: OpEndorse, Track: TrackRelease, Key: k}}}); err == nil {
			t.Fatalf("%s was endorsed for release", k)
		}
		if _, err := SignBundle(rootSeed, Bundle{Chain: TrackRelease, Serial: 1, Statements: []Statement{{Op: OpRevoke, Key: k}}}); err != nil {
			t.Fatalf("revoking %s: %v", k, err)
		}
	}
}

func TestEndorsementNeedsItsRootCompiledIn(t *testing.T) {
	rootSeed, rootPub := newKey(t)
	newSeed, newPub := newKey(t)
	_, otherRoot := newKey(t)
	b, _ := ParseBundle(signedBundle(t, rootSeed, 1, Statement{Op: OpEndorse, Track: TrackRelease, Key: newPub}, Statement{Op: OpRevoke, Key: otherRoot}))
	st, err := KeyState{}.Apply(b, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil || st.Endorsed[0].Root != rootPub {
		t.Fatalf("%+v %v", st, err)
	}
	sig := agentSig(t, newSeed, "3.0.0")
	withRoot(t, rootPub)
	if err := sig.Verify(Trust{}.With(st)); err != nil {
		t.Fatalf("endorsed key with its root compiled in: %v", err)
	}
	rootKeyList = []string{otherRoot}
	tr := Trust{}.With(st)
	if err := sig.Verify(tr); err == nil {
		t.Fatal("an endorsement survived its root being removed")
	}
	if !tr.Revoked[otherRoot] {
		t.Fatal("a revocation was dropped with the root")
	}
}

func TestAnySerialIsAcceptedAndStateSizeIsCapped(t *testing.T) {
	rootSeed, _ := newKey(t)
	for _, serial := range []uint64{1001, 1 << 40} {
		b, _ := ParseBundle(signedBundle(t, rootSeed, serial))
		if _, err := (KeyState{}).Apply(b, rootOf(rootSeed), rootsOf(rootSeed)); err != nil {
			t.Fatalf("fresh state refused serial %d: %v", serial, err)
		}
	}
	full := KeyState{}
	for i := 0; i < MaxStateEntries; i++ {
		_, k := newKey(t)
		full.Revoked = append(full.Revoked, k)
	}
	_, extra := newKey(t)
	more, _ := ParseBundle(signedBundle(t, rootSeed, 2, Statement{Op: OpRevoke, Key: extra}))
	if _, err := full.Apply(more, rootOf(rootSeed), rootsOf(rootSeed)); err == nil {
		t.Fatal("state grew past its cap")
	}
}

func TestExtendAndCoversKeepEveryStatement(t *testing.T) {
	rootSeed, _ := newKey(t)
	_, a := newKey(t)
	_, b := newKey(t)
	_, c := newKey(t)
	first := []Statement{{Op: OpEndorse, Track: TrackRelease, Key: a}, {Op: OpRevoke, Key: b}}
	b1, _ := ParseBundle(signedBundle(t, rootSeed, 1, first...))
	next, err := Extend(b1.Statements, []Statement{{Op: OpRevoke, Key: a}, {Op: OpEndorse, Track: TrackRelease, Key: c}})
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := ParseBundle(signedBundle(t, rootSeed, 2, next...))
	if err := b2.Covers(b1); err != nil {
		t.Fatal(err)
	}
	if _, err := Extend(next, []Statement{{Op: OpEndorse, Track: TrackRelease, Key: b}}); err == nil {
		t.Fatal("a revoked key was endorsed again")
	}
	dropped, _ := ParseBundle(signedBundle(t, rootSeed, 3, Statement{Op: OpEndorse, Track: TrackRelease, Key: c}))
	if err := dropped.Covers(b2); err == nil {
		t.Fatal("a bundle that drops revocations covered the previous one")
	}
	if err := b1.Covers(b2); err == nil {
		t.Fatal("an older bundle covered a newer one")
	}
	if err := b2.Covers(b2); err != nil {
		t.Fatalf("identical bundle: %v", err)
	}
}

func TestCoversAndExtendAgreeOnTrackAndMinVersion(t *testing.T) {
	rootSeed, _ := newKey(t)
	_, a := newKey(t)
	b1, _ := ParseBundle(signedBundle(t, rootSeed, 1, Statement{Op: OpEndorse, Track: TrackRelease, Key: a, MinVersion: "2.0.0"}))
	for _, s := range []Statement{
		{Op: OpEndorse, Track: TrackRelease, Key: a},
		{Op: OpEndorse, Track: TrackRelease, Key: a, MinVersion: "1.9.0"},
		{Op: OpEndorse, Track: TrackEdge, Key: a, MinVersion: "2.0.0"},
	} {
		if _, err := Extend(b1.Statements, []Statement{s}); err == nil {
			t.Fatalf("Extend accepted %+v", s)
		}
		next, _ := ParseBundle(signedBundle(t, rootSeed, 2, s))
		if err := next.Covers(b1); err == nil {
			t.Fatalf("Covers accepted %+v", s)
		}
	}
	raised := Statement{Op: OpEndorse, Track: TrackRelease, Key: a, MinVersion: "2.1.0"}
	got, err := Extend(b1.Statements, []Statement{raised})
	if err != nil {
		t.Fatal(err)
	}
	next, _ := ParseBundle(signedBundle(t, rootSeed, 2, got...))
	if err := next.Covers(b1); err != nil {
		t.Fatalf("raising the minimum version: %v", err)
	}
}

func TestChainIsSignedAndBindsTheTrack(t *testing.T) {
	rootSeed, _ := newKey(t)
	_, k := newKey(t)
	rel := signedBundle(t, rootSeed, 3, Statement{Op: OpRevoke, Key: k})
	moved, err := ParseBundle([]byte(strings.Replace(string(rel), "chain: release", "chain: edge", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if err := moved.VerifyRoot([]ed25519.PublicKey{rootOf(rootSeed)}); err == nil {
		t.Fatal("a release bundle verified after its chain was changed to edge")
	}
	for _, track := range []string{TrackRelease, TrackPreview} {
		if _, err := SignBundle(rootSeed, Bundle{Chain: TrackEdge, Serial: 1, Statements: []Statement{{Op: OpEndorse, Track: track, Key: k}}}); err == nil {
			t.Fatalf("an edge bundle endorsed a key for %s", track)
		}
	}
}

func TestReleaseBuildRefusesOtherChainsWithoutTouchingTheReleaseSerial(t *testing.T) {
	if EdgeKeysBuild() || PreviewKeysBuild() {
		t.Skip("edge or preview build")
	}
	rootSeed, _ := newKey(t)
	_, k := newKey(t)
	rel, _ := ParseBundle(signedBundle(t, rootSeed, 2))
	st, err := KeyState{}.Apply(rel, rootOf(rootSeed), rootsOf(rootSeed))
	if err != nil {
		t.Fatal(err)
	}
	for _, chain := range []string{TrackEdge, TrackPreview} {
		b, err := SignBundle(rootSeed, Bundle{Chain: chain, Serial: 900, Statements: []Statement{{Op: OpRevoke, Key: k}}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.Apply(b, rootOf(rootSeed), rootsOf(rootSeed)); err == nil {
			t.Fatalf("a release build applied a revoke-only %s-chain bundle", chain)
		}
	}
	next, _ := ParseBundle(signedBundle(t, rootSeed, 3))
	if _, err := st.Apply(next, rootOf(rootSeed), rootsOf(rootSeed)); err != nil {
		t.Fatalf("the next release bundle: %v", err)
	}
}

func TestCoversNeedsTheSameChainAndABoundedStep(t *testing.T) {
	rootSeed, _ := newKey(t)
	prev, _ := ParseBundle(signedBundle(t, rootSeed, 5))
	edge, _ := SignBundle(rootSeed, Bundle{Chain: TrackEdge, Serial: 6})
	if err := edge.Covers(prev); err == nil {
		t.Fatal("an edge bundle covered a release bundle")
	}
	far, _ := ParseBundle(signedBundle(t, rootSeed, 5+MaxSerialStep+1))
	if err := far.Covers(prev); err == nil {
		t.Fatal("a serial jump past the step covered the previous bundle")
	}
	near, _ := ParseBundle(signedBundle(t, rootSeed, 5+MaxSerialStep))
	if err := near.Covers(prev); err != nil {
		t.Fatalf("a serial jump at the step: %v", err)
	}
}

func TestANewRootStartsItsOwnSerialHistory(t *testing.T) {
	oldSeed, _ := newKey(t)
	newSeed, _ := newKey(t)
	_, stolen := newKey(t)
	for _, serial := range []uint64{900, ^uint64(0)} {
		old, _ := ParseBundle(signedBundle(t, oldSeed, serial, Statement{Op: OpRevoke, Key: stolen}))
		st, err := KeyState{}.Apply(old, rootOf(oldSeed), rootsOf(oldSeed, newSeed))
		if err != nil {
			t.Fatal(err)
		}
		first, _ := ParseBundle(signedBundle(t, newSeed, 1))
		next, err := st.Apply(first, rootOf(newSeed), rootsOf(oldSeed, newSeed))
		if err != nil {
			t.Fatalf("new root after the old one reached %d: %v", serial, err)
		}
		if next.Serial(TrackRelease, rootOf(newSeed)) != 1 || next.Serial(TrackRelease, rootOf(oldSeed)) != serial || len(next.Revoked) != 1 || next.Revoked[0] != stolen {
			t.Fatalf("state %+v", next)
		}
		replay, _ := ParseBundle(signedBundle(t, oldSeed, serial-1))
		if _, err := next.Apply(replay, rootOf(oldSeed), rootsOf(oldSeed, newSeed)); !errors.Is(err, ErrStaleBundle) {
			t.Fatalf("an older bundle from the old root: %v", err)
		}
	}
}

func TestCoversAcrossRootsKeepsStatementsButNotSerials(t *testing.T) {
	oldSeed, _ := newKey(t)
	newSeed, _ := newKey(t)
	_, k := newKey(t)
	prev, _ := ParseBundle(signedBundle(t, oldSeed, 500, Statement{Op: OpRevoke, Key: k}))
	kept, _ := ParseBundle(signedBundle(t, newSeed, 1, Statement{Op: OpRevoke, Key: k}))
	if err := kept.CoversAcrossRoots(prev); err != nil {
		t.Fatal(err)
	}
	if err := kept.Covers(prev); err == nil {
		t.Fatal("a same-root comparison accepted a lower serial")
	}
	dropped, _ := ParseBundle(signedBundle(t, newSeed, 1))
	if err := dropped.CoversAcrossRoots(prev); err == nil {
		t.Fatal("a new root's bundle dropped a revocation")
	}
}

func TestEndorsementsSurviveARotationReplay(t *testing.T) {
	r1, _ := newKey(t)
	r2, _ := newKey(t)
	_, k := newKey(t)
	endorse := func(seed []byte, serial uint64, floor string) Bundle {
		b, _ := ParseBundle(signedBundle(t, seed, serial, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: floor}))
		return b
	}
	st, err := KeyState{}.Apply(endorse(r2, 1, "2.0.0"), rootOf(r2), rootsOf(r1, r2))
	if err != nil {
		t.Fatal(err)
	}
	if next, err := st.Apply(endorse(r1, 1, ""), rootOf(r1), rootsOf(r1, r2)); err != nil || next.Endorsed[0].MinVersion != "2.0.0" || next.Endorsed[0].Root != EncodePublicKey(rootOf(r2)) {
		t.Fatalf("a replayed bundle from an older root lowered a minimum version: %+v %v", next.Endorsed, err)
	}

	st, err = KeyState{}.Apply(endorse(r1, 1, ""), rootOf(r1), rootsOf(r1, r2))
	if err != nil {
		t.Fatal(err)
	}
	if st, err = st.Apply(endorse(r2, 1, "2.0.0"), rootOf(r2), rootsOf(r1, r2)); err != nil || st.Endorsed[0].Root != EncodePublicKey(rootOf(r2)) {
		t.Fatalf("the new root taking over an endorsement: %+v %v", st.Endorsed, err)
	}
	if next, err := st.Apply(endorse(r1, 2, "2.0.0"), rootOf(r1), rootsOf(r1, r2)); err != nil || next.Endorsed[0].Root != EncodePublicKey(rootOf(r2)) {
		t.Fatalf("an older root repeating an endorsement took it back from the newer root: %+v %v", next.Endorsed, err)
	}
	if next, err := st.Apply(endorse(r1, 2, "2.1.0"), rootOf(r1), rootsOf(r1, r2)); err != nil || next.Endorsed[0].MinVersion != "2.0.0" {
		t.Fatalf("an older root changed an endorsement the newer root holds: %+v %v", next.Endorsed, err)
	}
	if next, err := st.Apply(endorse(r2, 2, "2.1.0"), rootOf(r2), rootsOf(r1, r2)); err != nil || next.Endorsed[0].MinVersion != "2.1.0" {
		t.Fatalf("the newest root raising a minimum version: %+v %v", next.Endorsed, err)
	}
}

func TestEndorsementKeepsItsTrack(t *testing.T) {
	r, _ := newKey(t)
	_, k := newKey(t)
	st := KeyState{Endorsed: []Endorsement{{Track: TrackEdge, Key: k, Root: EncodePublicKey(rootOf(r))}}}
	rel, _ := ParseBundle(signedBundle(t, r, 1, Statement{Op: OpEndorse, Track: TrackRelease, Key: k}))
	next, err := st.Apply(rel, rootOf(r), rootsOf(r))
	if err != nil || len(next.Endorsed) != 1 || next.Endorsed[0].Track != TrackEdge {
		t.Fatalf("an endorsed key moved to another track: %+v %v", next.Endorsed, err)
	}
}

func TestAnOlderRootFirstSeenLaterCannotLockOutTheNewerRoot(t *testing.T) {
	r1, _ := newKey(t)
	r2, _ := newKey(t)
	_, k := newKey(t)
	_, added := newKey(t)
	roots := rootsOf(r1, r2)
	endorseK := Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.0.0"}
	st, _, err := KeyState{}.WithFloor(signedBundle(t, r2, 1, endorseK), roots)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := ParseBundle(signedBundle(t, r1, 40, endorseK, Statement{Op: OpEndorse, Track: TrackRelease, Key: added}))
	if st, err = st.Apply(old, rootOf(r1), roots); err != nil {
		t.Fatalf("the older root's bundle arriving after the newer one: %v", err)
	}
	for _, e := range st.Endorsed {
		if e.Key == k && e.Root != EncodePublicKey(rootOf(r2)) {
			t.Fatalf("the older root took the endorsement of k: %+v", st.Endorsed)
		}
	}
	next, _ := ParseBundle(signedBundle(t, r2, 2, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.1.0"}, Statement{Op: OpEndorse, Track: TrackRelease, Key: added}))
	if st, err = st.Apply(next, rootOf(r2), roots); err != nil {
		t.Fatalf("the newer root's next bundle: %v", err)
	}
	for _, e := range st.Endorsed {
		if e.Root != EncodePublicKey(rootOf(r2)) {
			t.Fatalf("the newer root did not take over every endorsement: %+v", st.Endorsed)
		}
	}
	if got, _, err := st.WithFloor(signedBundle(t, r2, 2, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.1.0"}, Statement{Op: OpEndorse, Track: TrackRelease, Key: added}), roots); err != nil || got.Serial(TrackRelease, rootOf(r2)) != 2 {
		t.Fatalf("a release embedding the newer root's serial 2: %v", err)
	}
	raised, _ := ParseBundle(signedBundle(t, r1, 41, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.2.0"}))
	if got, err := st.Apply(raised, rootOf(r1), roots); err != nil || endorsementOf(got, k).MinVersion != "2.1.0" {
		t.Fatalf("the older root changed an endorsement the newer root holds: %+v %v", got.Endorsed, err)
	}
}

func TestABundleFromAnUnlistedRootIsRefused(t *testing.T) {
	r1, _ := newKey(t)
	r2, _ := newKey(t)
	b, _ := ParseBundle(signedBundle(t, r2, 1))
	if _, err := (KeyState{}).Apply(b, rootOf(r2), rootsOf(r1)); err == nil {
		t.Fatal("a bundle from a root outside the list was applied")
	}
}

func endorsementOf(st KeyState, key string) Endorsement {
	for _, e := range st.Endorsed {
		if e.Key == key {
			return e
		}
	}
	return Endorsement{}
}

func TestARemovedOrOlderRootCannotSquatAKey(t *testing.T) {
	r0, _ := newKey(t)
	r1, _ := newKey(t)
	_, k := newKey(t)
	squat, _ := ParseBundle(signedBundle(t, r0, 900, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "99.0.0"}))
	st, err := KeyState{}.Apply(squat, rootOf(r0), rootsOf(r0, r1))
	if err != nil {
		t.Fatal(err)
	}
	floor := signedBundle(t, r1, 1, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.0.0"})
	for name, roots := range map[string][]ed25519.PublicKey{"older root listed": rootsOf(r0, r1), "older root removed": rootsOf(r1)} {
		got, _, err := st.WithFloor(floor, roots)
		if e := endorsementOf(got, k); err != nil || e.MinVersion != "2.0.0" || e.Root != EncodePublicKey(rootOf(r1)) {
			t.Fatalf("%s: %+v %v", name, got.Endorsed, err)
		}
		if tr := (Trust{}).WithRoots(got, roots); tr.MinVersion[TrackRelease+" "+k] != "2.0.0" {
			t.Fatalf("%s: trust %+v", name, tr.MinVersion)
		}
	}
}

func TestAnOlderRootIsSkippedWhereANewerRootDecided(t *testing.T) {
	r1, _ := newKey(t)
	r2, _ := newKey(t)
	_, j := newKey(t)
	_, k := newKey(t)
	_, added := newKey(t)
	roots := rootsOf(r1, r2)
	revokeJ, _ := ParseBundle(signedBundle(t, r2, 1, Statement{Op: OpRevoke, Key: j}, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.1.0"}))
	st, err := KeyState{}.Apply(revokeJ, rootOf(r2), roots)
	if err != nil {
		t.Fatal(err)
	}
	embedded := signedBundle(t, r1, 40,
		Statement{Op: OpEndorse, Track: TrackRelease, Key: j},
		Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.0.0"},
		Statement{Op: OpEndorse, Track: TrackRelease, Key: added})
	st, _, err = st.WithFloor(embedded, roots)
	if err != nil {
		t.Fatalf("the older root's built-in bundle: %v", err)
	}
	tr := (Trust{}).WithRoots(st, roots)
	if !tr.Revoked[j] || endorsementOf(st, j).Key != "" {
		t.Fatalf("the older root un-revoked j: %+v", st)
	}
	if e := endorsementOf(st, k); e.MinVersion != "2.1.0" || e.Root != EncodePublicKey(rootOf(r2)) {
		t.Fatalf("the older root lowered the newer root's floor: %+v", e)
	}
	if endorsementOf(st, added).Root != EncodePublicKey(rootOf(r1)) {
		t.Fatalf("the older root's other statements were dropped: %+v", st.Endorsed)
	}
	next, _ := ParseBundle(signedBundle(t, r2, 2, Statement{Op: OpRevoke, Key: j}, Statement{Op: OpEndorse, Track: TrackRelease, Key: k, MinVersion: "2.2.0"}))
	if st, err = st.Apply(next, rootOf(r2), roots); err != nil || endorsementOf(st, k).MinVersion != "2.2.0" {
		t.Fatalf("the newer root's next bundle: %+v %v", st.Endorsed, err)
	}
}
