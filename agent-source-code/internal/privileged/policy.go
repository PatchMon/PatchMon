package privileged

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"patchmon-agent/internal/hypervisor"

	"go.yaml.in/yaml/v3"
)

// Policy modes.
const (
	ModeFull         = "full"
	ModeSecurityOnly = "security-only"
	ModeReportOnly   = "report-only"
)

// Policy is the root-owned host policy in policy.yaml.
type Policy struct {
	Mode              string
	RunAsRoot         bool
	AllowCompliance   bool
	AllowRemediation  bool
	AllowDockerSocket bool
	// AllowVulnInventory lets the helper collect the vulnerability inventory as root.
	AllowVulnInventory bool
	// AllowRemoteSCAPFetch lets OpenSCAP fetch remote resources referenced by content.
	AllowRemoteSCAPFetch bool
	// MacOSMasDropRoot runs the bundled mas fully as the console user (experimental, macOS only).
	MacOSMasDropRoot bool
	// MacOSAppStoreInstall lets the agent install App Store packages macOS refuses to let mas install. It applies only with MacOSMasDropRoot.
	MacOSAppStoreInstall bool
	// AllowReboot lets the server restart the host.
	AllowReboot bool
	// AllowGuestInventory lets the helper list the hypervisor's guests.
	AllowGuestInventory bool
	// AllowGuestSnapshots lets the helper check guests and take and remove PatchMon's own snapshots of them.
	AllowGuestSnapshots bool
	// GuestSnapshotMaxUsedPercent is the storage use at which no new snapshot is taken.
	GuestSnapshotMaxUsedPercent int
	// AllowPackageCleanup lets the server remove unused packages and clean the package cache.
	AllowPackageCleanup bool
	// AllowPackagePurge lets that removal also delete the packages' configuration files; it must be written as true.
	AllowPackagePurge bool
	// AllowHooks lets patch runs execute the root-owned hook scripts.
	AllowHooks bool
	// HooksRemoteManaged lets the server change AllowHooks remotely.
	HooksRemoteManaged bool
	// RevocationURL is an HTTPS URL the helper polls for root-signed key bundles; empty disables it.
	RevocationURL string
	// Forced is set when the file could not be trusted or parsed and report-only was imposed.
	Forced bool
	// FromFile is set when a policy.yaml exists on the host, whether or not it could be trusted.
	FromFile bool
	// Set records allow_* keys written in the file; security-only needs them explicit.
	ComplianceSet, RemediationSet, DockerSocketSet, VulnInventorySet, RebootSet, PackageCleanupSet, PackagePurgeSet, GuestInventorySet bool
}

// DefaultPolicy applies when policy.yaml is missing.
func DefaultPolicy() Policy {
	return Policy{
		Mode:                ModeFull,
		AllowCompliance:     true,
		AllowRemediation:    true,
		AllowVulnInventory:  true,
		AllowReboot:         true,
		AllowPackageCleanup: true,
		AllowGuestInventory: true,

		GuestSnapshotMaxUsedPercent: hypervisor.DefaultMaxUsedPercent,
	}
}

// DefaultPolicyYAML is what harden writes when policy.yaml is missing.
func DefaultPolicyYAML(runAsRoot, allowDockerSocket bool) []byte {
	return fmt.Appendf(nil, `mode: full
run_as_root: %t
allow_compliance: true
allow_remediation: true
allow_vuln_inventory: true
allow_docker_socket: %t
allow_remote_scap_fetch: false
allow_reboot: true
allow_package_cleanup: true
allow_package_purge: false
allow_hooks: false
hooks_remote_managed: false
allow_guest_inventory: true
allow_guest_snapshots: false
`, runAsRoot, allowDockerSocket)
}

// DefaultMacPolicyYAML is what a new macOS install writes when policy.yaml is
// missing: the defaults plus App Store updates without root and the install step.
func DefaultMacPolicyYAML() []byte {
	return []byte("macos_mas_drop_root: true\nmacos_appstore_install: true\n")
}

// ReportOnlyPolicy is the policy imposed when the policy file cannot be trusted.
func ReportOnlyPolicy() Policy {
	return reportOnlyPolicy()
}

func reportOnlyPolicy() Policy {
	return Policy{Mode: ModeReportOnly, Forced: true, FromFile: true, GuestSnapshotMaxUsedPercent: hypervisor.DefaultMaxUsedPercent}
}

