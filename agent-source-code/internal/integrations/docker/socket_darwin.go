//go:build darwin

package docker

import (
	"os"

	"patchmon-agent/internal/macos"
)

// resolveEndpoint finds the Docker API on a Mac, where Desktop, OrbStack,
// Colima and Rancher Desktop each put the socket in the user's home.
func resolveEndpoint() (Endpoint, bool) {
	return discoverEndpoint(os.Getenv("DOCKER_HOST"), dockerSocketPath, macos.CandidateHomes(), isUnixSocket)
}

func isUnixSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}
