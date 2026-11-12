//go:build !linux && !windows

package commands

func convertedOnStart() (bool, error) { return false, nil }

func ensureDockerAccess() {}

func startDockerAccessWatch(<-chan struct{}) {}

func refuseRootOnConvertedHost(bool) error { return nil }
