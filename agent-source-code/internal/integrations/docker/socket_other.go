//go:build !darwin

package docker

import "os"

// resolveEndpoint keeps the Linux gate: the system socket must exist, and the
// client reads DOCKER_HOST itself.
func resolveEndpoint() (Endpoint, bool) {
	if _, err := os.Stat(dockerSocketPath); os.IsNotExist(err) {
		return Endpoint{}, false
	}
	return Endpoint{Socket: dockerSocketPath, Runtime: RuntimeOther}, true
}
