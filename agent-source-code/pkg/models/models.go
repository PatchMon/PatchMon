package models

import "time"

// Package represents a software package
type Package struct {
	Name             string `json:"name"`
	Description      string `json:"description,omitempty"`
	Category         string `json:"category,omitempty"`
	CurrentVersion   string `json:"currentVersion"`
	AvailableVersion string `json:"availableVersion,omitempty"`
	NeedsUpdate      bool   `json:"needsUpdate"`
	IsSecurityUpdate bool   `json:"isSecurityUpdate"`
	SourceRepository string `json:"sourceRepository,omitempty"`
	// WUA fields - only populated for Category="Windows Update" entries
	WUAGuid           string   `json:"wuaGuid,omitempty"`
	WUAKb             string   `json:"wuaKb,omitempty"`
	WUASeverity       string   `json:"wuaSeverity,omitempty"`
	WUACategories     []string `json:"wuaCategories,omitempty"`
	WUASupportURL     string   `json:"wuaSupportUrl,omitempty"`
	WUARevisionNumber int32    `json:"wuaRevisionNumber,omitempty"`
	WUABrowseOnly     bool     `json:"wuaBrowseOnly,omitempty"`
	WUAType           string   `json:"wuaType,omitempty"`
	WingetID          string   `json:"wingetId,omitempty"`
	WingetPinned      bool     `json:"wingetPinned,omitempty"`
	WingetStoreApp    bool     `json:"wingetStoreApp,omitempty"`
	// Homebrew metadata, macOS only.
	Homepage           string `json:"homepage,omitempty"`
	Deprecated         bool   `json:"deprecated,omitempty"`
	Disabled           bool   `json:"disabled,omitempty"`
	DeprecationReason  string `json:"deprecationReason,omitempty"`
	AutoUpdates        bool   `json:"autoUpdates,omitempty"`
	InstalledOnRequest *bool  `json:"installedOnRequest,omitempty"`
}

// Repository represents a software repository
type Repository struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Distribution string `json:"distribution"`
	Components   string `json:"components"`
	RepoType     string `json:"repoType"`
	IsEnabled    bool   `json:"isEnabled"`
	IsSecure     bool   `json:"isSecure"`
}

// SystemInfo represents system information
type SystemInfo struct {
	KernelVersion string `json:"kernelVersion"`
	SELinuxStatus string `json:"selinuxStatus"`
	SystemUptime  string `json:"systemUptime"`
	// BootTime is the host's boot instant (UTC). Shipped alongside the
	// pre-formatted SystemUptime so newer servers can compute live uptime
	// from now() - boot_time without waiting for the next agent report.
	// Nil when collection failed; the SystemUptime fallback still works.
	BootTime    *time.Time `json:"bootTime,omitempty"`
	LoadAverage []float64  `json:"loadAverage"`
}

// HardwareInfo represents hardware information
type HardwareInfo struct {
	CPUModel     string     `json:"cpuModel"`
	CPUCores     int        `json:"cpuCores"`
	RAMInstalled float64    `json:"ramInstalled"` // GB
	SwapSize     float64    `json:"swapSize"`     // GB
	DiskDetails  []DiskInfo `json:"diskDetails"`
}

// DiskInfo represents disk information
type DiskInfo struct {
	Name       string `json:"name"`
	Size       string `json:"size"`
	MountPoint string `json:"mountpoint"`
}

// NetworkInfo represents network information
type NetworkInfo struct {
	GatewayIP         string             `json:"gatewayIp"`
	DNSServers        []string           `json:"dnsServers"`
	NetworkInterfaces []NetworkInterface `json:"networkInterfaces"`
}

// NetworkInterface represents a network interface
type NetworkInterface struct {
	Name       string           `json:"name"`
	Type       string           `json:"type"`
	MACAddress string           `json:"macAddress,omitempty"`
	MTU        int              `json:"mtu,omitempty"`
	Status     string           `json:"status,omitempty"`    // "up" or "down"
	LinkSpeed  int              `json:"linkSpeed,omitempty"` // Speed in Mbps, -1 if unknown
	Duplex     string           `json:"duplex,omitempty"`    // "full", "half", or ""
	Addresses  []NetworkAddress `json:"addresses"`
}

