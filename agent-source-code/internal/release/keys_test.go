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
	b, err := SignBundle(root, Bundle{Serial: serial, Issued: time.Unix(1_800_000_000, 0), Statements: st})
	if err != nil {
		t.Fatal(err)
	}
	return b.Marshal()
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
	b := Bundle{Serial: 3, Issued: time.Unix(1_800_000_000, 0).UTC(), Statements: []Statement{{Op: OpRevoke, Key: k}}}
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
		"wrong header":          strings.Replace(good, "patchmon-keys-v1", "patchmon-keys-v2", 1),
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
	st, err := KeyState{}.Apply(b5)
	if err != nil {
		t.Fatal(err)
	}
	b4, _ := ParseBundle(signedBundle(t, rootSeed, 4))
	if _, err := st.Apply(b4); !errors.Is(err, ErrStaleBundle) {
		t.Fatalf("older serial: %v", err)
	}
	if _, err := st.Apply(b5); !errors.Is(err, ErrStaleBundle) {
		t.Fatalf("same serial: %v", err)
	}
	b6, _ := ParseBundle(signedBundle(t, rootSeed, 6, Statement{Op: OpEndorse, Track: TrackRelease, Key: stolen}))
	if _, err := st.Apply(b6); err == nil {
		t.Fatal("a revoked key was endorsed again")
	}
	b7, _ := ParseBundle(signedBundle(t, rootSeed, 7))
	st7, err := st.Apply(b7)
	if err != nil || len(st7.Revoked) != 1 || st7.Revoked[0] != stolen {
		t.Fatalf("revocation not kept: %+v %v", st7, err)
	}
}

func TestRevokedKeyIsRefusedAtAnyVersion(t *testing.T) {
	rootSeed, _ := newKey(t)
	oldSeed, oldPub := newKey(t)
	newSeed, newPub := newKey(t)
	base := Trust{Release: parseKeys([]string{oldPub})}
	if err := agentSig(t, oldSeed, "2.0.0").Verify(base); err != nil {
		t.Fatal(err)
	}
	b, _ := ParseBundle(signedBundle(t, rootSeed, 1,
		Statement{Op: OpRevoke, Key: oldPub},
		Statement{Op: OpEndorse, Track: TrackRelease, Key: newPub, MinVersion: "2.1.0"}))
	st, err := KeyState{}.Apply(b)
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
	prev := RootKeys
	t.Cleanup(func() { RootKeys = prev })
	RootKeys = []string{rootPub}
	if _, err := SignBundle(rootSeed, Bundle{Serial: 1, Statements: []Statement{{Op: OpRevoke, Key: rootPub}}}); err == nil {
		t.Fatal("a bundle revoked a root key")
	}
}
