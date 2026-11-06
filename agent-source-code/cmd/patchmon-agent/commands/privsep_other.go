//go:build !linux && !windows

package commands

func convertedOnStart() bool { return false }

func ensureDockerAccess() {}

func refuseRootOnConvertedHost(bool) error { return nil }
