//go:build edgekeys

package release

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

func TestEdgeBuildTrustsEdgeAndRelease(t *testing.T) {
	tr := Trusted()
	if !EdgeKeysBuild() || len(tr.Edge) != 1 || len(tr.Release) == 0 {
		t.Fatalf("edge build trust: %+v", tr)
	}
}

func TestEdgeKeysAreKnownAsNonRelease(t *testing.T) {
	for _, k := range edgeKeys() {
		if !nonReleaseKey(k) {
			t.Fatalf("%s is missing from nonReleaseKeyHashes", k)
		}
	}
}

func TestEdgeBuildKeepsASerialPerChain(t *testing.T) {
	_, priv := edgeTestRoot(t)
	root := priv.Public().(ed25519.PublicKey)
	sign := func(chain string, serial uint64) Bundle {
		b, err := SignBundle(priv.Seed(), Bundle{Chain: chain, Serial: serial, Issued: time.Unix(1_800_000_000, 0)})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	st, err := KeyState{}.Apply(sign(TrackEdge, 10), root, []ed25519.PublicKey{root})
	if err != nil {
		t.Fatal(err)
	}
	if st, err = st.Apply(sign(TrackRelease, 10), root, []ed25519.PublicKey{root}); err != nil {
		t.Fatalf("a release bundle at the edge chain's serial: %v", err)
	}
	if st, err = st.Apply(sign(TrackRelease, 11), root, []ed25519.PublicKey{root}); err != nil || st.Serial(TrackRelease, root, []ed25519.PublicKey{root}) != 11 || st.Serial(TrackEdge, root, []ed25519.PublicKey{root}) != 10 {
		t.Fatalf("serials %+v: %v", st.Chains, err)
	}
	if !PreviewKeysBuild() {
		if _, err := st.Apply(sign(TrackPreview, 1), root, []ed25519.PublicKey{root}); err == nil {
			t.Fatal("an edge build accepted a preview-chain bundle")
		}
	}
}

func edgeTestRoot(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}
