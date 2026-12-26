//go:build !linux

package commands

// packageWork is empty here: the package managers of these systems do their work, or wait for it, in the process the
// agent itself starts and waits for.
func packageWork() map[string]string { return nil }
