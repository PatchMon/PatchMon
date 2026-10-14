//go:build !darwin

package commands

import "errors"

func runPatchMacOS(_, _ string, _ []string, _ bool) error {
	return errors.New("macOS patching is only supported on macOS")
}
