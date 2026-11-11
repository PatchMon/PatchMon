package util

import (
	"context"
	"os"
	"strings"
	"sync"
)

// Serialised so a fleet reconnecting at once hashes each bundled binary once, not once per agent.
var bundledVersionMu sync.Mutex

// BundledAgentVersion is the oldest version among the binaries bundled for osName, so the binary the agent fetches
// for its own architecture is never older than what was compared; "" when any of them cannot be read.
func BundledAgentVersion(ctx context.Context, osName string) string {
	bundledVersionMu.Lock()
	defer bundledVersionMu.Unlock()
	dir := GetAgentsDir()
	oldest := ""
	for _, arch := range SupportedAgentArches(osName) {
		name, _ := AgentBinaryName(osName, arch)
		path, err := SafePathUnderBase(dir, name)
		if err != nil {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		v := GetVersionFromBinaryPath(ctx, path)
		if v == "" {
			return ""
		}
		if oldest == "" || CompareVersions(v, oldest) < 0 {
			oldest = v
		}
	}
	return oldest
}

// InferHostOS resolves the OS to serve for a host when the request does not
// specify one, using what the host has already reported about itself.
func InferHostOS(expectedPlatform *string, osType string) string {
	if expectedPlatform != nil {
		ep := strings.ToLower(*expectedPlatform)
		if ep == "windows" {
			return "windows"
		}
		if strings.Contains(ep, "freebsd") || strings.Contains(ep, "pfsense") {
			return "freebsd"
		}
		if isMacOSName(ep) {
			return "darwin"
		}
		return "linux"
	}
	if osType != "" {
		reported := strings.ToLower(osType)
		if strings.Contains(reported, "windows") {
			return "windows"
		}
		if strings.Contains(reported, "freebsd") || strings.Contains(reported, "pfsense") {
			return "freebsd"
		}
		if isMacOSName(reported) {
			return "darwin"
		}
		return "linux"
	}
	return "linux"
}

func isMacOSName(s string) bool {
	s = strings.ToLower(s)
	return strings.Contains(s, "darwin") || strings.Contains(s, "macos") || strings.Contains(s, "mac os")
}
