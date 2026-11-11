//go:build !previewkeys

package release

const previewKeysBuild = false

func previewKeys() []string {
	return nil
}
