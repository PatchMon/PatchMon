// Package vulninv collects the host inventory the server matches against CVE data: packages, kernel,
// pending fixes, unmanaged binaries, listening ports, firewall, users and websites. Only derived
// states leave the host, never password hashes or key material.
package vulninv

// SchemaVersion is the inventory payload schema the server expects.
const SchemaVersion = 1

// Inventory is the payload posted to /api/v1/hosts/vuln-inventory.
type Inventory struct {
	Schema          int              `json:"schema"`
	CollectedAt     string           `json:"collected_at"`
	AgentVersion    string           `json:"agent_version"`
	OS              OSInfo           `json:"os"`
	Kernel          Kernel           `json:"kernel"`
	Packages        []Package        `json:"packages"`
	PendingFixCVEs  []PendingFix     `json:"pending_fix_cves"`
	Unmanaged       []Unmanaged      `json:"unmanaged"`
	Listening       []Listener       `json:"listening"`
	Firewall        Firewall         `json:"firewall"`
	Users           []User           `json:"users"`
	Websites        []Website        `json:"websites"`
	CollectorErrors []CollectorError `json:"collector_errors"`
}

// OSInfo identifies the distribution.
type OSInfo struct {
	ID        string `json:"id"`
	VersionID string `json:"version_id"`
	Codename  string `json:"codename"`
	Family    string `json:"family"`
}

// Kernel compares the running kernel with the installed ones.
type Kernel struct {
	Running        string   `json:"running"`
	Installed      []string `json:"installed"`
	RebootRequired bool     `json:"reboot_required"`
	// RunningVersion is the package version of the running kernel, as the kernel itself names it on Debian and Ubuntu.
	RunningVersion string `json:"running_version,omitempty"`
	// Fixes are the versions between the running and the newest installed kernel, with the CVEs its changelog names.
	Fixes []KernelFix `json:"fixes,omitempty"`
}

// KernelFix is one version of a kernel and the CVEs it fixes.
type KernelFix struct {
	Version string   `json:"version"`
	CVEs    []string `json:"cves"`
}

// Package is one installed package or application; a macOS application or Homebrew formula carries a CPE instead of a purl.
type Package struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Source        string `json:"source,omitempty"`
	SourceVersion string `json:"source_version,omitempty"`
	Arch          string `json:"arch,omitempty"`
	PURL          string `json:"purl,omitempty"`
	CPE           string `json:"cpe,omitempty"`
	// Held is whether the host keeps the package at its version.
	Held bool `json:"held,omitempty"`
}

// PendingFix lists the CVEs a pending package update says it fixes.
type PendingFix struct {
	Package          string   `json:"package"`
	CandidateVersion string   `json:"candidate_version"`
	CVEs             []string `json:"cves"`
	Source           string   `json:"source"`
}

// Unmanaged is a running executable no package owns.
type Unmanaged struct {
	Path    string   `json:"path"`
	PID     int      `json:"pid"`
	Process string   `json:"process"`
	User    string   `json:"user"`
	SHA256  string   `json:"sha256,omitempty"`
	Kind    string   `json:"kind"`
	PURLs   []string `json:"purls"`
	CPE     string   `json:"cpe,omitempty"`
	Version string   `json:"version,omitempty"`
}

// Listener is one listening socket.
type Listener struct {
	Proto   string `json:"proto"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	Process string `json:"process,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Package string `json:"package,omitempty"`
	Public  bool   `json:"public"`
}

// Firewall is the state of the active host firewall.
type Firewall struct {
	Backend        string         `json:"backend"`
	Active         bool           `json:"active"`
	DefaultInbound string         `json:"default_inbound"`
	Rules          []FirewallRule `json:"rules"`
}

// FirewallRule is one inbound rule, parsed where possible.
type FirewallRule struct {
	Raw    string `json:"raw"`
	Port   string `json:"port,omitempty"`
	Action string `json:"action,omitempty"`
	Source string `json:"source,omitempty"`
}

// User is a local account with derived security states only.
type User struct {
	Name              string  `json:"name"`
	UID               int     `json:"uid"`
	Shell             string  `json:"shell"`
	Password          string  `json:"password"`
	LastLogin         *string `json:"last_login"`
	Sudo              bool    `json:"sudo"`
	HasAuthorizedKeys bool    `json:"has_authorized_keys"`
}

// Website is one virtual host served by nginx or Apache.
type Website struct {
	Server        string   `json:"server"`
	ServerVersion string   `json:"server_version,omitempty"`
	ServerNames   []string `json:"server_names"`
	Listen        []string `json:"listen"`
	Root          string   `json:"root,omitempty"`
	TLS           *TLSInfo `json:"tls,omitempty"`
	ConfigFile    string   `json:"config_file,omitempty"`
}

// TLSInfo describes the certificate a website serves.
type TLSInfo struct {
	CertPath string `json:"cert_path"`
	NotAfter string `json:"not_after,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
}

// CollectorError records a collector that failed or timed out.
type CollectorError struct {
	Collector string `json:"collector"`
	Error     string `json:"error"`
}

// Options configures a collection run.
type Options struct {
	AgentVersion string
}

func newInventory(agentVersion string) *Inventory {
	return &Inventory{
		Schema:          SchemaVersion,
		AgentVersion:    agentVersion,
		Kernel:          Kernel{Installed: []string{}},
		Packages:        []Package{},
		PendingFixCVEs:  []PendingFix{},
		Unmanaged:       []Unmanaged{},
		Listening:       []Listener{},
		Firewall:        Firewall{Backend: "none", DefaultInbound: "unknown", Rules: []FirewallRule{}},
		Users:           []User{},
		Websites:        []Website{},
		CollectorErrors: []CollectorError{},
	}
}
