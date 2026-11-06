//go:build windows

package commands

import (
	"context"
	"errors"
)

func installStagedAgent(context.Context, string) (any, error) {
	return nil, errors.New("helper updates are only available on Linux")
}

func scheduleAgentRestart() error {
	return errors.New("helper restarts are only available on Linux")
}

func refuseRootOnConvertedHost(bool) error { return nil }