// LoadPolicy reads path: missing gives the defaults, untrusted or unparseable gives report-only.
func LoadPolicy(path string) (Policy, []string) {
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultPolicy(), nil
	}
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot stat %s (%v); treating as report-only", path, err)}
	}
	if before.Mode()&fs.ModeSymlink != 0 {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s is a symlink; treating as report-only", path)}
	}
	if !before.Mode().IsRegular() {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s is not a regular file; treating as report-only", path)}
	}
	f, err := openPolicyFile(path)
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot open %s (%v); treating as report-only", path, err)}
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot stat %s (%v); treating as report-only", path, err)}
	}
	if !os.SameFile(before, info) {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s was replaced while it was being read; treating as report-only", path)}
	}
	if why := untrustedPolicyFile(info); why != "" {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s %s; treating as report-only", path, why)}
	}
	if extraHardLinks(info) && !rootOnlyDir(filepath.Dir(path)) {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s has more than one hard link; treating as report-only", path)}
	}
	data, err := io.ReadAll(io.LimitReader(f, 64<<10+1))
	if err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("cannot read %s (%v); treating as report-only", path, err)}
	}
	if len(data) > 64<<10 {
		return reportOnlyPolicy(), []string{fmt.Sprintf("%s is larger than 64 KiB; treating as report-only", path)}
	}
	return ParsePolicy(data)
}

// ParsePolicy parses policy YAML. Unknown keys are reported and ignored.
func ParsePolicy(data []byte) (Policy, []string) {
	p := DefaultPolicy()
	var raw map[string]any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return reportOnlyPolicy(), []string{fmt.Sprintf("policy does not parse (%v); treating as report-only", err)}
	}
	var warnings []string
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := raw[k]
		switch k {
		case "mode":
			s, ok := v.(string)
			s = strings.TrimSpace(s)
			if !ok || (s != ModeFull && s != ModeSecurityOnly && s != ModeReportOnly) {
				return reportOnlyPolicy(), append(warnings, fmt.Sprintf("policy mode %v is not full, security-only or report-only; treating as report-only", v))
			}
			p.Mode = s
		case "revocation_url":
			u, ok := v.(string)
			u = strings.TrimSpace(u)
			if !ok || (u != "" && !ValidRevocationURL(u)) {
				warnings = append(warnings, "policy revocation_url must be an https:// URL; it was ignored")
				continue
			}
			p.RevocationURL = u
		case "guest_snapshot_max_used_percent":
			n, ok := v.(int)
			if !ok || n < 50 || n > 95 {
				return reportOnlyPolicy(), append(warnings, "policy guest_snapshot_max_used_percent must be a whole number from 50 to 95; treating as report-only")
			}
			p.GuestSnapshotMaxUsedPercent = n
		case "run_as_root", "allow_compliance", "allow_remediation", "allow_docker_socket", "allow_remote_scap_fetch", "macos_mas_drop_root", "macos_appstore_install", "allow_vuln_inventory",
			"allow_reboot", "allow_package_cleanup", "allow_package_purge", "allow_hooks", "hooks_remote_managed", "allow_guest_inventory", "allow_guest_snapshots":
			b, ok := v.(bool)
			if !ok {
				return reportOnlyPolicy(), append(warnings, fmt.Sprintf("policy %s must be true or false; treating as report-only", k))
			}
			switch k {
			case "run_as_root":
				p.RunAsRoot = b
			case "allow_compliance":
				p.AllowCompliance, p.ComplianceSet = b, true
			case "allow_remediation":
				p.AllowRemediation, p.RemediationSet = b, true
			case "allow_docker_socket":
				p.AllowDockerSocket, p.DockerSocketSet = b, true
			case "allow_vuln_inventory":
				p.AllowVulnInventory, p.VulnInventorySet = b, true
			case "allow_remote_scap_fetch":
				p.AllowRemoteSCAPFetch = b
			case "macos_mas_drop_root":
				p.MacOSMasDropRoot = b
			case "macos_appstore_install":
				p.MacOSAppStoreInstall = b
			case "allow_reboot":
				p.AllowReboot, p.RebootSet = b, true
			case "allow_package_cleanup":
				p.AllowPackageCleanup, p.PackageCleanupSet = b, true
			case "allow_package_purge":
				p.AllowPackagePurge, p.PackagePurgeSet = b, true
			case "allow_hooks":
				p.AllowHooks = b
			case "hooks_remote_managed":
				p.HooksRemoteManaged = b
			case "allow_guest_inventory":
				p.AllowGuestInventory, p.GuestInventorySet = b, true
			case "allow_guest_snapshots":
				p.AllowGuestSnapshots = b
			}
		default:
			warnings = append(warnings, fmt.Sprintf("policy key %q is not recognised and was ignored", k))
		}
	}
	p.FromFile = true
	return p, warnings
}

