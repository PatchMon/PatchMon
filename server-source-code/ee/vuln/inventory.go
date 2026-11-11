package vuln

import (
	"errors"
	"regexp"
)

// Inventory is the agent payload posted to /api/v1/hosts/vuln-inventory (schema 1).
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

// Kernel is the running and installed kernel versions.
type Kernel struct {
	Running        string   `json:"running"`
	Installed      []string `json:"installed"`
	RebootRequired bool     `json:"reboot_required"`
}

// Package is one installed OS package.
type Package struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	Source        string `json:"source,omitempty"`
	SourceVersion string `json:"source_version,omitempty"`
	Arch          string `json:"arch,omitempty"`
	PURL          string `json:"purl,omitempty"`
}

// PendingFix is a pending package update and the CVEs its changelog names.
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

// Firewall is the state of the host firewall.
type Firewall struct {
	Backend        string         `json:"backend"`
	Active         bool           `json:"active"`
	DefaultInbound string         `json:"default_inbound"`
	Rules          []FirewallRule `json:"rules"`
}

// FirewallRule is one inbound rule.
type FirewallRule struct {
	Raw    string `json:"raw"`
	Port   string `json:"port,omitempty"`
	Action string `json:"action,omitempty"`
	Source string `json:"source,omitempty"`
}

// User is a local account with derived states only.
type User struct {
	Name              string  `json:"name"`
	UID               int     `json:"uid"`
	Shell             string  `json:"shell"`
	Password          string  `json:"password"`
	LastLogin         *string `json:"last_login"`
	Sudo              bool    `json:"sudo"`
	HasAuthorizedKeys bool    `json:"has_authorized_keys"`
}

// Website is one nginx or Apache virtual host.
type Website struct {
	Server        string   `json:"server"`
	ServerVersion string   `json:"server_version,omitempty"`
	ServerNames   []string `json:"server_names"`
	Listen        []string `json:"listen"`
	Root          string   `json:"root,omitempty"`
	TLS           *TLSInfo `json:"tls,omitempty"`
	ConfigFile    string   `json:"config_file,omitempty"`
}

// TLSInfo is the certificate a website serves.
type TLSInfo struct {
	CertPath string `json:"cert_path"`
	NotAfter string `json:"not_after,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
}

// CollectorError is a collector that failed or timed out on the host.
type CollectorError struct {
	Collector string `json:"collector"`
	Error     string `json:"error"`
}

var cveIDPattern = regexp.MustCompile(`^CVE-\d{4}-\d{4,7}$`)

const (
	maxShortField    = 512
	maxLongField     = 1024
	maxStringBudget  = 3 << 20
	maxCVEsPerUpdate = 5000
	maxCVEsTotal     = 20000
)

// validate bounds every array, every string and the total string size, and accepts only well-formed CVE ids.
func (inv *Inventory) validate() error {
	if len(inv.Packages) > 50000 || len(inv.PendingFixCVEs) > 20000 || len(inv.Unmanaged) > 2000 ||
		len(inv.Listening) > 20000 || len(inv.Users) > 20000 || len(inv.Websites) > 5000 ||
		len(inv.Firewall.Rules) > 20000 || len(inv.CollectorErrors) > 200 || len(inv.Kernel.Installed) > 100 {
		return errors.New("too many entries")
	}
	budget := 0
	ok := true
	str := func(s string, limit int) {
		budget += len(s)
		if len(s) > limit {
			ok = false
		}
	}
	short := func(ss ...string) {
		for _, s := range ss {
			str(s, maxShortField)
		}
	}
	str(inv.CollectedAt, 64)
	short(inv.AgentVersion, inv.OS.ID, inv.OS.VersionID, inv.OS.Codename, inv.OS.Family, inv.Kernel.Running)
	short(inv.Kernel.Installed...)
	for _, p := range inv.Packages {
		short(p.Name, p.Version, p.Source, p.SourceVersion, p.Arch)
		str(p.PURL, maxLongField)
	}
	cves := 0
	for _, p := range inv.PendingFixCVEs {
		short(p.Package, p.CandidateVersion, p.Source)
		if len(p.CVEs) > maxCVEsPerUpdate {
			return errors.New("too many CVEs for one update")
		}
		cves += len(p.CVEs)
		for _, c := range p.CVEs {
			if !cveIDPattern.MatchString(c) {
				return errors.New("malformed CVE id")
			}
		}
	}
	if cves > maxCVEsTotal*2 {
		return errors.New("too many CVEs")
	}
	purls := 0
	for _, u := range inv.Unmanaged {
		short(u.Path, u.Process, u.User, u.SHA256, u.Kind, u.Version)
		str(u.CPE, maxLongField)
		purls += len(u.PURLs)
		for _, x := range u.PURLs {
			str(x, maxLongField)
		}
	}
	if purls > 20000 {
		return errors.New("too many purls")
	}
	for _, l := range inv.Listening {
		short(l.Proto, l.Address, l.Process, l.Package)
	}
	short(inv.Firewall.Backend, inv.Firewall.DefaultInbound)
	for _, r := range inv.Firewall.Rules {
		str(r.Raw, maxLongField)
		short(r.Port, r.Action, r.Source)
	}
	for _, u := range inv.Users {
		short(u.Name, u.Shell, u.Password)
		if u.LastLogin != nil {
			str(*u.LastLogin, 64)
		}
	}
	for _, w := range inv.Websites {
		short(w.Server, w.ServerVersion, w.Root, w.ConfigFile)
		short(w.ServerNames...)
		short(w.Listen...)
		if w.TLS != nil {
			short(w.TLS.CertPath, w.TLS.NotAfter, w.TLS.Issuer)
		}
	}
	for _, e := range inv.CollectorErrors {
		short(e.Collector)
		str(e.Error, maxLongField)
	}
	if !ok {
		return errors.New("a field is too long")
	}
	if budget > maxStringBudget {
		return errors.New("inventory text is too large")
	}
	return nil
}
