//go:build devkey

package release

const devKeyBuild = true

// extraTrustedKey is set at link time in devkey builds only:
// -tags devkey -ldflags "-X patchmon-agent/internal/release.extraTrustedKey=<base64>".
var extraTrustedKey string

func devKeys() []string {
	return []string{extraTrustedKey}
}
