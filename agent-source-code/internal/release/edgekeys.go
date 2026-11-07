//go:build edgekeys

package release

const edgeKeysBuild = true

// edgeKeyList holds the public keys that sign main-branch builds. Release builds never compile them in.
var edgeKeyList = []string{
	"HBkyVkMXIUtSOePt+5pF/CWZRYNNNBQ/xavuJ57Jsqc=",
}

func edgeKeys() []string {
	return append([]string(nil), edgeKeyList...)
}