// NetworkAddress represents an IP address
type NetworkAddress struct {
	Address string `json:"address"`
	Family  string `json:"family"`            // "inet" or "inet6"
	Netmask string `json:"netmask,omitempty"` // CIDR notation (e.g., "/24" or "/64")
	Gateway string `json:"gateway,omitempty"` // Gateway for this specific address/interface
}

// ReportPayload represents the data sent to the server
type ReportPayload struct {
	Packages               []Package    `json:"packages"`
	Repositories           []Repository `json:"repositories"`
	OSType                 string       `json:"osType"`
	OSVersion              string       `json:"osVersion"`
	Hostname               string       `json:"hostname"`
	IP                     string       `json:"ip"`
	Architecture           string       `json:"architecture"`
	AgentVersion           string       `json:"agentVersion"`
	MachineID              string       `json:"machineId"`
	HostID                 string       `json:"hostId,omitempty"`
	ConfigVersion          string       `json:"configVersion,omitempty"`
	KernelVersion          string       `json:"kernelVersion"`
	InstalledKernelVersion string       `json:"installedKernelVersion,omitempty"`
	SELinuxStatus          string       `json:"selinuxStatus"`
	SystemUptime           string       `json:"systemUptime"`
	// BootTime mirrors SystemInfo.BootTime — the host boot instant (UTC).
	// Newer servers persist this so the UI can render live uptime; older
	// servers ignore the field, leaving SystemUptime as the source.
	BootTime          *time.Time         `json:"bootTime,omitempty"`
	LoadAverage       []float64          `json:"loadAverage"`
	CPUModel          string             `json:"cpuModel"`
	CPUCores          int                `json:"cpuCores"`
	RAMInstalled      float64            `json:"ramInstalled"`
	SwapSize          float64            `json:"swapSize"`
	DiskDetails       []DiskInfo         `json:"diskDetails"`
	GatewayIP         string             `json:"gatewayIp"`
	DNSServers        []string           `json:"dnsServers"`
	NetworkInterfaces []NetworkInterface `json:"networkInterfaces"`
	ExecutionTime     float64            `json:"executionTime"` // Collection time in seconds
	NeedsReboot       bool               `json:"needsReboot"`
	InstallWarning    *string            `json:"installWarning,omitempty"`
	RebootReason      string             `json:"rebootReason,omitempty"`
	PackageManager    string             `json:"packageManager,omitempty"`
	// Sections, when set, restricts which top-level blocks the server
	// processes. Empty/absent means "full report" for backwards compatibility.
	Sections []string `json:"sections,omitempty"`
	// Hashes carries the agent-computed canonical hashes for each section
	// included in the payload. Server validates against its own canonical
	// hash and stores them so the next ping can hash-gate.
	Hashes ReportHashes `json:"hashes,omitempty"`
	// AgentExecutionMs is the wall-clock time in milliseconds the agent
	// spent collecting the data shipped in this report. Used by the server's
	// Agent Activity feed; older servers ignore it.
	AgentExecutionMs *int `json:"agentExecutionMs,omitempty"`
	// WindowsUpdatesOmitted tells the server this report has no Windows Update rows
	// because a patch run held Windows Update, so it keeps the stored ones.
	WindowsUpdatesOmitted bool `json:"windowsUpdatesOmitted,omitempty"`
	// HostPermissions is what the host policy allows; the server only displays it.
	HostPermissions *HostPermissions `json:"host_permissions,omitempty"`
}

