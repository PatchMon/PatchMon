//go:build previewkeys

package release

import "testing"

func TestPreviewBuildTrustsPreviewAndRelease(t *testing.T) {
	tr := Trusted()
	if !PreviewKeysBuild() || len(tr.Preview) != 1 || len(tr.Release) == 0 {
		t.Fatalf("preview build trust: %+v", tr)
	}
}

func TestPreviewKeysAreKnownAsNonRelease(t *testing.T) {
	for _, k := range previewKeys() {
		if !nonReleaseKey(k) {
			t.Fatalf("%s is missing from nonReleaseKeyHashes", k)
		}
	}
}
