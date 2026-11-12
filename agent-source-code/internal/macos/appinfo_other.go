//go:build !darwin

package macos

import "errors"

func readAppInfoPlist(string) ([]byte, error) {
	return nil, errors.New("app bundles are read on macOS only")
}
