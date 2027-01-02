package vuln

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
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
	// RunningVersion is the package version of the running kernel, as the kernel itself names it.
	RunningVersion string `json:"running_version,omitempty"`
	// Fixes are the versions between the running and the newest installed kernel, with the CVEs its changelog names.
	Fixes []KernelFix `json:"fixes,omitempty"`
}

// KernelFix is one version of a kernel and the CVEs it fixes.
type KernelFix struct {
	Version string   `json:"version"`
	CVEs    []string `json:"cves"`
}

// Package is one installed package; a macOS application or Homebrew formula carries a CPE instead of a purl.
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
	maxCVEsTotal     = 40000
	maxPURLsTotal    = 20000
)

// inventoryArrays caps the total elements of each array path across the payload, counted before decoding.
var inventoryArrays = map[string]int{
	"packages": 50000, "pending_fix_cves": 20000, "pending_fix_cves.cves": 2 * maxCVEsTotal,
	"unmanaged": 2000, "unmanaged.purls": 2 * maxPURLsTotal, "listening": 20000, "users": 20000,
	"websites": 5000, "websites.server_names": 20000, "websites.listen": 20000,
	"firewall.rules": 20000, "collector_errors": 200, "kernel.installed": 100, "kernel.fixes": 1000, "kernel.fixes.cves": 2 * maxCVEsPerUpdate,
}

var inventoryShape = jsonlimit.For[Inventory](inventoryArrays)

func unmarshalInventory(raw []byte) (*Inventory, error) {
	inv := &Inventory{
		Packages: []Package{}, PendingFixCVEs: []PendingFix{}, Unmanaged: []Unmanaged{}, Listening: []Listener{}, Users: []User{},
		Websites: []Website{}, CollectorErrors: []CollectorError{}, Firewall: Firewall{Rules: []FirewallRule{}},
	}
	if err := inventoryShape.Decode(raw, inv); err != nil {
		var limit *jsonlimit.LimitError
		if errors.Is(err, jsonlimit.ErrInvalid) || errors.Is(err, jsonlimit.ErrDepth) || errors.As(err, &limit) {
			return nil, err
		}
		return nil, errors.New("not an inventory")
	}
	return inv, nil
}

