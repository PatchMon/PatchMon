//go:build devkey

package release

import "testing"

func TestDevelopmentRootRanksBelowEveryRealRoot(t *testing.T) {
	_, dev := newKey(t)
	_, prod := newKey(t)
	prevDev, prevList := extraRootKey, rootKeyList
	t.Cleanup(func() { extraRootKey, rootKeyList = prevDev, prevList })
	extraRootKey, rootKeyList = dev, []string{prod}
	roots := RootPublicKeys()
	if len(roots) != 2 || rootRank(roots, dev) != 0 || rootRank(roots, prod) != 1 {
		t.Fatalf("roots %v", roots)
	}
}
