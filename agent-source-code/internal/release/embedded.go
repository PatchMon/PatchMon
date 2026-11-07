package release

import (
	"crypto/ed25519"
	_ "embed"
	"fmt"
)

// keys.bundle is the key bundle this release ships; sign-release.sh refuses a release whose copy differs from the kit's.
//
//go:embed keys.bundle
var embeddedBundle []byte

// EmbeddedBundle returns the key bundle built into this binary. It is empty until a bundle is issued.
func EmbeddedBundle() []byte {
	return embeddedBundle
}

// WithFloor applies a built-in bundle when it is newer than st, so a fresh or reset state still starts with every
// revocation it carries and an older bundle cannot be replayed onto it. An empty bundle changes nothing.
func (st KeyState) WithFloor(bundle []byte, roots []ed25519.PublicKey) (KeyState, error) {
	if len(bundle) == 0 {
		return st, nil
	}
	b, err := ParseBundle(bundle)
	if err != nil {
		return st, fmt.Errorf("the key bundle built into this agent: %w", err)
	}
	root, err := b.SignedBy(roots)
	if err != nil {
		return st, fmt.Errorf("the key bundle built into this agent: %w", err)
	}
	if b.Serial <= st.Serial {
		return st, nil
	}
	return st.Apply(b, root)
}
