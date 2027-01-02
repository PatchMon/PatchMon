//go:build windows

package commands

import (
	"context"
	"errors"

	"patchmon-agent/internal/privileged"
)

func installStagedAgent(context.Context, string, string) (any, error) {
	return nil, errors.New("helper updates are only available on Linux")
}

func startKeyState(context.Context) {}

func scheduleAgentRestart() error {
	return errors.New("helper restarts are only available on Linux")
}

func refuseRootOnConvertedHost(bool) error { return nil }

func reportedPrivsep(privileged.Policy) bool { return useHelper() }
