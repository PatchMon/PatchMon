// Package privileged runs the agent's root-only operations in process or through the root helper.
package privileged

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/release"
)

// Operation names understood by the helper.
const (
	OpVersion           = "helper.version"
	OpPkgRefresh        = "pkg.refresh"
	OpPkgPatch          = "pkg.patch"
	OpAgentUpdate       = "agent.update"
	OpAgentRestart      = "agent.restart"
	OpComplianceInstall = "compliance.install"
	OpOscapScan         = "compliance.oscap_scan"
	OpSSGUpdate         = "compliance.ssg_update"
	OpDockerBench       = "compliance.docker_bench"
	OpDockerGrant       = "docker.grant_socket"
	OpDockerRevoke      = "docker.revoke_socket"
	OpMachineID         = "system.machine_id"
	OpTrustUpdate       = "trust.update"
	OpVulnCollect       = "vuln.collect"
	OpSystemReboot      = "system.reboot"
	OpGuestList         = "guest.list"

	OpGuestReadProof      = "guest.read_proof"
	OpGuestCheck          = "guest.check"
	OpGuestSnapshotCreate = "guest.snapshot_create"
	OpGuestSnapshotStatus = "guest.snapshot_status"
	OpGuestSnapshotDelete = "guest.snapshot_delete"
)

// MaxRebootDelaySeconds bounds system.reboot's delay_seconds.
const MaxRebootDelaySeconds = 3600

// Patch kinds for pkg.patch.
const (
	KindAll   = "all"
	KindNamed = "named"
)

// Scanner names for compliance.install.
const (
	ScannerOpenSCAP           = "openscap"
	ScannerOpenSCAPContainers = "openscap-containers"
)

// MaxRequestBytes bounds one request line, newline included.
const MaxRequestBytes = 64 << 10

const (
	maxPackages     = 2000
	maxNameLen      = 256
	maxEventLineLen = 64 << 20
)

// The hyphen must stay escaped: unescaped between two characters it becomes a range.
var (
	PackageNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+\-]*$`)
	ProfileIDPattern   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-]*$`)
	RuleIDPattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-]*$`)
	ssgFilePattern     = regexp.MustCompile(`^ssg-[a-z0-9]+-ds\.xml$`)
	ssgVersionPattern  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_\-]{0,63}$`)
	aptArchPattern     = regexp.MustCompile(`^[a-z0-9]+(?:\-[a-z0-9]+)*$`)
)

// Request is one helper operation. Every field is typed; the helper builds argv itself.
type Request struct {
	Op                string   `json:"op"`
	Manager           string   `json:"manager,omitempty"`
	Kind              string   `json:"kind,omitempty"`
	Packages          []string `json:"packages,omitempty"`
	DryRun            bool     `json:"dry_run,omitempty"`
	AptDisableRetries bool     `json:"apt_disable_retries,omitempty"`
	Signature         string   `json:"signature,omitempty"`
	Scanner           string   `json:"scanner,omitempty"`
	Profile           string   `json:"profile,omitempty"`
	Rule              string   `json:"rule,omitempty"`
	Remediate         bool     `json:"remediate,omitempty"`
	FetchRemote       bool     `json:"fetch_remote,omitempty"`
	File              string   `json:"file,omitempty"`
	Version           string   `json:"version,omitempty"`
	PullOnly          bool     `json:"pull_only,omitempty"`
	KeyBundle         string   `json:"key_bundle,omitempty"`
	DelaySeconds      int      `json:"delay_seconds,omitempty"`
	// Autoremove, Purge and CleanCache ask pkg.patch to clean up after a successful run.
	Autoremove bool `json:"autoremove,omitempty"`
	Purge      bool `json:"purge,omitempty"`
	CleanCache bool `json:"clean_cache,omitempty"`
	// AptLockWaitSeconds makes apt wait this long for the dpkg lock.
	AptLockWaitSeconds int `json:"apt_lock_wait_seconds,omitempty"`
	// Versions pins named packages to exact versions, package name to version (apt, dnf, yum).
	Versions map[string]string `json:"versions,omitempty"`
	// Guest and Snapshot say which guest and snapshot a guest operation means; the helper compares them with the live ones.
	Guest    *hypervisor.Identity `json:"guest,omitempty"`
	Snapshot *hypervisor.Snapshot `json:"snapshot,omitempty"`
}

