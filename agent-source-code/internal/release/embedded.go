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

// WithFloor applies a built-in release-chain bundle newer than st's release chain, so a reset state keeps its
// revocations and an older bundle cannot be replayed; skipped says why only its revocations merged, if so.
func (st KeyState) WithFloor(bundle []byte, roots []ed25519.PublicKey) (next KeyState, skipped error, err error) {
	if len(bundle) == 0 {
		return st, nil, nil
	}
	b, err := ParseBundle(bundle)
	if err != nil {
		return st, nil, fmt.Errorf("the key bundle built into this agent: %w", err)
	}
	root, err := b.SignedBy(roots)
	if err != nil {
		return st, nil, fmt.Errorf("the key bundle built into this agent: %w", err)
	}
	if b.Chain != TrackRelease {
		return st, nil, errors.New("the key bundle built into this agent is not on the release chain")
	}
	next, err = st.Apply(b, root, roots)
	if err == nil {
		return next, nil, nil
	}
	merged := st.withRevocations(b)
	if len(merged.Revoked)+len(merged.Endorsed) > MaxStateEntries {
		return st, nil, fmt.Errorf("the key bundle built into this agent (release chain, serial %d): %w", b.Serial, err)
	}
	if !errors.Is(err, ErrStaleBundle) && !errors.Is(err, ErrSameBundle) {
		skipped = fmt.Errorf("the key bundle built into this agent (release chain, serial %d) applied only its revocations: %w", b.Serial, err)
	}
	return merged, skipped, nil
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
