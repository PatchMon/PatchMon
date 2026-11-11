package commands

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"patchmon-agent/internal/harden"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/privileged"
	"patchmon-agent/internal/release"
	"patchmon-agent/internal/system"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
)

var (
	helperListen      string
	helperSocketGroup string
	helperIdleExit    time.Duration
	hardenNoRestart   bool
	hardenStatus      bool
)

var helperCmd = &cobra.Command{
	Use:          helperCmdName,
	Short:        "Run the privileged helper (root only, started by the service manager)",
	Hidden:       true,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		return runHelper()
	},
}

var releaseKeysCmd = &cobra.Command{
	Use:          releaseKeysCmdName,
	Short:        "Print the release keys this build trusts",
	Hidden:       true,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	Run: func(_ *cobra.Command, _ []string) {
		fmt.Print(releaseKeysReport())
	},
}

func releaseKeysReport() string {
	var b strings.Builder
	fmt.Fprintf(&b, "channel: %s\n", release.Channel)
	fmt.Fprintf(&b, "devkey: %t\n", release.DevKeyBuild())
	fmt.Fprintf(&b, "edgekeys: %t\n", release.EdgeKeysBuild())
	fmt.Fprintf(&b, "previewkeys: %t\n", release.PreviewKeysBuild())
	tr := release.Trusted()
	for _, set := range []struct {
		label string
		keys  []ed25519.PublicKey
	}{{"root", release.RootPublicKeys()}, {"production", tr.Release}, {"edge", tr.Edge}, {"preview", tr.Preview}, {"development", tr.Dev}} {
		for _, k := range set.keys {
			fmt.Fprintf(&b, "%s: %s %s\n", set.label, release.Fingerprint(k), release.EncodePublicKey(k))
		}
	}
	return b.String()
}

var hardenCmd = &cobra.Command{
	Use:   "harden",
	Short: "Run the agent as the unprivileged patchmon user (root only)",
	Long: `Convert this host so the agent runs as the patchmon user and root-only work
goes through the privileged helper. Safe to re-run. Linux with systemd or OpenRC only;
set run_as_root: true in /etc/patchmon/policy.yaml to keep the agent running as root.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		return runHarden()
	},
}

func init() {
	helperCmd.Flags().StringVar(&helperListen, "listen", "", "create and listen on this Unix socket instead of using systemd socket activation")
	helperCmd.Flags().StringVar(&helperSocketGroup, "socket-group", privileged.Group, "group given access to the --listen socket")
	helperCmd.Flags().DurationVar(&helperIdleExit, "idle-exit", 0, "exit after this long with no request in flight (0 never exits)")
	hardenCmd.Flags().BoolVar(&hardenNoRestart, "no-restart", false, "do not restart the agent service afterwards")
	hardenCmd.Flags().BoolVar(&hardenStatus, "status", false, "print what is in place and change nothing")
	rootCmd.AddCommand(helperCmd)
	rootCmd.AddCommand(hardenCmd)
	rootCmd.AddCommand(releaseKeysCmd)
}

// initialiseHelperLogger logs to stderr only: the helper never reads config.yml,
// which the agent user can write.
func initialiseHelperLogger() {
	logger = logrus.New()
	logger.SetOutput(os.Stderr)
	logger.SetFormatter(&logrus.TextFormatter{DisableTimestamp: true})
	logger.SetLevel(logrus.InfoLevel)
}

func runHelper() error {
	if runtime.GOOS != "linux" {
		return errors.New("the privileged helper runs on Linux only")
	}
	if os.Geteuid() != 0 {
		return errors.New("the privileged helper must run as root")
	}
	var ln net.Listener
	var err error
	if helperListen != "" {
		ln, err = privileged.ListenUnix(helperListen, helperSocketGroup)
	} else {
		ln, err = privileged.SystemdListener()
	}
	if err != nil {
		return err
	}
	agentUID, _, haveAgent := agentAccount()
	srv := &privileged.Server{
		Handler:    privilegedHandler,
		PolicyPath: privileged.PolicyPath,
		AllowUID: func(uid uint32) bool {
			return uid == 0 || (haveAgent && int(uid) == agentUID)
		},
		Logger:   logger,
		IdleExit: helperIdleExit,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	logger.WithField("version", pkgversion.Version).Info("helper: started")
	for _, line := range strings.Split(strings.TrimSpace(releaseKeysReport()), "\n") {
		logger.Info("helper: release keys: " + line)
	}
	startKeyState(ctx)
	return srv.Serve(ctx, ln)
}

func hardenOptions(noRestart bool) harden.Options {
	return harden.Options{
		NoRestart:         noRestart,
		Version:           pkgversion.Version,
		RunAsRootEnv:      os.Getenv("PATCHMON_RUN_AS_ROOT") == "1",
		DockerIntegration: cfgManager != nil && cfgManager.IsIntegrationEnabled("docker"),
		Logger:            logger,
		MachineID:         system.New(logger).HostMachineID,
	}
}

func runHarden() error {
	if hardenStatus {
		fmt.Print(harden.Status(hardenOptions(true)))
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("harden must run as root")
	}
	res, err := harden.Run(hardenOptions(hardenNoRestart))
	if err != nil {
		fmt.Printf("Privilege separation failed, the agent keeps running as root: %v\n", err)
		return err
	}
	if res.Skipped != "" {
		fmt.Printf("Privilege separation skipped: %s\n", res.Skipped)
		return nil
	}
	fmt.Printf("The agent now runs as the %s user (%s).\n", privileged.User, res.Init)
	return nil
}
