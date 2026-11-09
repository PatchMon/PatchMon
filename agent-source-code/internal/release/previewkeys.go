//go:build previewkeys

package release

const previewKeysBuild = true

// previewKeyList holds the public keys that sign pull request preview builds. Release and main builds never compile them in.
var previewKeyList = []string{
	"p6YPKi2CcDR2XulRw6kFP1vAfl2heCuA3MeM9NS7dNA=",
}

func previewKeys() []string {
	return append([]string(nil), previewKeyList...)
}
