package commands

import (
	"context"
	"fmt"
	"math/rand/v2"
	"runtime"
	"strconv"
	"time"

	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/macos"

	"github.com/spf13/cobra"
)

const (
	macToolsFailurePath = "/etc/patchmon/mac_tools_failure.json"
	macToolsInterval    = 6 * time.Hour
	macToolsMaxJitter   = 30 * time.Minute
)

func newMacToolsInstaller() *macos.MacToolsInstaller {
	return &macos.MacToolsInstaller{
		BrewPresent: macos.HomebrewPresent,
		ConsoleUser: macos.CurrentConsoleUser,
		IsAdmin:     macos.IsAdmin,
		InstallHomebrew: func(ctx context.Context) error {
			logger.Info("Installing Homebrew from its signed package...")
			return macos.InstallHomebrewPkg(ctx, func() error {
				cu, err := macos.CurrentConsoleUser()
				if err != nil || !macos.IsAdmin(cu) {
					return fmt.Errorf("%w: the administrator logged out before Homebrew could install", macos.ErrInstallDeferred)
				}
				return nil
			})
		},
		Now:         time.Now,
		FailurePath: macToolsFailurePath,
		OnStatus: func(st macos.MacToolsStatus) {
			if st.LastError != "" {
				logger.WithField("error", logutil.Sanitize(st.LastError)).Warn("Homebrew install did not complete")
			}
			statusRecordMacTools(st)
		},
	}
}

// startMacToolsInstaller runs in the background so a slow download never
// delays reports. The jitter spreads a fleet's first GitHub API calls.
func startMacToolsInstaller(ctx context.Context) {
	go func() {
		statusRecordMacTools(newMacToolsInstaller().Snapshot(cfgManager.GetMacOSInstallTools()))
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(rand.Int64N(int64(macToolsMaxJitter)))):
		}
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
	applyManagedMacToolsPolicy()
	inst := newMacToolsInstaller()
	if !cfgManager.GetMacOSInstallTools() {
		statusRecordMacTools(inst.Snapshot(false))
		return
	}
	inst.Run(ctx)
}

var configSetMacToolsCmd = &cobra.Command{
	Use:          "set-mac-tools true|false",
	Short:        "Allow or stop automatic Homebrew installation (macOS)",
	Long:         "Turn the agent's automatic Homebrew installation on or off. Turning it off never uninstalls Homebrew. An InstallMacTools setting in an MDM profile overrides this.",
	Args:         cobra.ExactArgs(1),
	Hidden:       runtime.GOOS != "darwin",
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := requireMacOSRoot(cmd); err != nil {
			return err
		}
		enabled, err := strconv.ParseBool(args[0])
		if err != nil {
			return fmt.Errorf("expected true or false, got %q", args[0])
		}
		if err := cfgManager.SetMacOSInstallTools(enabled); err != nil {
			return err
		}
		if _, set, err := macos.LoadMacToolsPolicy(); err == nil && set {
			fmt.Println("Saved, but an MDM profile sets InstallMacTools and will override this.")
			return nil
		}
		fmt.Printf("macos.install_tools set to %t\n", enabled)
		return nil
	},
}

func init() {
	configCmd.AddCommand(configSetMacToolsCmd)
}