var packageVersionPattern = regexp.MustCompile(`^(?:[0-9]+:)?[0-9][A-Za-z0-9.+~_-]{0,127}$`)

// ValidPinnedVersion reports whether v may be pinned on manager: it starts with a digit or an epoch,
// and on dnf and yum it is version-release.
func ValidPinnedVersion(manager, v string) bool {
	if !packageVersionPattern.MatchString(v) {
		return false
	}
	if manager == "dnf" || manager == "yum" {
		return strings.Count(v, "-") == 1
	}
	return true
}

// PinsVersions reports whether manager installs an exact version for a selected package.
func PinsVersions(manager string) bool {
	return manager == "apt" || manager == "dnf" || manager == "yum"
}

// MaxAptLockWaitSeconds caps AptLockWaitSeconds.
const MaxAptLockWaitSeconds = 3600

// WantsCleanup reports whether req asks for any cleanup that allow_package_cleanup governs.
func (r *Request) WantsCleanup() bool {
	return r.Autoremove || r.Purge || r.CleanCache
}

// CleanupVerdict is why policy refuses req's cleanup options and its purge option, empty when allowed.
// enforceCleanup is false for an agent without the helper and without a policy.yaml; purge is always enforced.
func CleanupVerdict(policy Policy, req *Request, enforceCleanup bool) (string, string) {
	var cleanup, purge string
	if req.WantsCleanup() && enforceCleanup {
		if err := policy.CheckCleanup(); err != nil {
			cleanup = err.Error()
		}
	}
	if req.Purge && cleanup == "" {
		err := policy.CheckPurge()
		if !enforceCleanup && policy.PackagePurgeSet && policy.AllowPackagePurge {
			err = nil
		}
		if err != nil {
			purge = err.Error()
		}
	}
	return cleanup, purge
}

// DropCleanup clears the cleanup options.
func (r *Request) DropCleanup() {
	r.Autoremove, r.Purge, r.CleanCache = false, false, false
}

