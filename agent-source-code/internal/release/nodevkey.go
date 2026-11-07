//go:build !devkey

package release

const devKeyBuild = false

func devKeys() []string {
	return nil
}

func devRootKeys() []string {
	return nil
}
