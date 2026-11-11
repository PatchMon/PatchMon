//go:build darwin

package commands

import (
	"patchmon-agent/internal/macos"

	"github.com/spf13/cobra"
)

var masAsUserCmd = &cobra.Command{
	Use:          macos.MasAsUserCommand + " UID GID APP_ID",
	Hidden:       true,
	Args:         cobra.ExactArgs(3),
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, args []string) error {
		return macos.RunMasAsUser(args[0], args[1], args[2])
	},
}

var masStepAsUserCmd = &cobra.Command{
	Use:          macos.MasStepAsUserCommand + " UID GID STEP ARG [ICON]",
	Hidden:       true,
	Args:         cobra.RangeArgs(4, 5),
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, args []string) error {
		return macos.RunMasStepAsUser(args)
	},
}

func init() {
	rootCmd.AddCommand(masAsUserCmd, masStepAsUserCmd)
}
