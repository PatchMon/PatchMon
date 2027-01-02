package util

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// CheckAgentFiles requires that dir serves every supported agent with this version, looked up as for the agents
// themselves. It writes one sha256sum line for each. Without macOS, missing macOS agents are accepted.
func CheckAgentFiles(ctx context.Context, dir, version string, withoutMacOS bool, out io.Writer) error {
	if !moduleVersionRe.MatchString(version) {
		return fmt.Errorf("%q is not a version", version)
	}
	var problems []error
	for _, target := range SupportedAgentTargets() {
		osName, arch, _ := strings.Cut(target, "-")
		name, _ := AgentBinaryName(osName, arch)
		path, err := SafePathUnderBase(dir, name)
		var info AgentBinaryInfo
		if err == nil {
			info, err = GetAgentBinaryInfo(ctx, path)
		}
		switch {
		case withoutMacOS && osName == "darwin" && errors.Is(err, os.ErrNotExist):
		case err != nil:
			problems = append(problems, fmt.Errorf("%s: %w", target, err))
		case info.Version != version:
			problems = append(problems, fmt.Errorf("%s: the server reads version %q, not %q", target, info.Version, version))
		default:
			if _, err := fmt.Fprintf(out, "%s  %s\n", info.Hash, name); err != nil {
				return err
			}
		}
	}
	return errors.Join(problems...)
}

const agentFilesUsage = "usage: agent-files [--without-macos] <version> [directory]"

// AgentFilesCommand is CheckAgentFiles on the command line. It needs no configuration or database.
func AgentFilesCommand(args []string, stdout, stderr io.Writer) int {
	withoutMacOS := len(args) > 0 && args[0] == "--without-macos"
	if withoutMacOS {
		args = args[1:]
	}
	if len(args) < 1 || len(args) > 2 {
		_, _ = fmt.Fprintln(stderr, agentFilesUsage)
		return 2
	}
	dir := GetAgentsDir()
	if len(args) == 2 {
		dir = args[1]
	}
	if err := CheckAgentFiles(context.Background(), dir, args[0], withoutMacOS, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
