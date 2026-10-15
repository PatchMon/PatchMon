package commands

import (
	"context"
	"fmt"
	"time"

	"patchmon-agent/internal/homebrew"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/macos"
)

const (
	macToolsFailurePath = "/etc/patchmon/mac_tools_failure.json"
	macToolsInterval    = 6 * time.Hour
)

func newMacToolsInstaller() *macos.MacToolsInstaller {
	return &macos.MacToolsInstaller{
		BrewPresent: macos.HomebrewPresent,
		MasPresent:  macos.MasPresent,
		ConsoleUser: macos.CurrentConsoleUser,
		InstallHomebrew: func(ctx context.Context) error {
			logger.Info("Installing Homebrew from its signed package...")
			return macos.InstallHomebrewPkg(ctx)
		},
		InstallMas: func(context.Context) error {
			logger.Info("Installing mas with Homebrew...")
			if _, err := homebrew.Run(20*time.Minute, "install", "mas"); err != nil {
				if !macos.CommandLineToolsInstalled() {
					return fmt.Errorf("xcode command line tools are not installed: %w", err)
				}
				return err
			}
			return nil
		},
		Now:         time.Now,
		FailurePath: macToolsFailurePath,
		OnStatus: func(st macos.MacToolsStatus) {
			if st.LastError != "" {
				logger.WithField("error", logutil.Sanitize(st.LastError)).Warn("Homebrew and mas install did not complete")
			}
			statusRecordMacTools(st)
		},
	}
}

// startMacToolsInstaller runs in the background so a slow download never
// delays reports.
func startMacToolsInstaller(ctx context.Context) {
	go func() {
		for {
			macToolsCycle(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(macToolsInterval):
			}
		}
	}()
}

func macToolsCycle(ctx context.Context) {
	if prefs, err := macos.LoadManagedPrefs(); err == nil && prefs.InstallMacTools && !cfgManager.GetMacOSInstallTools() {
		if err := cfgManager.SetMacOSInstallTools(true); err != nil {
			logger.WithError(err).Warn("Failed to save macos.install_tools from managed preferences")
		}
	}
	inst := newMacToolsInstaller()
	if !cfgManager.GetMacOSInstallTools() {
		statusRecordMacTools(inst.Snapshot(false))
		return
	}
	inst.Run(ctx)
}
