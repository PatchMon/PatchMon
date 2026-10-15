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

var userSocketPaths = []string{
	".docker/run/docker.sock",
	".orbstack/run/docker.sock",
	".colima/default/docker.sock",
	".rd/docker.sock",
}

func discoverEndpoint(dockerHost, systemSocket, home string, isSystemSocket, isHomeSocket func(string) bool) (Endpoint, bool) {
	if h := strings.TrimSpace(dockerHost); h != "" {
		ep := Endpoint{Host: h, Runtime: RuntimeOther}
		if path, ok := strings.CutPrefix(h, "unix://"); ok {
			ep.Socket = path
			ep.Runtime = runtimeForSocket(path)
		}
		return ep, true
	}
	if isSystemSocket(systemSocket) {
		return Endpoint{Host: "unix://" + systemSocket, Socket: systemSocket, Runtime: runtimeForSocket(systemSocket)}, true
	}
	if home == "" {
		return Endpoint{}, false
	}
	for _, path := range homeSockets(home) {
		if isHomeSocket(path) {
			return Endpoint{Host: "unix://" + path, Socket: path, Runtime: runtimeForSocket(path)}, true
		}
	}
	return Endpoint{}, false
}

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
