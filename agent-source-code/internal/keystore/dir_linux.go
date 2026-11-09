package keystore

// DefaultDir is shared by the helper and a root agent, so a host that converts or reverts keeps its revocations.
func DefaultDir() string { return "/var/lib/patchmon-helper" }
