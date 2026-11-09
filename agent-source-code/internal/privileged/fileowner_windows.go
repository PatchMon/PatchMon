//go:build windows

package privileged

import "io/fs"

func untrustedPolicyFile(fs.FileInfo) string {
	return "cannot be checked for ownership on Windows"
}

// OwnedByRoot is always false on Windows, where privilege separation does not apply.
func OwnedByRoot(fs.FileInfo) bool {
	return false
}
