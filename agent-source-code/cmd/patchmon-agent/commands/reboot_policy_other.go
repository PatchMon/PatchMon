//go:build !windows

package commands

import "errors"

func readWindowsPolicy() ([]byte, error) {
	return nil, errors.New("the Windows policy file exists only on Windows")
}