// decodeInventory decodes and bounds an agent inventory. It returns the bytes to store: raw, or a re-encoding when bound changed something.
func decodeInventory(raw []byte) (*Inventory, []byte, error) {
	inv, err := unmarshalInventory(raw)
	if err != nil {
		return nil, nil, err
	}
	if inv.Schema != 1 {
		return nil, nil, errors.New("unsupported schema")
	}
	notes, err := inv.bound()
	if err != nil {
		return nil, nil, err
	}
	if len(notes) == 0 {
		return inv, raw, nil
	}
	note := CollectorError{Collector: "server", Error: "the server trimmed the inventory: " + strings.Join(notes, "; ")}
	if n := len(inv.CollectorErrors); n >= inventoryArrays["collector_errors"] {
		inv.CollectorErrors[n-1] = note
	} else {
		inv.CollectorErrors = append(inv.CollectorErrors, note)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(inv); err != nil {
		return nil, nil, err
	}
	return inv, bytes.TrimSpace(buf.Bytes()), nil
}

func cut(s *string, limit int) bool {
	if len(*s) <= limit {
		return false
	}
	v := (*s)[:limit]
	for len(v) > 0 && !utf8.ValidString(v) {
		v = v[:len(v)-1]
	}
	*s = v
	return true
}

// bound trims over-long strings, drops malformed CVE ids and trims over-long CVE and purl lists, returning what it changed.
// Only a string total over maxStringBudget is refused.
func (inv *Inventory) bound() ([]string, error) {
	budget, long := 0, 0
	str := func(s *string, limit int) {
		if cut(s, limit) {
			long++
		}
		budget += len(*s)
	}
	short := func(ss ...*string) {
		for _, s := range ss {
			str(s, maxShortField)
		}
	}
	var notes []string
	str(&inv.CollectedAt, 64)
	short(&inv.AgentVersion, &inv.OS.ID, &inv.OS.VersionID, &inv.OS.Codename, &inv.OS.Family, &inv.Kernel.Running)
	for i := range inv.Kernel.Installed {
		short(&inv.Kernel.Installed[i])
	}
	for i := range inv.Packages {
		p := &inv.Packages[i]
		short(&p.Name, &p.Version, &p.Source, &p.SourceVersion, &p.Arch)
		str(&p.PURL, maxLongField)
		str(&p.CPE, maxLongField)
	}
	cves, badIDs, cutCVEs := 0, 0, 0
	for i := range inv.PendingFixCVEs {
		p := &inv.PendingFixCVEs[i]
		short(&p.Package, &p.CandidateVersion, &p.Source)
		kept := p.CVEs[:0]
		for _, c := range p.CVEs {
			switch {
			case !cveIDPattern.MatchString(c):
				badIDs++
			case len(kept) >= maxCVEsPerUpdate || cves >= maxCVEsTotal:
				cutCVEs++
			default:
				kept = append(kept, c)
				cves++
			}
		}
		p.CVEs = kept
	}
	short(&inv.Kernel.RunningVersion)
	fixes := 0
	for i := range inv.Kernel.Fixes {
		f := &inv.Kernel.Fixes[i]
		short(&f.Version)
		kept := f.CVEs[:0]
		for _, c := range f.CVEs {
			switch {
			case !cveIDPattern.MatchString(c):
				badIDs++
			case fixes >= maxCVEsPerUpdate:
				cutCVEs++
			default:
				kept = append(kept, c)
				fixes++
			}
		}
		f.CVEs = kept
	}
	if badIDs > 0 {
		notes = append(notes, fmt.Sprintf("dropped %d malformed CVE ids", badIDs))
	}
	if cutCVEs > 0 {
		notes = append(notes, fmt.Sprintf("dropped %d CVE ids over the limits of %d per update and %d in total", cutCVEs, maxCVEsPerUpdate, maxCVEsTotal))
	}
	purls, cutPURLs := 0, 0
	for i := range inv.Unmanaged {
		u := &inv.Unmanaged[i]
		short(&u.Path, &u.Process, &u.User, &u.SHA256, &u.Kind, &u.Version)
		str(&u.CPE, maxLongField)
		if room := maxPURLsTotal - purls; len(u.PURLs) > room {
			cutPURLs += len(u.PURLs) - max(room, 0)
			u.PURLs = u.PURLs[:max(room, 0)]
		}
		purls += len(u.PURLs)
		for j := range u.PURLs {
			str(&u.PURLs[j], maxLongField)
		}
	}
	if cutPURLs > 0 {
		notes = append(notes, fmt.Sprintf("dropped %d purls over the limit of %d", cutPURLs, maxPURLsTotal))
	}
	for i := range inv.Listening {
		l := &inv.Listening[i]
		short(&l.Proto, &l.Address, &l.Process, &l.Package)
	}
	short(&inv.Firewall.Backend, &inv.Firewall.DefaultInbound)
	for i := range inv.Firewall.Rules {
		r := &inv.Firewall.Rules[i]
		str(&r.Raw, maxLongField)
		short(&r.Port, &r.Action, &r.Source)
	}
	for i := range inv.Users {
		u := &inv.Users[i]
		short(&u.Name, &u.Shell, &u.Password)
		if u.LastLogin != nil {
			str(u.LastLogin, 64)
		}
	}
	for i := range inv.Websites {
		w := &inv.Websites[i]
		short(&w.Server, &w.ServerVersion, &w.Root, &w.ConfigFile)
		for j := range w.ServerNames {
			short(&w.ServerNames[j])
		}
		for j := range w.Listen {
			short(&w.Listen[j])
		}
		if w.TLS != nil {
			short(&w.TLS.CertPath, &w.TLS.NotAfter, &w.TLS.Issuer)
		}
	}
	for i := range inv.CollectorErrors {
		e := &inv.CollectorErrors[i]
		short(&e.Collector)
		str(&e.Error, maxLongField)
	}
	if long > 0 {
		notes = append(notes, fmt.Sprintf("shortened %d over-long fields", long))
	}
	if budget > maxStringBudget {
		return nil, errors.New("inventory text is too large")
	}
	return notes, nil
}
