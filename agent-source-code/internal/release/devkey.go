//go:build devkey

package release

const devKeyBuild = true

// extraTrustedKey is set at link time in devkey builds only:
// -tags devkey -ldflags "-X patchmon-agent/internal/release.extraTrustedKey=<base64>".
var extraTrustedKey string

// extraRootKey is set at link time in devkey builds only, so e2e can sign key bundles:
// -ldflags "-X patchmon-agent/internal/release.extraRootKey=<base64>".
var extraRootKey string

func devKeys() []string {
	return []string{extraTrustedKey}
}

func devRootKeys() []string {
	return []string{extraRootKey}
}
