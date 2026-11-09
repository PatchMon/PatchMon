//go:build !windows

package commands

import (
	"path/filepath"
	"testing"
)

func keyStoreDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "helper")
}