// HostPermissions is the effective host policy the agent reports on every check-in.
type HostPermissions struct {
	Mode                string `json:"mode"`
	Privsep             bool   `json:"privsep"`
	AllowReboot         bool   `json:"allow_reboot"`
	AllowPackageCleanup bool   `json:"allow_package_cleanup"`
	AllowPackagePurge   bool   `json:"allow_package_purge"`
	AllowHooks          bool   `json:"allow_hooks"`
	HooksRemoteManaged  bool   `json:"hooks_remote_managed"`
	Forced              bool   `json:"forced"`
	AllowCompliance     bool   `json:"allow_compliance"`
	AllowDockerSocket   bool   `json:"allow_docker_socket"`
	AllowVulnInventory  bool   `json:"allow_vuln_inventory"`
	// The guest keys are sent by hypervisor nodes only.
	AllowGuestInventory *bool `json:"allow_guest_inventory,omitempty"`
	AllowGuestSnapshots *bool `json:"allow_guest_snapshots,omitempty"`

	GuestSnapshotMaxUsedPercent *int `json:"guest_snapshot_max_used_percent,omitempty"`
}

// ReportHashes is the four "main report" canonical hashes the agent ships
// alongside a (possibly partial) /hosts/update payload.
type ReportHashes struct {
	PackagesHash   string `json:"packagesHash,omitempty"`
	ReposHash      string `json:"reposHash,omitempty"`
	InterfacesHash string `json:"interfacesHash,omitempty"`
	HostnameHash   string `json:"hostnameHash,omitempty"`
}

// PingHashes carries the agent's per-section content hashes on a check-in.
// All 64-char lowercase hex (SHA-256). Empty == "agent has nothing to hash"
// which the server treats as a mismatch (will request a full report).
type PingHashes struct {
	PackagesHash   string `json:"packagesHash,omitempty"`
	ReposHash      string `json:"reposHash,omitempty"`
	InterfacesHash string `json:"interfacesHash,omitempty"`
	HostnameHash   string `json:"hostnameHash,omitempty"`
	DockerHash     string `json:"dockerHash,omitempty"`
	ComplianceHash string `json:"complianceHash,omitempty"`
}

// PingMetrics carries volatile metrics shipped on every check-in. Pointer
// fields preserve "agent did not collect" semantics.
type PingMetrics struct {
	CPUCores     *int       `json:"cpuCores,omitempty"`
	CPUModel     *string    `json:"cpuModel,omitempty"`
	RAMInstalled *float64   `json:"ramInstalled,omitempty"`
	SwapSize     *float64   `json:"swapSize,omitempty"`
	DiskDetails  []DiskInfo `json:"diskDetails,omitempty"`
	SystemUptime *string    `json:"systemUptime,omitempty"`
	// BootTime, when non-nil, is the host's boot instant (UTC). Lets the
	// server / UI compute live uptime as now() - boot_time and avoids the
	// stale-pre-formatted-string drift between reports.
	BootTime     *time.Time `json:"bootTime,omitempty"`
	LoadAverage  []float64  `json:"loadAverage,omitempty"`
	NeedsReboot  *bool      `json:"needsReboot,omitempty"`
	RebootReason *string    `json:"rebootReason,omitempty"`
	// InstallWarning: nil on platforms that do not check; empty clears it.
	InstallWarning *string `json:"installWarning,omitempty"`
}

// PingRequest is the agent's check-in body. All fields optional.
type PingRequest struct {
	Hashes       PingHashes  `json:"hashes,omitempty"`
	Metrics      PingMetrics `json:"metrics,omitempty"`
	AgentVersion string      `json:"agentVersion,omitempty"`
	// AgentExecutionMs is the wall-clock time in milliseconds the agent
	// spent collecting the data shipped in this ping. Used by the server's
	// Agent Activity feed; older servers ignore it.
	AgentExecutionMs *int   `json:"agentExecutionMs,omitempty"`
	HostID           string `json:"hostId,omitempty"`
	ConfigVersion    string `json:"configVersion,omitempty"`
	MachineID        string `json:"machineId,omitempty"`
	// HostPermissions is what the host policy allows; the server only displays it.
	HostPermissions *HostPermissions `json:"host_permissions,omitempty"`
}

// Section identifiers used in PingResponse.RequestFull and
// ReportPayload.Sections. Closed set; do not extend without server-side
// validation update.
const (
	SectionPackages   = "packages"
	SectionRepos      = "repos"
	SectionInterfaces = "interfaces"
	SectionHostname   = "hostname"
	SectionMetrics    = "metrics"
	SectionDocker     = "docker"
	SectionCompliance = "compliance"
)

