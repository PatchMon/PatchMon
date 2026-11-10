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

func init() {
	rootCmd.AddCommand(masAsUserCmd)
}
