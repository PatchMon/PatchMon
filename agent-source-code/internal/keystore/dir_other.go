//go:build !linux && !windows

package keystore

// DefaultDir is under the root-owned agent configuration directory.
func DefaultDir() string { return "/etc/patchmon/keys" }