// CheckVulnInventory returns why the policy refuses vulnerability collection, or nil; outside full mode it needs allow_vuln_inventory: true.
func (p Policy) CheckVulnInventory() error {
	if p.Mode != ModeFull && !p.VulnInventorySet {
		return fmt.Errorf("host policy is %s, so %s needs allow_vuln_inventory: true written in %s", p.Mode, OpVulnCollect, PolicyPath)
	}
	if !p.AllowVulnInventory {
		return fmt.Errorf("host policy sets allow_vuln_inventory: false in %s, so the vulnerability inventory was not collected", PolicyPath)
	}
	return nil
}

// CheckGuestInventory returns why the policy refuses listing guests, or nil; outside full mode it needs allow_guest_inventory: true.
func (p Policy) CheckGuestInventory() error {
	if p.Mode != ModeFull && !p.GuestInventorySet {
		return fmt.Errorf("host policy is %s, so %s needs allow_guest_inventory: true written in %s", p.Mode, OpGuestList, PolicyPath)
	}
	if !p.AllowGuestInventory {
		return fmt.Errorf("host policy sets allow_guest_inventory: false in %s, so the guests were not listed", PolicyPath)
	}
	return nil
}

// CheckGuestSnapshots returns why the policy refuses working on guests, or nil. It needs allow_guest_snapshots: true
// in every mode, and report-only refuses it even then.
func (p Policy) CheckGuestSnapshots() error {
	if p.Mode == ModeReportOnly {
		return fmt.Errorf("host policy is %s in %s, so guest snapshots were refused", p.Mode, PolicyPath)
	}
	if !p.AllowGuestSnapshots {
		return fmt.Errorf("guest snapshots need allow_guest_snapshots: true written in %s", PolicyPath)
	}
	return nil
}

// CheckCleanup returns why the policy refuses removing unused packages or cleaning the package cache, or nil.
func (p Policy) CheckCleanup() error {
	if p.Mode == ModeReportOnly {
		return fmt.Errorf("host policy is %s in %s, so package cleanup was refused", p.Mode, PolicyPath)
	}
	if p.Mode == ModeSecurityOnly && !p.PackageCleanupSet {
		return fmt.Errorf("host policy is security-only, so package cleanup needs allow_package_cleanup: true written in %s", PolicyPath)
	}
	if !p.AllowPackageCleanup {
		return fmt.Errorf("host policy sets allow_package_cleanup: false in %s, so package cleanup was refused", PolicyPath)
	}
	return nil
}

// CheckPurge returns why the policy refuses deleting removed packages' configuration files, or nil.
// Purge needs allow_package_purge: true written in the file in every mode, and package cleanup allowed.
func (p Policy) CheckPurge() error {
	if err := p.CheckCleanup(); err != nil {
		return err
	}
	if !p.PackagePurgeSet || !p.AllowPackagePurge {
		return fmt.Errorf("purge deletes configuration files, so it needs allow_package_purge: true written in %s", PolicyPath)
	}
	return nil
}

// CheckLocal is Check for an agent doing compliance work itself: requests are refused only when policy.yaml exists.
func (p Policy) CheckLocal(req *Request) error {
	if !p.FromFile {
		return nil
	}
	return p.Check(req)
}

