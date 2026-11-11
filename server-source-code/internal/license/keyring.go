package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"sort"

	"github.com/PatchMon/PatchMon/server-source-code/internal/license/licfmt"
)

var productionKeys = []licfmt.Key{
	{Kid: "on-2026a", Class: licfmt.ClassOnline, PublicKey: mustKey("6GCqAN4SdSuZ2DqRicrgtVGcF+7Ty9qBD/wjjMDpSys=")},
}

func mustKey(b64 string) ed25519.PublicKey {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(k) != ed25519.PublicKeySize {
		panic("invalid compiled licence key")
	}
	return k
}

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
