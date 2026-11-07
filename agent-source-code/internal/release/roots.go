package release

import "crypto/ed25519"

// rootKeyList holds the base64 Ed25519 root public keys. Root keys sign key bundles only, never binaries or SCAP
// content; during a root rotation it lists the old and the new key. sign-release.sh refuses any other reference.
var rootKeyList = []string{}

// RootKeys returns a copy of the base64 root public keys compiled into this binary.
func RootKeys() []string {
	return append([]string(nil), rootKeyList...)
}

// RootPublicKeys returns the root keys compiled into this binary, plus the development root key in a devkey build.
func RootPublicKeys() []ed25519.PublicKey {
	return parseKeys(append(RootKeys(), devRootKeys()...))
}