// Check returns why the policy refuses req, or nil.
func (p Policy) Check(req *Request) error {
	switch req.Op {
	case OpVersion, OpMachineID, OpAgentRestart, OpAgentUpdate, OpTrustUpdate:
		return nil
	case OpGuestList:
		// The handler applies CheckGuestInventory: a refusal still has to reach the server, without any guest.
		return nil
	case OpGuestReadProof, OpGuestCheck, OpGuestSnapshotCreate, OpGuestSnapshotStatus, OpGuestSnapshotDelete:
		return p.CheckGuestSnapshots()
	case OpVulnCollect:
		return p.CheckVulnInventory()
	case OpDockerRevoke:
		if p.Check(&Request{Op: OpDockerGrant}) == nil {
			return fmt.Errorf("host policy allows the Docker socket in %s, so %s was refused", PolicyPath, req.Op)
		}
		return nil
	}
	if p.Mode == ModeReportOnly && req.Mutating() {
		return refused(req.Op, p)
	}
	explicit := func(set, allowed bool, key string) error {
		if p.Mode == ModeSecurityOnly && !set {
			return fmt.Errorf("host policy is security-only, so %s needs %s: true written in /etc/patchmon/policy.yaml", req.Op, key)
		}
		if !allowed {
			return fmt.Errorf("host policy sets %s: false in /etc/patchmon/policy.yaml, so %s was refused", key, req.Op)
		}
		return nil
	}
	switch req.Op {
	case OpPkgRefresh:
		return nil
	case OpPkgPatch:
		if req.DryRun || p.Mode == ModeFull {
			return nil
		}
		if SecurityOnlySupported(req.Manager) {
			return nil
		}
		return fmt.Errorf("host policy is security-only, and %s cannot limit an upgrade to security updates. Nothing was changed. Patch this host from the shell, or change mode in /etc/patchmon/policy.yaml", req.Manager)
	case OpComplianceInstall:
		return explicit(p.ComplianceSet, p.AllowCompliance, "allow_compliance")
	case OpSSGUpdate, OpDockerBench:
		return explicit(p.ComplianceSet, p.AllowCompliance, "allow_compliance")
	case OpOscapScan:
		if !p.AllowCompliance {
			return fmt.Errorf("host policy sets allow_compliance: false in /etc/patchmon/policy.yaml, so the OpenSCAP scan was refused")
		}
		if req.FetchRemote && !p.AllowRemoteSCAPFetch {
			return fmt.Errorf("host policy does not set allow_remote_scap_fetch: true in /etc/patchmon/policy.yaml, so the scan may not fetch remote resources")
		}
		if req.Remediate {
			return explicit(p.RemediationSet, p.AllowRemediation, "allow_remediation")
		}
		return nil
	case OpDockerGrant:
		return explicit(p.DockerSocketSet, p.AllowDockerSocket, "allow_docker_socket")
	case OpSystemReboot:
		return explicit(p.RebootSet, p.AllowReboot, "allow_reboot")
	}
	return fmt.Errorf("op %q is not permitted", req.Op)
}

// Permissions is the effective host policy the agent reports to the server, which only displays it.
type Permissions struct {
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
	AllowGuestInventory bool   `json:"allow_guest_inventory"`
	AllowGuestSnapshots bool   `json:"allow_guest_snapshots"`

	GuestSnapshotMaxUsedPercent int `json:"guest_snapshot_max_used_percent"`
}

// Effective reports what the policy actually permits, after mode and explicit-key rules.
func (p Policy) Effective(privsep bool) Permissions {
	// Without the helper, compliance is enforced only when policy.yaml exists; the Docker socket key only governs the helper's grant.
	complianceAllowed := !privsep && !p.FromFile || p.Check(&Request{Op: OpComplianceInstall}) == nil
	dockerAllowed := !privsep || p.Check(&Request{Op: OpDockerGrant}) == nil
	cleanup := p.CheckCleanup() == nil
	return Permissions{
		Mode:                p.Mode,
		Privsep:             privsep,
		AllowReboot:         p.Check(&Request{Op: OpSystemReboot}) == nil,
		AllowPackageCleanup: cleanup,
		AllowPackagePurge:   p.CheckPurge() == nil,
		AllowHooks:          p.Mode != ModeReportOnly && p.AllowHooks,
		HooksRemoteManaged:  p.HooksRemoteManaged,
		Forced:              p.Forced,
		AllowCompliance:     complianceAllowed,
		AllowDockerSocket:   dockerAllowed,
		AllowVulnInventory:  p.CheckVulnInventory() == nil,
		AllowGuestInventory: p.CheckGuestInventory() == nil,
		AllowGuestSnapshots: p.CheckGuestSnapshots() == nil,

		GuestSnapshotMaxUsedPercent: p.GuestSnapshotMaxUsedPercent,
	}
}

// SecurityOnlySupported reports whether manager can restrict a patch run to security updates.
func SecurityOnlySupported(manager string) bool {
	return manager == "dnf" || manager == "yum"
}

func refused(op string, p Policy) error {
	what := op
	switch op {
	case OpPkgPatch:
		what = "patching"
	case OpPkgRefresh:
		what = "package cache refresh"
	}
	return fmt.Errorf("host policy is %s in /etc/patchmon/policy.yaml, so %s was refused. Nothing was changed", p.Mode, what)
}

// ValidRevocationURL accepts an absolute https URL with a host and no credentials.
func ValidRevocationURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 2048 && u.Scheme == "https" && u.Host != "" && u.User == nil && u.Fragment == ""
}
