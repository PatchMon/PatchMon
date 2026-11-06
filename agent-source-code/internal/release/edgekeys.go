//go:build edgekeys

package release

const edgeKeysBuild = true

// EdgeKeys lists the public keys that sign main-branch and preview builds. Release builds never compile them in.
var EdgeKeys = []string{
	"HBkyVkMXIUtSOePt+5pF/CWZRYNNNBQ/xavuJ57Jsqc=",
}

func edgeKeys() []string {
	return EdgeKeys
}
