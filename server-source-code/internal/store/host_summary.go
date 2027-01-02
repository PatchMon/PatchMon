package store

import (
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
)

// HostSummary is the host shape for list responses; it deliberately omits identity, enrolment and hash fields.
type HostSummary struct {
	ID            string    `json:"id"`
	FriendlyName  string    `json:"friendly_name"`
	Hostname      *string   `json:"hostname"`
	IP            *string   `json:"ip"`
	OSType        string    `json:"os_type"`
	OSVersion     string    `json:"os_version"`
	Architecture  *string   `json:"architecture"`
	Status        string    `json:"status"`
	LastUpdate    time.Time `json:"last_update"`
	AgentVersion  *string   `json:"agent_version"`
	DockerEnabled bool      `json:"docker_enabled"`
}

func NewHostSummary(h *models.Host) HostSummary {
	return HostSummary{
		ID: h.ID, FriendlyName: h.FriendlyName, Hostname: h.Hostname, IP: h.IP,
		OSType: h.OSType, OSVersion: h.OSVersion, Architecture: h.Architecture,
		Status: h.Status, LastUpdate: h.LastUpdate, AgentVersion: h.AgentVersion,
		DockerEnabled: h.DockerEnabled,
	}
}

func NewHostSummaries(hosts []models.Host) []HostSummary {
	out := make([]HostSummary, len(hosts))
	for i := range hosts {
		out[i] = NewHostSummary(&hosts[i])
	}
	return out
}