// PingResponse represents server ping response
type PingResponse struct {
	Message       string             `json:"message"`
	Timestamp     string             `json:"timestamp"`
	FriendlyName  string             `json:"friendlyName"`
	AgentStartup  bool               `json:"agentStartup,omitempty"`
	Integrations  map[string]bool    `json:"integrations,omitempty"` // Server-side integration enable states
	CrontabUpdate *CrontabUpdateInfo `json:"crontabUpdate,omitempty"`
	// HashGate is the server's capability marker for hash-gated check-in
	// (v2.0.3+). Pre-2.0.3 servers ignore the ping body entirely and answer
	// 200 without this field, which is otherwise indistinguishable from
	// "nothing changed" — see serverSupportsHashGate. The exact "hashGate"
	// JSON key is a client/server contract; do not rename it.
	HashGate bool `json:"hashGate,omitempty"`
	// Capabilities lists optional report fields the server accepts, such as "wingetPinned".
	Capabilities []string `json:"capabilities,omitempty"`
	// RequestFull lists the section identifiers (subset of the closed
	// SectionXxx constants) whose stored server-side hash differs from
	// what the agent shipped. Empty array == nothing changed, agent stays
	// quiet. Only meaningful when HashGate is true.
	RequestFull []string `json:"requestFull,omitempty"`
	// Servers older than 2.1.4 omit HostID.
	HostID         string `json:"hostId,omitempty"`
	HostIDMismatch bool   `json:"hostIdMismatch,omitempty"`
}

// UpdateResponse represents server update response
type UpdateResponse struct {
	Message           string             `json:"message"`
	PackagesProcessed int                `json:"packagesProcessed"`
	UpdatesAvailable  int                `json:"updatesAvailable,omitempty"`
	SecurityUpdates   int                `json:"securityUpdates,omitempty"`
	AutoUpdate        *AutoUpdateInfo    `json:"autoUpdate,omitempty"`
	CrontabUpdate     *CrontabUpdateInfo `json:"crontabUpdate,omitempty"`
	HostID            string             `json:"hostId,omitempty"`
}

// AutoUpdateInfo represents agent auto-update information
type AutoUpdateInfo struct {
	ShouldUpdate   bool   `json:"shouldUpdate"`
	LatestVersion  string `json:"latestVersion"`
	CurrentVersion string `json:"currentVersion"`
	Message        string `json:"message"`
}

// CrontabUpdateInfo represents crontab update information
type CrontabUpdateInfo struct {
	ShouldUpdate bool   `json:"shouldUpdate"`
	Message      string `json:"message"`
	Command      string `json:"command"`
}

// VersionResponse represents version check response
type VersionResponse struct {
	CurrentVersion string `json:"currentVersion"`
	DownloadURL    string `json:"downloadUrl"`
	ReleaseNotes   string `json:"releaseNotes"`
}

// UpdateIntervalResponse represents update interval response
type UpdateIntervalResponse struct {
	UpdateInterval    int   `json:"updateInterval"`
	AptDisableRetries *bool `json:"aptDisableRetries"`
}

// AgentTimestampResponse represents agent timestamp response
type AgentTimestampResponse struct {
	Version   string `json:"version"`
	Timestamp int64  `json:"timestamp"`
	Exists    bool   `json:"exists"`
}

// HostSettingsResponse represents host settings response
type HostSettingsResponse struct {
	AutoUpdate     bool `json:"auto_update"`
	HostAutoUpdate bool `json:"host_auto_update"`
}

// IntegrationStatusResponse represents integration status response from server
type IntegrationStatusResponse struct {
	Success      bool            `json:"success"`
	Integrations map[string]bool `json:"integrations"`
	// ComplianceMode carries the three-state mode ("disabled", "on-demand",
	// "enabled") that the boolean in Integrations cannot express. Empty when
	// the server predates the field.
	ComplianceMode               string `json:"compliance_mode,omitempty"`
	ComplianceOpenscapEnabled    *bool  `json:"compliance_openscap_enabled,omitempty"`
	ComplianceDockerBenchEnabled *bool  `json:"compliance_docker_bench_enabled,omitempty"`
}

