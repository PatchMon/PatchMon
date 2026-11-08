package keystore

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"

	"patchmon-agent/internal/winsec"
)

func checkOwned(path string, info fs.FileInfo, _ int) error {
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return fmt.Errorf("%s is a link", path)
	}
	var err error
	if info.IsDir() {
		err = winsec.VerifyAgentDir(path)
	} else if err = winsec.VerifyPrivateFile(path); err != nil && winsec.RepairFileOwner(path) == nil {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("%s is not private to SYSTEM and Administrators: %w", path, err)
	}
	return nil
}

func makeDir(dir string) error {
	return winsec.EnsureAgentDir(dir)
}

func replaceUntrustedDir(dir string, cause error) error {
	if err := winsec.EnsureAgentDir(dir); err != nil {
		return fmt.Errorf("%w; replacing it failed: %v", cause, err)
	}
	return nil
}

func createTemp(dir, prefix string) (*os.File, error) {
	for range 100 {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		f, err := winsec.CreatePrivateFile(filepath.Join(dir, prefix+hex.EncodeToString(b[:])))
		if errors.Is(err, windows.ERROR_FILE_EXISTS) {
			continue
		}
		return f, err
	}
	return nil, errors.New("could not create a temporary file in " + dir)
}

func syncDir(string) error { return nil }
