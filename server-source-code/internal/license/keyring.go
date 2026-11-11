package license

import (
	"sort"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

var productionKeys = []licfmt.Key{}

var extraKeys func() []licfmt.Key

var devBuild = false

// CompiledKeyring returns the keys this build trusts.
func CompiledKeyring() (licfmt.Keyring, error) {
	keys := append([]licfmt.Key{}, productionKeys...)
	if extraKeys != nil {
		keys = append(keys, extraKeys()...)
	}
	return licfmt.NewKeyring(keys...)
}

// AcceptedKids lists the kids of a keyring in sorted order.
func AcceptedKids(kr licfmt.Keyring) []string {
	out := make([]string, 0, len(kr))
	for kid := range kr {
		out = append(out, kid)
	}
	sort.Strings(out)
	return out
}