// InstallEvent represents a single notable event during scanner installation
type InstallEvent struct {
	Step      string `json:"step"`
	Status    string `json:"status"` // "in_progress", "done", "failed", "skipped"
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

// IntegrationSetupStatus represents the setup status of an integration
type IntegrationSetupStatus struct {
	Integration   string                    `json:"integration"`
	Enabled       bool                      `json:"enabled"`
	Status        string                    `json:"status"` // "ready", "installing", "removing", "error"
	Message       string                    `json:"message"`
	Components    map[string]string         `json:"components,omitempty"` // Component name -> status
	ScannerInfo   *ComplianceScannerDetails `json:"scanner_info,omitempty"`
	InstallEvents []InstallEvent            `json:"install_events,omitempty"`
	InstallJobID  string                    `json:"install_job_id,omitempty"`
}

// ComplianceScannerDetails contains detailed OpenSCAP scanner information
type ComplianceScannerDetails struct {
	// OpenSCAP info
	OpenSCAPVersion   string `json:"openscap_version,omitempty"`
	OpenSCAPAvailable bool   `json:"openscap_available"`

	// SCAP Content info
	ContentFile       string `json:"content_file,omitempty"`
	ContentPackage    string `json:"content_package,omitempty"`     // e.g., "ssg-base 0.1.76"
	SSGVersion        string `json:"ssg_version,omitempty"`         // Just the version number (e.g., "0.1.76")
	SSGMinVersion     string `json:"ssg_min_version,omitempty"`     // Minimum required version for this OS
	SSGNeedsUpgrade   bool   `json:"ssg_needs_upgrade,omitempty"`   // True if upgrade is recommended
	SSGUpgradeMessage string `json:"ssg_upgrade_message,omitempty"` // Message explaining why upgrade is needed

	// Available scan profiles
	AvailableProfiles []ScanProfileInfo `json:"available_profiles,omitempty"`

	// Docker Bench info
	DockerBenchAvailable bool   `json:"docker_bench_available"`
	DockerBenchVersion   string `json:"docker_bench_version,omitempty"`

	// oscap-docker info (for Docker image CVE scanning)
	OscapDockerAvailable bool `json:"oscap_docker_available"`

	// NIST mSCP info (macOS)
	MSCPAvailable bool   `json:"mscp_available,omitempty"`
	MSCPVersion   string `json:"mscp_version,omitempty"`
	MSCPOS        string `json:"mscp_os,omitempty"`

	// Microsoft baseline info (Windows Server)
	WindowsBaselineAvailable bool   `json:"windows_baseline_available,omitempty"`
	WindowsBaselineVersion   string `json:"windows_baseline_version,omitempty"`
	WindowsBaselineOS        string `json:"windows_baseline_os,omitempty"`

	// OS info for content matching
	OSName    string `json:"os_name,omitempty"`
	OSVersion string `json:"os_version,omitempty"`
	OSFamily  string `json:"os_family,omitempty"`

	// Content compatibility
	ContentMismatch bool   `json:"content_mismatch,omitempty"`
	MismatchWarning string `json:"mismatch_warning,omitempty"`
}

// ScanProfileInfo describes an available scan profile
type ScanProfileInfo struct {
	ID          string `json:"id"`                    // Internal ID (e.g., "level1_server") or full XCCDF ID
	Name        string `json:"name"`                  // Display name (e.g., "CIS Level 1 Server")
	Description string `json:"description,omitempty"` // Brief description
	Type        string `json:"type"`                  // "openscap" or "docker-bench"
	XCCDFId     string `json:"xccdf_id,omitempty"`    // Full XCCDF profile ID
	Category    string `json:"category,omitempty"`    // Category: "cis", "stig", "pci-dss", "hipaa", etc.
}

// ComplianceScanOptions represents configurable scan options
type ComplianceScanOptions struct {
	ProfileID            string `json:"profile_id"`
	RuleID               string `json:"rule_id,omitempty"`
	EnableRemediation    bool   `json:"enable_remediation,omitempty"`
	RemediationType      string `json:"remediation_type,omitempty"`
	FetchRemoteResources bool   `json:"fetch_remote_resources,omitempty"`
	TailoringFile        string `json:"tailoring_file,omitempty"`
	OutputFormat         string `json:"output_format,omitempty"`
	Timeout              int    `json:"timeout,omitempty"`
	OpenSCAPEnabled      *bool  `json:"openscap_enabled,omitempty"`     // Per-host toggle: run OpenSCAP scans
	DockerBenchEnabled   *bool  `json:"docker_bench_enabled,omitempty"` // Per-host toggle: run Docker Bench scans
}

// Credentials holds API authentication information
type Credentials struct {
	APIID  string `yaml:"api_id" mapstructure:"api_id"`
	APIKey string `yaml:"api_key" mapstructure:"api_key"`
}

// Config represents agent configuration
type Config struct {
	PatchmonServer            string                  `yaml:"patchmon_server" mapstructure:"patchmon_server"`
	APIVersion                string                  `yaml:"api_version" mapstructure:"api_version"`
	CredentialsFile           string                  `yaml:"credentials_file" mapstructure:"credentials_file"`
	LogFile                   string                  `yaml:"log_file" mapstructure:"log_file"`
	LogLevel                  string                  `yaml:"log_level" mapstructure:"log_level"`
	SkipSSLVerify             bool                    `yaml:"skip_ssl_verify" mapstructure:"skip_ssl_verify"`
	UpdateInterval            int                     `yaml:"update_interval" mapstructure:"update_interval"`                             // Interval in minutes
	ReportOffset              int                     `yaml:"report_offset" mapstructure:"report_offset"`                                 // Offset in seconds
	PackageCacheRefreshMode   string                  `yaml:"package_cache_refresh_mode" mapstructure:"package_cache_refresh_mode"`       // always, if_stale, never
	PackageCacheRefreshMaxAge int                     `yaml:"package_cache_refresh_max_age" mapstructure:"package_cache_refresh_max_age"` // minutes
	Integrations              map[string]interface{}  `yaml:"integrations" mapstructure:"integrations"`                                   // Supports bool for simple integrations, string for compliance mode
	DockerUpdateCheck         DockerUpdateCheckConfig `yaml:"docker_update_check" mapstructure:"docker_update_check"`
	APKSecDB                  APKSecDBConfig          `yaml:"apk_secdb" mapstructure:"apk_secdb"`
	AppStore                  AppStoreConfig          `yaml:"app_store" mapstructure:"app_store"`
	MacOS                     MacOSConfig             `yaml:"macos" mapstructure:"macos"`
	Apt                       AptConfig               `yaml:"apt" mapstructure:"apt"`
	HostID                    string                  `yaml:"host_id" mapstructure:"host_id"`
	ConfigVersion             string                  `yaml:"config_version" mapstructure:"config_version"`
}

// MacOSConfig holds macOS-only agent settings.
type MacOSConfig struct {
	InstallTools *bool `yaml:"install_tools" mapstructure:"install_tools"`
}

// AppStoreConfig controls the macOS App Store update lookup.
type AppStoreConfig struct {
	LookupEnabled *bool `yaml:"lookup_enabled" mapstructure:"lookup_enabled"`
}

// APKSecDBConfig controls the Alpine secdb lookup that flags security updates.
type APKSecDBConfig struct {
	Enabled *bool `yaml:"enabled" mapstructure:"enabled"`
}

// AptConfig controls apt-specific patching behaviour on Debian/Ubuntu hosts.
type AptConfig struct {
	// nil means true.
	DisableRetries *bool `yaml:"disable_retries" mapstructure:"disable_retries"`
}

// DockerUpdateCheckConfig controls the agent-side Docker image update check.
type DockerUpdateCheckConfig struct {
	Enabled       *bool `yaml:"enabled" mapstructure:"enabled"`
	IntervalHours int   `yaml:"interval_hours" mapstructure:"interval_hours"`
}
