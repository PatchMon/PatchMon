package commands

import (
	"io"

	licences "patchmon-agent"

	"github.com/spf13/cobra"
)

var licencesCmd = &cobra.Command{
	Use:     "licences",
	Aliases: []string{"licenses"},
	Short:   "Print the licences of the agent and of the software in it",
	Args:    cobra.NoArgs,
	// Replaces the root hook: printing a text needs no configuration, log folder or privileges.
	PersistentPreRun: func(*cobra.Command, []string) {},
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, err := io.WriteString(cmd.OutOrStdout(), licences.Text())
		return err
	},
}

func init() {
	rootCmd.AddCommand(licencesCmd)
}
