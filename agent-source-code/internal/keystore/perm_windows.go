package keystore

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/windows"

	"patchmon-agent/internal/winsec"
)

func checkOwned(path string, info fs.FileInfo, _ int) error {
	if info.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
		return fmt.Errorf("%s is a link", path)
	}
	var err error
	if info.IsDir() {
		err = winsec.VerifySecureDir(path)
	} else {
		err = winsec.VerifyPrivateFile(path)
	}
	if err != nil {
		return fmt.Errorf("%s is not private to SYSTEM and Administrators: %w", path, err)
	}
	return nil
}

func makeDir(dir string) error {
	if err := winsec.CreatePrivateDir(dir); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	return nil
}

func syncDir(string) error { return nil }
