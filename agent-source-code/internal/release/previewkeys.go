//go:build previewkeys

package release

const previewKeysBuild = true

// PreviewKeys lists the public keys that sign pull request preview builds. Release and main builds never compile them in.
var PreviewKeys = []string{
	"p6YPKi2CcDR2XulRw6kFP1vAfl2heCuA3MeM9NS7dNA=",
}

func previewKeys() []string {
	return PreviewKeys
}
