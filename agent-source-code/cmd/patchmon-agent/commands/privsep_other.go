//go:build !linux && !windows

package commands

import "patchmon-agent/internal/privileged"

func convertedOnStart() (bool, error) { return false, nil }

func ensureDockerAccess() {}

func startDockerAccessWatch(<-chan struct{}) {}

func refuseRootOnConvertedHost(bool) error { return nil }

func reportedPrivsep(privileged.Policy) bool { return useHelper() }
