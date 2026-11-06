//go:build !linux && !windows

package commands

func convertedOnStart() bool { return false }

func ensureDockerAccess() {}
