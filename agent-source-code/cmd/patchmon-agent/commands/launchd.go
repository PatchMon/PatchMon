package commands

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"patchmon-agent/internal/privileged"

	"github.com/spf13/cobra"
)

const (
	launchdLabel     = "net.patchmon.agent"
	launchdTarget    = "system/" + launchdLabel
	launchdPlistPath = "/Library/LaunchDaemons/net.patchmon.agent.plist"
	macAgentBinary   = "/usr/local/libexec/patchmon/patchmon-agent"
	launchdLogPath   = "/Library/Logs/PatchMon/launchd.log"
	macAppBundleID   = "net.patchmon.agent.app"
)

var serviceCmd = &cobra.Command{
	Use:          "service",
	Short:        "Manage the PatchMon launchd service (macOS)",
	SilenceUsage: true,
	Hidden:       runtime.GOOS != "darwin",
}

var serviceInstallCmd = &cobra.Command{
	Use:   "install",
	Short: "Install and start the launchd service",
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := requireMacOSRoot(cmd); err != nil {
			return err
		}
		if err := launchdInstall(); err != nil {
			return err
		}
		if wrote, err := writeDefaultMacPolicy(); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: did not write the default %s: %v\n", privileged.PolicyPath, err)
		} else if wrote {
			fmt.Printf("Wrote the default %s (App Store updates on)\n", privileged.PolicyPath)
		}
		fmt.Println("PatchMon service installed and started")
		return nil
	},
}

var serviceUninstallCmd = &cobra.Command{
	Use:   "uninstall",
	Short: "Stop and remove the launchd service",
	RunE: func(cmd *cobra.Command, _ []string) error {
		if err := requireMacOSRoot(cmd); err != nil {
			return err
		}
		if err := refuseIfEnrolmentLocked(); err != nil {
			return err
		}
		if err := launchdUninstall(); err != nil {
			return err
		}
		fmt.Println("PatchMon service removed")
		return nil
	},
}

var serviceStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Print the launchd service state as JSON",
	RunE: func(cmd *cobra.Command, _ []string) error {
		if runtime.GOOS != "darwin" {
			return fmt.Errorf("%s is only supported on macOS", cmd.CommandPath())
		}
		st := launchdStatus()
		out, err := json.MarshalIndent(st, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	},
}

func init() {
	serviceCmd.AddCommand(serviceInstallCmd, serviceUninstallCmd, serviceStatusCmd)
	rootCmd.AddCommand(serviceCmd)
}

func requireMacOSRoot(cmd *cobra.Command) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("%s is only supported on macOS", cmd.CommandPath())
	}
	return checkPrivilege()
}

type serviceStatus struct {
	Label           string `json:"label"`
	PlistPath       string `json:"plist_path"`
	BinaryPath      string `json:"binary_path"`
	Installed       bool   `json:"installed"`
	Loaded          bool   `json:"loaded"`
	Running         bool   `json:"running"`
	PID             int    `json:"pid,omitempty"`
	LastExitCode    *int   `json:"last_exit_code,omitempty"`
	EnrolmentLocked bool   `json:"enrolment_locked"`
}

var (
	codesignTeamRe       = regexp.MustCompile(`(?m)^TeamIdentifier=(.*)$`)
	codesignValidTeamRe  = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	errNoTeamIdentifier  = fmt.Errorf("binary has no team identifier")
	agentSigningIdentity = "net.patchmon.agent"
)

func parseCodesignTeam(out string) (string, error) {
	m := codesignTeamRe.FindStringSubmatch(out)
	if m == nil {
		return "", errNoTeamIdentifier
	}
	team := strings.TrimSpace(m[1])
	if team == "not set" {
		return "", errNoTeamIdentifier
	}
	if !codesignValidTeamRe.MatchString(team) {
		return "", fmt.Errorf("unexpected team identifier %q", team)
	}
	return team, nil
}

func updateSigningRequirement(team string) string {
	return `identifier "` + agentSigningIdentity + `" and anchor apple generic and certificate leaf[subject.OU] = "` + team + `"`
}

func renderLaunchdPlist(binary string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + launchdLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + html.EscapeString(binary) + `</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>ProcessType</key>
	<string>Background</string>
	<key>WorkingDirectory</key>
	<string>/</string>
	<key>StandardOutPath</key>
	<string>` + launchdLogPath + `</string>
	<key>StandardErrorPath</key>
	<string>` + launchdLogPath + `</string>
` + launchdAssociatedBlock + `</dict>
</plist>
`
}

const launchdAssociatedBlock = `	<key>AssociatedBundleIdentifiers</key>
	<array>
		<string>` + macAppBundleID + `</string>
	</array>
`

// migrateLaunchdPlist returns the current plist when current is exactly what an
// earlier agent rendered for binary, which lacked AssociatedBundleIdentifiers.
func migrateLaunchdPlist(current []byte, binary string) ([]byte, bool) {
	want := renderLaunchdPlist(binary)
	if string(current) != strings.Replace(want, launchdAssociatedBlock, "", 1) {
		return nil, false
	}
	return []byte(want), true
}

var (
	launchctlStateRe = regexp.MustCompile(`(?m)^\s*state = (\S+)`)
	launchctlPIDRe   = regexp.MustCompile(`(?m)^\s*pid = (\d+)`)
	launchctlExitRe  = regexp.MustCompile(`(?m)^\s*last exit code = (-?\d+)`)
)

func parseLaunchctlPrint(out string, st *serviceStatus) {
	st.Loaded = true
	if m := launchctlStateRe.FindStringSubmatch(out); m != nil {
		st.Running = m[1] == "running"
	}
	if m := launchctlPIDRe.FindStringSubmatch(out); m != nil {
		st.PID, _ = strconv.Atoi(m[1])
	}
	if m := launchctlExitRe.FindStringSubmatch(out); m != nil {
		if code, err := strconv.Atoi(m[1]); err == nil {
			st.LastExitCode = &code
		}
	}
}

// checkTrustedPath requires root ownership and no group or other write access
// on the file and every parent, so no other user can swap the daemon binary.
func checkTrustedPath(path string, ownerUID func(os.FileInfo) (uint32, bool)) error {
	for p := path; ; {
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink", p)
		}
		uid, ok := ownerUID(info)
		if !ok || uid != 0 {
			return fmt.Errorf("%s is not owned by root", p)
		}
		if info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("%s is writable by group or others", p)
		}
		parent := p[:max(strings.LastIndex(p, "/"), 1)]
		if parent == p {
			return nil
		}
		p = parent
	}
}
