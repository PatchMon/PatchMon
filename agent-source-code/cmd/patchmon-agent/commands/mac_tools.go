package commands

import (
	"context"
	"fmt"
	"runtime"
	"strconv"

	"patchmon-agent/ee/macos"

	"github.com/spf13/cobra"
)

func startMacToolsInstaller(ctx context.Context) {
	(&macos.MacToolsSchedule{
		Logger:      logger,
		Enabled:     cfgManager.GetMacOSInstallTools,
		ApplyPolicy: applyManagedMacToolsPolicy,
		Record:      statusRecordMacTools,
	}).Start(ctx)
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
