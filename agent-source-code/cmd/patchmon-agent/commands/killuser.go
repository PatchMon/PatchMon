package commands

import "github.com/spf13/cobra"

var (
	killUserUID      uint32
	killUserAsTarget bool
)

var killUserCmd = &cobra.Command{
	Use:          killUserCmdName,
	Short:        "Stop every process of a non-root user (root only, used by the installer)",
	Hidden:       true,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		if killUserAsTarget {
			return killAllAsSelf()
		}
		return killUserProcesses(killUserUID)
	},
}

func init() {
	killUserCmd.Flags().Uint32Var(&killUserUID, "uid", 0, "numeric uid whose processes to stop")
	killUserCmd.Flags().BoolVar(&killUserAsTarget, "as-target", false, "")
	_ = killUserCmd.Flags().MarkHidden("as-target")
	rootCmd.AddCommand(killUserCmd)
}
