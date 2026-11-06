//go:build !edgekeys

package release

import "testing"

func TestReleaseBuildHasNoEdgeKeys(t *testing.T) {
	if EdgeKeysBuild() || len(Trusted().Edge) != 0 {
		t.Fatal("a build without the edgekeys tag trusts edge keys")
	}
}
