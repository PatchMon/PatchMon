//go:build !devkey

package release

import "testing"

func TestNormalBuildHasNoDevKey(t *testing.T) {
	if DevKeyBuild() || len(devKeys()) != 0 {
		t.Fatal("a build without the devkey tag trusts a development key")
	}
}
