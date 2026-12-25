package commands

import (
	"errors"
	"os"
	"path/filepath"

	"patchmon-agent/internal/config"
	"patchmon-agent/internal/constants"
	"patchmon-agent/internal/integrations/compliance"
	"patchmon-agent/internal/macos"
	"patchmon-agent/internal/pkgversion"
	"patchmon-agent/internal/system"
	"patchmon-agent/internal/utils"

	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	lumberjack "gopkg.in/natefinch/lumberjack.v2"
)

const (
	helperCmdName      = "helper"
	releaseKeysCmdName = "release-keys"
	killUserCmdName    = "kill-user-processes"
	aptGuardCmdName    = "apt-guard"
)

var (
	cfgManager *config.Manager
	logger     *logrus.Logger
	configFile string
	logLevel   string
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:     "patchmon-agent",
	Short:   "PatchMon Agent for package monitoring",
	Version: pkgversion.Version,
	Long: `PatchMon Agent v` + pkgversion.Version + `

A monitoring agent that sends package information to PatchMon.`,
	PersistentPreRun: func(cmd *cobra.Command, _ []string) {
		if cmd.Name() == helperCmdName || cmd.Name() == releaseKeysCmdName || cmd.Name() == killUserCmdName || cmd.Name() == aptGuardCmdName || cmd.Name() == macos.MasAsUserCommand || cmd.Name() == macos.MasStepAsUserCommand {
			initialiseHelperLogger()
			return
		}
		initialiseAgent()
		updateLogLevel(cmd)
		if useHelper() {
			compliance.SetPrivilegedOps(helperComplianceOps{})
			system.SetMachineIDSource(helperMachineID)
		} else {
			compliance.SetLocalPolicyCheck(localPolicyCheck)
		}
	},
}

// Execute adds all child commands to the root command and sets flags appropriately
func Execute() error {
	return rootCmd.Execute()
}

func init() {
	// Set default values (OS-specific paths for Windows)
	configFile = config.DefaultConfigFilePath()
	logLevel = config.DefaultLogLevel

	// Add global flags
	rootCmd.PersistentFlags().StringVar(&configFile, "config", configFile, "config file path")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", logLevel, "log level (debug, info, warn, error)")

	// Add all subcommands
	rootCmd.AddCommand(reportCmd)
	rootCmd.AddCommand(pingCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(checkVersionCmd)
	rootCmd.AddCommand(updateAgentCmd)
	rootCmd.AddCommand(diagnosticsCmd)
	// Note: Uninstall functionality removed - use patchmon_remove.sh script instead
	// rootCmd.AddCommand(uninstallCmd)
}

// initialiseAgent initialises the configuration manager and logger
func initialiseAgent() {
	// Initialise logger
	logger = logrus.New()
	// Get timezone for log timestamps
	// Note: logrus TextFormatter doesn't directly support timezone
	// The timestamp will use the system timezone, but we can configure
	// the TZ environment variable to control this
	tzLoc := utils.GetTimezoneLocation()
	logger.SetFormatter(&logrus.TextFormatter{
		DisableTimestamp: false,
		FullTimestamp:    true,
		TimestampFormat:  "2006-01-02T15:04:05",
	})
	// Store timezone location for future use if needed
	_ = tzLoc

	// Initialise configuration manager
	cfgManager = config.New()
	cfgManager.SetConfigFile(configFile)

	// Load config early to determine log file path
	_ = cfgManager.LoadConfig()
	logFile := cfgManager.GetConfig().LogFile
	if logFile == "" {
		logFile = config.DefaultLogFilePath()
	}
	// SECURITY: Use 0750 for log directory (no world access)
	_ = os.MkdirAll(filepath.Dir(logFile), 0750)
	if os.Geteuid() == 0 && (logDirForeignOwned(filepath.Dir(logFile)) || logFileUnsafe(logFile)) {
		logger.SetOutput(os.Stderr)
		return
	}
	logger.SetOutput(&lumberjack.Logger{Filename: logFile, MaxSize: 10, MaxBackups: 5, MaxAge: 14, Compress: true})
}

// updateLogLevel sets the logger level based on the flag value
func updateLogLevel(cmd *cobra.Command) {
	// Load configuration first
	if err := cfgManager.LoadConfig(); err != nil {
		logger.WithError(err).Warn("Failed to load config")
	}

	// Check if the log-level flag was explicitly set
	flagLogLevel := logLevel
	if cmd.Flag("log-level").Changed {
		// Flag was explicitly set, use it
		level, err := logrus.ParseLevel(flagLogLevel)
		if err != nil {
			level = logrus.InfoLevel
		}
		logger.SetLevel(level)
		cfgManager.GetConfig().LogLevel = flagLogLevel
	} else {
		// Flag was not set, use config file value if available
		configLogLevel := cfgManager.GetConfig().LogLevel
		if configLogLevel != "" {
			level, err := logrus.ParseLevel(configLogLevel)
			if err != nil {
				level = logrus.InfoLevel
			}
			logger.SetLevel(level)
		} else {
			// No config value either, use default
			logger.SetLevel(logrus.InfoLevel)
			cfgManager.GetConfig().LogLevel = constants.LogLevelInfo
		}
	}
}

// ExitRefusedRoot is the exit status for a root start refused on a converted host; the agent
// unit's RestartPreventExitStatus stops systemd restarting it in a loop.
const ExitRefusedRoot = 78

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// ExitCode returns the process exit status for an error from Execute.
func ExitCode(err error) int {
	var e *exitError
	if errors.As(err, &e) {
		return e.code
	}
	return 1
}
