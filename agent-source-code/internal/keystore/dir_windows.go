package keystore

import (
	"os"
	"path/filepath"
)

// DefaultDir is under the agent data directory, which only SYSTEM and Administrators can write.
func DefaultDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "PatchMon", "keys")
}
