//go:build !darwin

package commands

import "errors"

var errLaunchdUnsupported = errors.New("launchd is only available on macOS")

func launchdInstall() error { return errLaunchdUnsupported }

func launchdUninstall() error { return errLaunchdUnsupported }

func launchdStatus() serviceStatus { return serviceStatus{Label: launchdLabel} }

func launchdKickstartIfInstalled() error { return nil }

func launchdRestartSelf() {}

func launchdMigratePlist() {}

func writeDefaultMacPolicy() (bool, error) { return false, errLaunchdUnsupported }

func verifyCodeSignature(_, _ string) error { return errLaunchdUnsupported }
