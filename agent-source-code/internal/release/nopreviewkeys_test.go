//go:build !previewkeys

package release

import "testing"

func TestBuildWithoutPreviewTagHasNoPreviewKeys(t *testing.T) {
	if PreviewKeysBuild() || len(Trusted().Preview) != 0 {
		t.Fatal("a build without the previewkeys tag trusts preview keys")
	}
}
