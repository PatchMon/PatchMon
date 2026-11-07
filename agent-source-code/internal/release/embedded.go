package release

import (
	"crypto/ed25519"
	_ "embed"
	"errors"
	"fmt"
	"sort"
)

// keys.bundle is the key bundle this release ships; sign-release.sh refuses a release whose copy differs from the kit's.
//
//go:embed keys.bundle
var embeddedBundle []byte

// EmbeddedBundle returns the key bundle built into this binary. It is empty until a bundle is issued.
func EmbeddedBundle() []byte {
	return embeddedBundle
}

// WithFloor applies a built-in release-chain bundle when it is newer than st's release chain, so a fresh or reset
// state still starts with every revocation it carries and an older bundle cannot be replayed onto it. Its revocations
// are merged even when the rest cannot apply. An empty bundle changes nothing.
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
	if b.Chain != TrackRelease {
		return st, errors.New("the key bundle built into this agent is not on the release chain")
	}
	next, err := st.Apply(b, root, roots)
	if err == nil {
		return next, nil
	}
	merged := st.withRevocations(b)
	if len(merged.Revoked)+len(merged.Endorsed) > MaxStateEntries {
		return st, fmt.Errorf("the key bundle built into this agent (release chain, serial %d): %w", b.Serial, err)
	}
	return merged, nil
}

func (st KeyState) withRevocations(b Bundle) KeyState {
	revoked := map[string]bool{}
	for _, k := range st.Revoked {
		revoked[k] = true
	}
	added := false
	for _, s := range b.Statements {
		if s.Op == OpRevoke && !revoked[s.Key] {
			revoked[s.Key], added = true, true
		}
	}
	if !added {
		return st
	}
	out := KeyState{Chains: st.Chains, Revoked: make([]string, 0, len(revoked)), Endorsed: []Endorsement{}}
	for k := range revoked {
		out.Revoked = append(out.Revoked, k)
	}
	sort.Strings(out.Revoked)
	for _, e := range st.Endorsed {
		if !revoked[e.Key] {
			out.Endorsed = append(out.Endorsed, e)
		}
	}
	return out
}
