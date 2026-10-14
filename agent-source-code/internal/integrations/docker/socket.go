package docker

import (
	"path/filepath"
	"sort"
	"strings"
)

// Docker runtimes reported for a discovered socket.
const (
	RuntimeDockerDesktop = "docker-desktop"
	RuntimeOrbStack      = "orbstack"
	RuntimeColima        = "colima"
	RuntimeRancher       = "rancher"
	RuntimeOther         = "other"
)

// Endpoint is where the Docker API was found.
type Endpoint struct {
	Host    string
	Socket  string
	Runtime string
}

// userSocketPaths are per-user Docker sockets, relative to a home directory.
var userSocketPaths = []string{
	".docker/run/docker.sock",
	".orbstack/run/docker.sock",
	".colima/default/docker.sock",
	".rd/docker.sock",
}

// discoverEndpoint picks the first usable Docker endpoint: DOCKER_HOST, then
// /var/run/docker.sock, then each home's Desktop, OrbStack, Colima and Rancher
// sockets. isSocket is injected for tests.
func discoverEndpoint(dockerHost, systemSocket string, homes []string, isSocket func(string) bool) (Endpoint, bool) {
	if h := strings.TrimSpace(dockerHost); h != "" {
		ep := Endpoint{Host: h, Runtime: RuntimeOther}
		if path, ok := strings.CutPrefix(h, "unix://"); ok {
			ep.Socket = path
			ep.Runtime = runtimeForSocket(path)
		}
		return ep, true
	}
	if isSocket(systemSocket) {
		return Endpoint{Host: "unix://" + systemSocket, Socket: systemSocket, Runtime: runtimeForSocket(systemSocket)}, true
	}
	for _, home := range homes {
		for _, path := range homeSockets(home) {
			if isSocket(path) {
				return Endpoint{Host: "unix://" + path, Socket: path, Runtime: runtimeForSocket(path)}, true
			}
		}
	}
	return Endpoint{}, false
}

// homeSockets lists one home's candidate sockets, adding non-default Colima profiles.
func homeSockets(home string) []string {
	paths := make([]string, 0, len(userSocketPaths)+2)
	for _, rel := range userSocketPaths {
		paths = append(paths, filepath.Join(home, rel))
	}
	profiles, _ := filepath.Glob(filepath.Join(home, ".colima", "*", "docker.sock"))
	sort.Strings(profiles)
	for _, p := range profiles {
		if filepath.Base(filepath.Dir(p)) != "default" {
			paths = append(paths, p)
		}
	}
	return paths
}

// runtimeForSocket names the runtime behind a socket, following the
// /var/run/docker.sock symlink Desktop and OrbStack install.
func runtimeForSocket(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	switch {
	case strings.Contains(path, "/.docker/run/"):
		return RuntimeDockerDesktop
	case strings.Contains(path, "/.orbstack/"):
		return RuntimeOrbStack
	case strings.Contains(path, "/.colima/"):
		return RuntimeColima
	case strings.Contains(path, "/.rd/"):
		return RuntimeRancher
	}
	return RuntimeOther
}
