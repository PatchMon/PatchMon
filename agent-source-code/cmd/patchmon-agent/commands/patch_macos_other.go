//go:build !darwin

package commands

import (
	"errors"

	"patchmon-agent/internal/packages"
)

func runPatchMacOS(_, _ string, _ []string, _ bool, _ packages.MacOSPatchScope) error {
	return errors.New("macOS patching is only supported on macOS")
}
