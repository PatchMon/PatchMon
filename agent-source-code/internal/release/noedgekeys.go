//go:build !edgekeys

package release

const edgeKeysBuild = false

func edgeKeys() []string {
	return nil
}
