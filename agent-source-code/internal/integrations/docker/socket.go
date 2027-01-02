package docker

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
