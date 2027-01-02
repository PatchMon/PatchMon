//go:build !darwin

package commands

import (
	"errors"

	"patchmon-agent/ee/macpackages"
)

func runPatchMacOS(_, _ string, _ []string, _ bool, _ macpackages.MacOSPatchScope) error {
	return errors.New("macOS patching is only supported on macOS")
}