// Event is one line of a helper response.
type Event struct {
	T      string          `json:"t"`
	D      string          `json:"d,omitempty"`
	Code   int             `json:"code,omitempty"`
	Error  string          `json:"error,omitempty"`
	Reason string          `json:"reason,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
}

// Event types.
const (
	EventOut  = "out"
	EventErr  = "err"
	EventExit = "exit"
)

// ErrBadRequest marks a request the helper refuses before running anything.
var ErrBadRequest = errors.New("bad request")

func badRequest(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadRequest, fmt.Sprintf(format, args...))
}

// ReadRequest reads and validates exactly one newline-terminated request.
func ReadRequest(r io.Reader) (*Request, error) {
	line, err := bufio.NewReader(io.LimitReader(r, MaxRequestBytes)).ReadBytes('\n')
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, badRequest("request missing, too large or not newline-terminated")
		}
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var req Request
	if err := dec.Decode(&req); err != nil {
		return nil, badRequest("malformed request: %v", err)
	}
	if dec.More() {
		return nil, badRequest("trailing data after request")
	}
	if err := req.Validate(); err != nil {
		return nil, err
	}
	return &req, nil
}

// WriteRequest encodes req as one line.
func WriteRequest(w io.Writer, req *Request) error {
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(b)+1 > MaxRequestBytes {
		return badRequest("request exceeds %d bytes", MaxRequestBytes)
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ValidPackageName reports whether name is safe to pass to manager as one argument.
// apt also takes a Debian multiarch qualifier such as libssl3:i386.
func ValidPackageName(manager, name string) bool {
	if base, arch, qualified := strings.Cut(name, ":"); qualified && manager == "apt" {
		return len(name) <= maxNameLen && aptArchPattern.MatchString(arch) && ValidPackageName(manager, base)
	}
	if len(name) > maxNameLen || !PackageNamePattern.MatchString(name) {
		return false
	}
	lower := strings.ToLower(name)
	for _, ext := range []string{".rpm", ".deb", ".apk"} {
		if strings.HasSuffix(lower, ext) {
			return false
		}
	}
	return manager != "apt" || !strings.HasSuffix(name, "-")
}

// ValidPackageNames returns the names that are safe to pass to manager as arguments.
func ValidPackageNames(manager string, names []string) []string {
	var out []string
	for _, n := range names {
		if ValidPackageName(manager, n) {
			out = append(out, n)
		}
	}
	return out
}

// ValidSSGFile reports whether name is a plain SCAP datastream basename.
func ValidSSGFile(name string) bool {
	return ssgFilePattern.MatchString(name)
}

// ValidSSGVersion reports whether v is safe to write as the content version marker.
func ValidSSGVersion(v string) bool {
	return ssgVersionPattern.MatchString(v)
}

// Validate checks the request shape for its op; anything unused by the op must be empty.
func (r *Request) Validate() error {
	allowed := map[string]bool{}
	switch r.Op {
	case OpVersion, OpAgentRestart, OpDockerGrant, OpDockerRevoke, OpMachineID, OpVulnCollect, OpGuestList:
	case OpPkgRefresh:
		allowed["manager"] = true
		switch r.Manager {
		case "apt", "dnf", "yum", "apk", "zypper":
		default:
			return badRequest("pkg.refresh: unsupported manager %q", r.Manager)
		}
	case OpPkgPatch:
		for _, f := range []string{"manager", "kind", "packages", "dry_run", "apt_disable_retries", "autoremove", "purge", "clean_cache", "apt_lock_wait_seconds", "versions"} {
			allowed[f] = true
		}
		if r.AptLockWaitSeconds < 0 || r.AptLockWaitSeconds > MaxAptLockWaitSeconds {
			return badRequest("pkg.patch: apt_lock_wait_seconds must be between 0 and %d", MaxAptLockWaitSeconds)
		}
		if len(r.Versions) > 0 {
			if r.Kind != KindNamed || !PinsVersions(r.Manager) {
				return badRequest("pkg.patch: versions need named packages on apt, dnf or yum")
			}
			for name, v := range r.Versions {
				if !slices.Contains(r.Packages, name) || !ValidPinnedVersion(r.Manager, v) {
					return badRequest("pkg.patch: invalid pinned version")
				}
			}
		}
		switch r.Manager {
		case "apt", "dnf", "yum", "pacman", "apk", "zypper":
		default:
			return badRequest("pkg.patch: unsupported manager %q", r.Manager)
		}
		switch r.Kind {
		case KindAll:
			if len(r.Packages) != 0 {
				return badRequest("pkg.patch: kind all takes no packages")
			}
		case KindNamed:
			if len(r.Packages) > maxPackages {
				return badRequest("pkg.patch: at most %d packages", maxPackages)
			}
			for _, p := range r.Packages {
				if !ValidPackageName(r.Manager, p) {
					return badRequest("pkg.patch: invalid package name")
				}
			}
		default:
			return badRequest("pkg.patch: unknown kind %q", r.Kind)
		}
	case OpAgentUpdate:
		allowed["signature"] = true
		allowed["key_bundle"] = true
		if r.Signature == "" || len(r.Signature) > release.MaxSignatureBytes {
			return badRequest("agent.update: a release signature is required")
		}
		if len(r.KeyBundle) > release.MaxBundleBytes {
			return badRequest("agent.update: key bundle is too large")
		}
	case OpTrustUpdate:
		allowed["key_bundle"] = true
		if r.KeyBundle == "" || len(r.KeyBundle) > release.MaxBundleBytes {
			return badRequest("trust.update: a key bundle is required")
		}
	case OpComplianceInstall:
		allowed["scanner"] = true
		if r.Scanner != ScannerOpenSCAP && r.Scanner != ScannerOpenSCAPContainers {
			return badRequest("compliance.install: unknown scanner %q", r.Scanner)
		}
	case OpOscapScan:
		for _, f := range []string{"profile", "rule", "remediate", "fetch_remote"} {
			allowed[f] = true
		}
		if r.Profile != "" && (len(r.Profile) > maxNameLen || !ProfileIDPattern.MatchString(r.Profile)) {
			return badRequest("compliance.oscap_scan: invalid profile")
		}
		if r.Rule != "" && (len(r.Rule) > maxNameLen || !RuleIDPattern.MatchString(r.Rule)) {
			return badRequest("compliance.oscap_scan: invalid rule")
		}
	case OpSSGUpdate:
		allowed["file"] = true
		allowed["version"] = true
		allowed["signature"] = true
		if r.Signature == "" || len(r.Signature) > release.MaxSignatureBytes {
			return badRequest("compliance.ssg_update: a content signature is required")
		}
		if !ValidSSGFile(r.File) {
			return badRequest("compliance.ssg_update: invalid file name")
		}
		if !ValidSSGVersion(r.Version) {
			return badRequest("compliance.ssg_update: invalid version")
		}
	case OpDockerBench:
		allowed["pull_only"] = true
	case OpGuestReadProof, OpGuestCheck, OpGuestSnapshotCreate, OpGuestSnapshotStatus, OpGuestSnapshotDelete:
		allowed["guest"] = true
		if r.Guest == nil {
			return badRequest("%s: a guest is required", r.Op)
		}
		if err := r.Guest.Validate(); err != nil {
			return badRequest("%s: %v", r.Op, err)
		}
		if r.Op == OpGuestReadProof || r.Op == OpGuestCheck {
			break
		}
		allowed["snapshot"] = true
		if r.Snapshot == nil {
			return badRequest("%s: a snapshot is required", r.Op)
		}
		if err := r.Snapshot.Validate(r.Op == OpGuestSnapshotCreate, r.Op == OpGuestSnapshotDelete); err != nil {
			return badRequest("%s: %v", r.Op, err)
		}
	case OpSystemReboot:
		allowed["delay_seconds"] = true
		if r.DelaySeconds < 0 || r.DelaySeconds > MaxRebootDelaySeconds {
			return badRequest("system.reboot: delay_seconds must be between 0 and %d", MaxRebootDelaySeconds)
		}
	default:
		return badRequest("unknown op %q", r.Op)
	}
	return r.rejectUnused(allowed)
}

func (r *Request) rejectUnused(allowed map[string]bool) error {
	set := map[string]bool{
		"manager":               r.Manager != "",
		"kind":                  r.Kind != "",
		"packages":              len(r.Packages) > 0,
		"dry_run":               r.DryRun,
		"apt_disable_retries":   r.AptDisableRetries,
		"signature":             r.Signature != "",
		"scanner":               r.Scanner != "",
		"profile":               r.Profile != "",
		"rule":                  r.Rule != "",
		"remediate":             r.Remediate,
		"fetch_remote":          r.FetchRemote,
		"file":                  r.File != "",
		"version":               r.Version != "",
		"pull_only":             r.PullOnly,
		"key_bundle":            r.KeyBundle != "",
		"delay_seconds":         r.DelaySeconds != 0,
		"autoremove":            r.Autoremove,
		"purge":                 r.Purge,
		"clean_cache":           r.CleanCache,
		"apt_lock_wait_seconds": r.AptLockWaitSeconds != 0,
		"versions":              len(r.Versions) > 0,
		"guest":                 r.Guest != nil,
		"snapshot":              r.Snapshot != nil,
	}
	for field, isSet := range set {
		if isSet && !allowed[field] {
			return badRequest("%s does not take %s", r.Op, field)
		}
	}
	return nil
}

// DetachedOp reports whether op goes on when the agent that asked for it disconnects.
func DetachedOp(op string) bool {
	return op == OpGuestSnapshotCreate || op == OpGuestSnapshotDelete
}

// Detached is DetachedOp for r.
func (r *Request) Detached() bool {
	return DetachedOp(r.Op)
}

// Mutating reports whether the op can change the host.
func (r *Request) Mutating() bool {
	switch r.Op {
	case OpVersion, OpMachineID, OpTrustUpdate, OpVulnCollect, OpGuestList, OpGuestReadProof, OpGuestCheck, OpGuestSnapshotStatus:
		return false
	case OpPkgPatch:
		return !r.DryRun
	case OpOscapScan:
		return r.Remediate
	}
	return true
}
