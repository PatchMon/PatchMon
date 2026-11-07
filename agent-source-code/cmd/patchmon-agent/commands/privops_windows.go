//go:build windows

package commands

import (
	"context"
	"errors"
)

func installStagedAgent(context.Context, string, string) (any, error) {
	return nil, errors.New("helper updates are only available on Linux")
}

func startKeyState(context.Context) {}

func applyKeyBundle(string) (any, error) {
	return nil, errors.New("key bundles are only applied by the Linux helper")
}

func scheduleAgentRestart() error {
	return errors.New("helper restarts are only available on Linux")
}

func refuseRootOnConvertedHost(bool) error { return nil }
