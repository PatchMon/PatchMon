//go:build edgekeys

package release

import "testing"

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
