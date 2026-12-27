package models

import (
	"encoding/json"
	"time"
)

// PingHashes carries the agent's per-section content hashes on a check-in.
// All fields are 64-char lowercase hex (SHA-256). Empty string == "agent has
// nothing to hash" and the server treats that the same as a mismatch (will
// ask for a full report so the column can be populated).
type PingHashes struct {
	PackagesHash   string `json:"packagesHash,omitempty"`
	ReposHash      string `json:"reposHash,omitempty"`
	InterfacesHash string `json:"interfacesHash,omitempty"`
	HostnameHash   string `json:"hostnameHash,omitempty"`
	DockerHash     string `json:"dockerHash,omitempty"`
	ComplianceHash string `json:"complianceHash,omitempty"`
}

// PingMetrics carries the volatile-but-cheap host metrics that the agent
// reports every check-in (CPU/RAM/uptime/load/reboot status). Pointers
// distinguish "agent did not collect this field" from "agent collected zero".
// Disk/load arrays are pre-marshalled JSON.
type PingMetrics struct {
	CPUCores     *int       `json:"cpuCores,omitempty"`
	CPUModel     *string    `json:"cpuModel,omitempty"`
	RAMInstalled *float64   `json:"ramInstalled,omitempty"`
	SwapSize     *float64   `json:"swapSize,omitempty"`
	DiskDetails  []DiskInfo `json:"diskDetails,omitempty"`
	SystemUptime *string    `json:"systemUptime,omitempty"`
	// BootTime is the host's boot instant (UTC). Lets the frontend compute
	// live uptime as now() - boot_time and tick locally without waiting for
	// the next agent report. Pre-this-change agents omit this field; the
	// server falls back to the legacy SystemUptime string for those hosts.
	BootTime     *time.Time `json:"bootTime,omitempty"`
	LoadAverage  []float64  `json:"loadAverage,omitempty"`
	NeedsReboot  *bool      `json:"needsReboot,omitempty"`
	RebootReason *string    `json:"rebootReason,omitempty"`
	// InstallWarning: absent leaves the stored warning, empty clears it.
	InstallWarning *string `json:"installWarning,omitempty"`
}

// DiskInfo mirrors the agent's DiskInfo wire shape.
type DiskInfo struct {
	Name       string `json:"name"`
	Size       string `json:"size"`
	MountPoint string `json:"mountpoint"`
}

// PingRequest is the agent's check-in body. All fields are optional — an
// empty body retains the legacy "heartbeat only" semantics so old agents
// keep working unmodified.
type PingRequest struct {
	Hashes       PingHashes  `json:"hashes,omitempty"`
	Metrics      PingMetrics `json:"metrics,omitempty"`
	AgentVersion string      `json:"agentVersion,omitempty"`
	// AgentExecutionMs is the agent-side wall-clock time in milliseconds
	// spent collecting the data shipped in this ping (mostly hashing). Used
	// by the Agent Activity UI to surface "agent took N ms" alongside the
	// server-processing duration. Optional — older agents may omit it.
	AgentExecutionMs *int   `json:"agentExecutionMs,omitempty"`
	HostID           string `json:"hostId,omitempty"`
	ConfigVersion    string `json:"configVersion,omitempty"`
	MachineID        string `json:"machineId,omitempty"`
	// HostPermissions is what the host's policy.yaml allows; older agents omit it.
	HostPermissions *HostPermissions `json:"host_permissions,omitempty"`
}

// HostPermissions is the host policy an agent reports. It is informational: the agent enforces it.
type HostPermissions struct {
	Mode                string `json:"mode"`
	Privsep             bool   `json:"privsep"`
	AllowReboot         bool   `json:"allow_reboot"`
	AllowPackageCleanup bool   `json:"allow_package_cleanup"`
	AllowHooks          bool   `json:"allow_hooks"`
	HooksRemoteManaged  bool   `json:"hooks_remote_managed"`
	Forced              bool   `json:"forced"`
	// Agents that predate these keys omit them; omitted means the host has not said.
	AllowCompliance    *bool `json:"allow_compliance,omitempty"`
	AllowDockerSocket  *bool `json:"allow_docker_socket,omitempty"`
	AllowVulnInventory *bool `json:"allow_vuln_inventory,omitempty"`
	AllowPackagePurge  *bool `json:"allow_package_purge,omitempty"`
	// Keys of a hypervisor node.
	AllowGuestInventory         *bool  `json:"allow_guest_inventory,omitempty"`
	AllowGuestSnapshots         *bool  `json:"allow_guest_snapshots,omitempty"`
	GuestSnapshotMaxUsedPercent *int32 `json:"guest_snapshot_max_used_percent,omitempty"`
}

// Normalised returns the permissions as stored JSON, or nil when p is nil or its mode is unknown.
func (p *HostPermissions) Normalised() []byte {
	if p == nil {
		return nil
	}
	switch p.Mode {
	case "full", "security-only", "report-only":
	default:
		return nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil
	}
	return b
}

// SectionPackages and friends are the closed set of section identifiers used
// in PingResponse.RequestFull and ReportPayload.Sections. Keep these as the
// single source of truth for valid section names so handlers and tests don't
// drift.
const (
	SectionPackages   = "packages"
	SectionRepos      = "repos"
	SectionInterfaces = "interfaces"
	SectionHostname   = "hostname"
	SectionMetrics    = "metrics"
	SectionDocker     = "docker"
	SectionCompliance = "compliance"
)

// AllSections lists every valid section identifier in the order the server
// evaluates them. Used by validation; do not reorder lightly — order is
// observable to clients in the requestFull array.
var AllSections = []string{
	SectionPackages,
	SectionRepos,
	SectionInterfaces,
	SectionHostname,
	SectionDocker,
	SectionCompliance,
}
