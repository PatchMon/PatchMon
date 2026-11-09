//go:build windows

package packages

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"patchmon-agent/internal/winsec"
)

const privateDirPrefix = "pm-"

// wingetTempDir returns the directory winget gets as TEMP: SystemTemp when it passes VerifySecureDir, otherwise
// %ProgramData%\PatchMon\winget-tmp, which must be a directory the agent created (winsec.SecureAgentDir).
func wingetTempDir() (string, error) {
	if root := os.Getenv("SystemRoot"); root != "" {
		sys := filepath.Join(root, "SystemTemp")
		if winsec.IsPlainDir(sys) && winsec.VerifySecureDir(sys) == nil {
			return sys, nil
		}
	}
	return winsec.SecureAgentDir("winget-tmp")
}

// newRunTempDir creates a fresh, randomly named private directory under root for one
// winget upgrade, so an installer is never staged at a path a user could predict.
func newRunTempDir(root string) (string, error) {
	removeStaleRunDirs(root, 24*time.Hour)
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	dir := filepath.Join(root, privateDirPrefix+hex.EncodeToString(b[:]))
	if err := winsec.CreatePrivateDir(dir); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	return dir, nil
}

func removeStaleRunDirs(root string, age time.Duration) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), privateDirPrefix) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > age {
			_ = os.RemoveAll(filepath.Join(root, e.Name()))
		}
	}
}
