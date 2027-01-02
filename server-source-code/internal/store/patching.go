package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchfailure"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const freeBSDBasePackageName = "freebsd-base"

var freeBSDPkgSummaryLinePattern = regexp.MustCompile(`^\s+(\S+):\s+`)
var freeBSDPkgActionLinePattern = regexp.MustCompile(`^\[\d+/\d+\]\s+(?:Installing|Upgrading|Reinstalling)\s+(\S+)`)

// dnf5 cuts these lines to the terminal width, so the target is only a prefix of name-epoch:version.
var dnf5ActionLinePattern = regexp.MustCompile(`^\[\d+/\d+\]\s+(?:Upgrading|Installing|Reinstalling|Downgrading)\s+(\S+)`)
var dnfActionLinePattern = regexp.MustCompile(`^(?:Upgrading|Installing|Updating|Reinstalling|Downgrading)\s*:\s*(\S+)`)
var rpmEpochPrefixPattern = regexp.MustCompile(`^\d+:`)
var rpmEpochPattern = regexp.MustCompile(`-\d+:`)

// apk v3 pads the counter ("( 1/14)") and tags packages from tagged repositories ("busybox@edge").
// Purging counts: the agent lets apk remove orphans, and a reviewer should see them.
var apkActionLinePattern = regexp.MustCompile(`^\(\s*\d+/\d+\)\s+(?:Installing|Upgrading|Reinstalling|Downgrading|Replacing|Purging)\s+([^\s@]+)`)

// The agent prints the plan zypper returned as XML under a "[patchmon] zypper plans" line.
var zypperPlanLinePattern = regexp.MustCompile(`^  (?:upgrade|install|reinstall|remove) (\S+) `)
var zypperCommitLinePattern = regexp.MustCompile(`^\(\s*\d+/\d+\) (?:Installing|Removing): (\S+)`)

// dnf and yum transaction tables list one package per line, indented one space, under these headers.
var dnfTransactionSections = map[string]bool{
	"Installing:":                   true,
	"Upgrading:":                    true,
	"Updating:":                     true,
	"Reinstalling:":                 true,
	"Downgrading:":                  true,
	"Removing:":                     true,
	"Installing dependencies:":      true,
	"Installing weak dependencies:": true,
	"Upgrading dependencies:":       true,
	"Removing dependent packages:":  true,
	"Removing unused dependencies:": true,
	"Installing for dependencies:":  true,
	"Updating for dependencies:":    true,
	"Removing for dependencies:":    true,
}

var rpmArches = map[string]bool{
	"noarch": true, "x86_64": true, "x86_64_v2": true, "i486": true, "armv7l": true, "ppc": true, "aarch64": true, "i686": true, "i586": true, "i386": true,
	"armv7hl": true, "armhfp": true, "ppc64le": true, "ppc64": true, "s390x": true, "riscv64": true,
	"loongarch64": true, "src": true,
}

// rpmNameFromNVRA turns libsolv-tools-base-0.7.31-150500.6.5.1.aarch64 into libsolv-tools-base.
func rpmNameFromNVRA(nvra string) string {
	for range 2 {
		i := strings.LastIndex(nvra, "-")
		if i <= 0 {
			return ""
		}
		nvra = nvra[:i]
	}
	return nvra
}

// isFreeBSD reports whether the host OS type represents FreeBSD. The synthetic
// "freebsd-base" package must only be emitted for FreeBSD hosts; otherwise
// generic phrases like "will be installed" from apt/dnf/yum/pkg output would
// trigger false positives on Linux.
func isFreeBSD(osType string) bool {
	return strings.EqualFold(strings.TrimSpace(osType), "freebsd")
}

func isUCS(osType string) bool {
	return strings.Contains(strings.ToLower(osType), "univention")
}

// PacmanSelectedPatchUnsupported must match the agent's message for the same refusal.
const PacmanSelectedPatchUnsupported = "Arch Linux does not support partial upgrades, so PatchMon cannot patch selected packages on this host. Use Patch all."

// RefusesSelectedPatch reports a selected-package run on a pacman host, which would be a partial upgrade.
func RefusesSelectedPatch(packageManager *string, patchType string) bool {
	return patchType == "patch_package" && packageManager != nil && *packageManager == "pacman"
}

// ZypperTransactional matches the OS names the agent reports for read-only-root SUSE releases, whose
// agent refuses every patch run; the agent's own check reads the mounts instead.
func ZypperTransactional(packageManager *string, osType string) bool {
	return packageManager != nil && *packageManager == "zypper" && strings.Contains(strings.ToLower(osType), "micro")
}

// ZypperRolling matches rolling openSUSE releases, which are only updated with zypper dist-upgrade.
func ZypperRolling(packageManager *string, osType string) bool {
	if packageManager == nil || *packageManager != "zypper" {
		return false
	}
	t := strings.ToLower(osType)
	return strings.Contains(t, "tumbleweed") || strings.Contains(t, "slowroll")
}

// PinsVersions reports whether the agent installs an exact version for a selected package on this manager.
func PinsVersions(packageManager *string) bool {
	return packageManager != nil && (*packageManager == "apt" || *packageManager == "dnf" || *packageManager == "yum")
}

// PinSpec is the version as the agent pins it: dnf and yum always get an explicit epoch, so name-version
// cannot match another package whose name continues with a hyphen.
func PinSpec(packageManager *string, v string) string {
	if packageManager != nil && (*packageManager == "dnf" || *packageManager == "yum") && !strings.Contains(v, ":") {
		return "0:" + v
	}
	return v
}

var packageVersionPattern = regexp.MustCompile(`^(?:[0-9]+:)?[0-9][A-Za-z0-9.+~_-]{0,127}$`)

// ValidPinnedVersion reports whether v may be pinned on the manager: it starts with a digit or an epoch,
// and on dnf and yum it is version-release.
func ValidPinnedVersion(packageManager *string, v string) bool {
	if !packageVersionPattern.MatchString(v) {
		return false
	}
	if packageManager != nil && (*packageManager == "dnf" || *packageManager == "yum") {
		return strings.Count(v, "-") == 1
	}
	return true
}

const (
	macOSInstalledMarker    = "PATCHMON: installed "
	macOSWouldInstallMarker = "PATCHMON: would-install "
)

var macOSBrewUpgradingLinePattern = regexp.MustCompile(`^==> Upgrading (\S+)`)

func isMacOS(osType string) bool {
	s := strings.ToLower(osType)
	return strings.Contains(s, "darwin") || strings.Contains(s, "macos") || strings.Contains(s, "mac os")
}

// parseMacOSPackagesAffected keeps names verbatim: brew names carry "@" and "/", and
// softwareupdate labels contain spaces, so the last field of a marker line is always the version.
func parseMacOSPackagesAffected(osType, output string, dryRun bool) ([]string, bool) {
	marker := macOSInstalledMarker
	if dryRun {
		marker = macOSWouldInstallMarker
	}
	lines := strings.Split(output, "\n")
	if !isMacOS(osType) && !slices.ContainsFunc(lines, func(l string) bool {
		return strings.HasPrefix(strings.TrimSpace(l), marker)
	}) {
		return nil, false
	}

	var marked, upgrading []string
	seenMarked := make(map[string]bool)
	seenUpgrading := make(map[string]bool)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(trimmed, marker); ok {
			name := strings.TrimSpace(rest)
			if i := strings.LastIndexAny(name, " \t"); i > 0 {
				name = strings.TrimSpace(name[:i])
			}
			if name != "" && !seenMarked[name] {
				seenMarked[name] = true
				marked = append(marked, name)
			}
			continue
		}
		if dryRun {
			continue
		}
		if m := macOSBrewUpgradingLinePattern.FindStringSubmatch(trimmed); len(m) == 2 {
			if _, err := strconv.Atoi(m[1]); err == nil || seenUpgrading[m[1]] {
				continue
			}
			seenUpgrading[m[1]] = true
			upgrading = append(upgrading, m[1])
		}
	}
	if len(marked) > 0 {
		return marked, true
	}
	return upgrading, true
}

const (
	macOSSkippedMarker      = "PATCHMON: skipped "
	maxSkippedSummaryItems  = 20
	maxSkippedSummaryLength = 2000
)

// macOSSkippedSummary turns the agent's skipped lines into the run's notice for a successful
// macOS run, preferring a message the agent sent itself. Nil for every other OS.
func macOSSkippedSummary(osType, output, agentMessage string) *string {
	if !isMacOS(osType) {
		return nil
	}
	if strings.TrimSpace(agentMessage) != "" {
		return &agentMessage
	}
	var items []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), macOSSkippedMarker)
		if !ok {
			continue
		}
		name, reason, _ := strings.Cut(rest, ": ")
		name, reason = strings.TrimSpace(name), strings.TrimSpace(reason)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		if reason != "" {
			name += " (" + reason + ")"
		}
		items = append(items, name)
	}
	if len(items) == 0 {
		return nil
	}
	shown := items
	if len(shown) > maxSkippedSummaryItems {
		shown = shown[:maxSkippedSummaryItems]
	}
	noun := "items"
	if len(items) == 1 {
		noun = "item"
	}
	msg := fmt.Sprintf("Skipped %d %s: %s", len(items), noun, strings.Join(shown, "; "))
	if extra := len(items) - len(shown); extra > 0 {
		msg += fmt.Sprintf("; and %d more", extra)
	}
	msg = truncateRunes(msg, maxSkippedSummaryLength)
	return &msg
}

// dnfTableParser follows the dnf and yum transaction table across lines.
type dnfTableParser struct {
	inSection   bool
	removing    bool
	wrappedName string
}

// feed reports whether line belongs to a transaction table, passing add each package it lists.
func (p *dnfTableParser) feed(line string, add func(name string, removing bool)) bool {
	if dnfTransactionSections[line] {
		p.inSection = true
		p.removing = strings.HasPrefix(line, "Removing")
		p.wrappedName = ""
		return true
	}
	if !p.inSection {
		return false
	}
	trimmed := strings.TrimSpace(line)
	fields := strings.Fields(line)
	switch {
	case trimmed == "", strings.HasPrefix(line, "Transaction Summary"), strings.HasPrefix(line, "==="),
		trimmed == "Running transaction", line[0] != ' ' && strings.HasSuffix(trimmed, ":"):
		p.inSection = false
		p.wrappedName = ""
		return false
	case len(line) > 1 && line[0] == ' ' && line[1] != ' ':
		// dnf writes its stderr into the table, so a column must be an arch to count.
		p.wrappedName = ""
		if len(fields) >= 2 && rpmArches[fields[1]] {
			add(fields[0], p.removing)
		} else if len(fields) == 1 {
			p.wrappedName = fields[0]
		}
	default:
		if p.wrappedName != "" && rpmArches[fields[0]] {
			add(p.wrappedName, p.removing)
		}
		p.wrappedName = ""
	}
	return true
}

// matchDnfPlanned returns the planned name a NEVRA, or a truncated dnf5 target, belongs to.
func matchDnfPlanned(planned []string, target string, truncated bool) string {
	target = rpmEpochPrefixPattern.ReplaceAllString(target, "")
	best := ""
	if truncated && !strings.Contains(target, ":") {
		// dnf5 always prints the epoch, so the cut fell inside the name or the epoch.
		count := 0
		for _, name := range planned {
			if strings.HasPrefix(name+"-", target) {
				best = name
				count++
			}
		}
		if count > 1 {
			return ""
		}
		if count == 1 {
			return best
		}
	}
	for _, name := range planned {
		rest, ok := strings.CutPrefix(target, name+"-")
		if ok && len(name) > len(best) && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			best = name
		}
	}
	return best
}

func parsePackagesAffectedFromDryRunOutput(osType, output string) []string {
	if pkgs, ok := parseMacOSPackagesAffected(osType, output, true); ok {
		return pkgs
	}
	var pkgs []string
	seen := make(map[string]bool)
	addPkg := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		pkgs = append(pkgs, name)
	}

	if isFreeBSD(osType) && freeBSDUpdateOutputHasPendingUpdates(output) {
		addPkg(freeBSDBasePackageName)
	}

	inFreeBSDPkgSection := false
	inZypperPlan := false
	var dnfTable dnfTableParser
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)

		if dnfTable.feed(line, func(name string, _ bool) { addPkg(name) }) {
			continue
		}

		switch {
		case strings.HasPrefix(trimmed, "[patchmon] zypper plans"):
			inZypperPlan = true
			continue
		case strings.HasPrefix(trimmed, "$ "), strings.HasPrefix(trimmed, "[patchmon] "):
			inZypperPlan = false
		}
		if inZypperPlan {
			if matches := zypperPlanLinePattern.FindStringSubmatch(line); len(matches) == 2 {
				addPkg(matches[1])
			}
			continue
		}

		// apt-get simulate: "Inst pkgname ..."
		if strings.HasPrefix(trimmed, "Inst ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				addPkg(fields[1])
			}
			continue
		}

		// apk (--simulate and real): "(1/3) Upgrading pkgname (oldver -> newver)"
		if matches := apkActionLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 {
			addPkg(matches[1])
			continue
		}

		upper := strings.ToUpper(trimmed)
		switch {
		case strings.Contains(upper, "TO BE UPGRADED"),
			strings.Contains(upper, "TO BE INSTALLED"),
			strings.Contains(upper, "TO BE REINSTALLED"):
			inFreeBSDPkgSection = true
			continue
		case strings.HasPrefix(trimmed, "Number of "),
			strings.Contains(upper, "TO BE REMOVED"),
			strings.Contains(upper, "TO BE DOWNGRADED"):
			inFreeBSDPkgSection = false
		}

		if !inFreeBSDPkgSection || trimmed == "" {
			continue
		}

		matches := freeBSDPkgSummaryLinePattern.FindStringSubmatch(line)
		if len(matches) == 2 {
			addPkg(matches[1])
		}
	}

	return pkgs
}

// parsePackagesAffectedFromRealOutput extracts package names from real (non-dry-run) output.
// Handles multiple package manager formats:
//   - apt-get (real): "Unpacking pkgname" / "Setting up pkgname" lines
//   - apt-get (simulate): "Inst pkgname" lines (fallback, same as dry-run parser)
//   - dnf/yum: the transaction table once the transaction prints "Complete!", else execution lines matched against it
//   - FreeBSD pkg: transaction summary lines and "[1/3] Upgrading pkgname ..." execution lines
//   - freebsd-update: base-system updates are recorded as the synthetic "freebsd-base" package (FreeBSD hosts only)
func parsePackagesAffectedFromRealOutput(osType, output string) []string {
	if pkgs, ok := parseMacOSPackagesAffected(osType, output, false); ok {
		return pkgs
	}
	seen := make(map[string]bool)
	var pkgs []string
	addPkg := func(name string) {
		// Strip architecture suffix (e.g. "libssl3:amd64" -> "libssl3", "pkg.x86_64" -> "pkg")
		name = strings.SplitN(name, ":", 2)[0]
		name = strings.SplitN(name, ".", 2)[0]
		name = strings.TrimSpace(name)
		if name != "" && !seen[name] {
			seen[name] = true
			pkgs = append(pkgs, name)
		}
	}

	if isFreeBSD(osType) && freeBSDUpdateOutputHasPendingUpdates(output) {
		addPkg(freeBSDBasePackageName)
	}

	var dnfTable dnfTableParser
	var dnfPlanned []string
	dnfApplied := make(map[string]bool)
	dnfRan, dnfComplete := false, false
	// Each command gets its own table, so an --assumeno plan never counts as applied.
	flushDnf := func() {
		for _, name := range dnfPlanned {
			if (dnfComplete || dnfApplied[name]) && !seen[name] {
				seen[name] = true
				pkgs = append(pkgs, name)
			}
		}
		dnfTable = dnfTableParser{}
		dnfPlanned = nil
		dnfApplied = make(map[string]bool)
		dnfRan, dnfComplete = false, false
	}
	inFreeBSDPkgSection := false
	ucs := isUCS(osType)
	inUCSUpgrade := false
	inUCSPkgList := false
	// A real apk run also echoes its --simulate plans, which use the same step lines.
	apkApplying := true
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "$ ") {
			flushDnf()
		}
		if dnfTable.feed(strings.TrimRight(line, "\r"), func(name string, removing bool) {
			if !removing {
				dnfPlanned = append(dnfPlanned, name)
			}
		}) {
			continue
		}
		switch {
		case trimmed == "Running transaction":
			dnfRan = true
		case trimmed == "Complete!" && dnfRan:
			dnfComplete = true
		}
		if len(dnfPlanned) > 0 {
			if matches := dnfActionLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 {
				if name := matchDnfPlanned(dnfPlanned, matches[1], false); name != "" {
					dnfApplied[name] = true
				}
				continue
			}
			if matches := dnf5ActionLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 {
				if name := matchDnfPlanned(dnfPlanned, matches[1], true); name != "" {
					dnfApplied[name] = true
				}
				continue
			}
		}
		// univention-upgrade lists the packages it installs on one comma-separated line
		// and hides apt's own output. Names are kept whole: libperl5.36 is not libperl5.
		if inUCSPkgList {
			inUCSPkgList = false
			for _, name := range strings.Split(trimmed, ",") {
				name = strings.TrimSpace(strings.SplitN(name, ":", 2)[0])
				if name != "" && !seen[name] {
					seen[name] = true
					pkgs = append(pkgs, name)
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, "$ ") {
			inUCSUpgrade = ucs && strings.HasPrefix(trimmed, "$ univention-upgrade")
			apkApplying = strings.HasPrefix(trimmed, "$ apk upgrade") && !strings.Contains(trimmed, "--simulate")
		}
		if inUCSUpgrade && (trimmed == "The following packages will be upgraded:" || trimmed == "The following packages will be installed:") {
			inUCSPkgList = true
			continue
		}
		// apt-get simulate: "Inst pkgname ..."
		if strings.HasPrefix(trimmed, "Inst ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				addPkg(fields[1])
			}
			continue
		}
		// apt-get real: "Unpacking pkgname (version) ..."
		if strings.HasPrefix(trimmed, "Unpacking ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 2 {
				addPkg(fields[1])
			}
			continue
		}
		// apt-get real: "Setting up pkgname (version) ..." - "Setting up" is two words, so pkg is at index 2
		if strings.HasPrefix(trimmed, "Setting up ") {
			fields := strings.Fields(trimmed)
			if len(fields) >= 3 {
				addPkg(fields[2])
			}
			continue
		}
		if matches := zypperCommitLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 {
			if name := rpmNameFromNVRA(matches[1]); name != "" && !seen[name] {
				seen[name] = true
				pkgs = append(pkgs, name)
			}
			continue
		}
		// Added as-is: apk names such as lua5.4 contain dots that addPkg would cut.
		if matches := apkActionLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 {
			if apkApplying && !seen[matches[1]] {
				seen[matches[1]] = true
				pkgs = append(pkgs, matches[1])
			}
			continue
		}
		// dnf/yum real: "  Upgrading   : pkgname-version.arch" / "  Installing  : pkgname-version.arch"
		// Also handles "  Updating    : ..." (yum synonym for upgrading)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "upgrading") || strings.HasPrefix(lower, "installing") || strings.HasPrefix(lower, "updating") {
			// Format: "Upgrading   : pkgname-ver.arch  N/M"
			colonIdx := strings.Index(trimmed, ":")
			if colonIdx >= 0 {
				rest := strings.TrimSpace(trimmed[colonIdx+1:])
				// Take only the first token (package name+version+arch)
				fields := strings.Fields(rest)
				// Skips summary counts: dnf5 "Upgrading:  3 packages", APT 3 "Upgrading: 2, Installing: 0".
				if len(fields) >= 1 && len(dnfPlanned) == 0 && strings.Trim(strings.TrimSuffix(fields[0], ","), "0123456789") != "" {
					// Strip version: "pkgname-1.0-1.x86_64" -> "pkgname"
					pkgFull := fields[0]
					// Remove arch suffix first
					pkgNoArch := strings.SplitN(pkgFull, ".", 2)[0]
					// Remove version: last hyphen-separated segment that starts with a digit
					parts := strings.Split(pkgNoArch, "-")
					nameParts := parts[:1]
					for i := 1; i < len(parts); i++ {
						if len(parts[i]) > 0 && parts[i][0] >= '0' && parts[i][0] <= '9' {
							break
						}
						nameParts = append(nameParts, parts[i])
					}
					addPkg(strings.Join(nameParts, "-"))
				}
			}
		}

		upper := strings.ToUpper(trimmed)
		switch {
		case strings.Contains(upper, "TO BE UPGRADED"),
			strings.Contains(upper, "TO BE INSTALLED"),
			strings.Contains(upper, "TO BE REINSTALLED"):
			inFreeBSDPkgSection = true
			continue
		case strings.HasPrefix(trimmed, "Number of "),
			strings.Contains(upper, "TO BE REMOVED"),
			strings.Contains(upper, "TO BE DOWNGRADED"):
			inFreeBSDPkgSection = false
		}

		if inFreeBSDPkgSection && trimmed != "" {
			matches := freeBSDPkgSummaryLinePattern.FindStringSubmatch(line)
			if len(matches) == 2 {
				addPkg(matches[1])
				continue
			}
		}

		if len(dnfPlanned) > 0 {
			continue
		}
		if matches := freeBSDPkgActionLinePattern.FindStringSubmatch(trimmed); len(matches) == 2 && !rpmEpochPattern.MatchString(matches[1]) {
			addPkg(normalizeFreeBSDPkgActionTarget(matches[1]))
		}
	}
	flushDnf()
	return pkgs
}

func normalizeFreeBSDPkgActionTarget(name string) string {
	name = strings.TrimSpace(strings.TrimRight(name, ".,:;)]}"))
	if name == "" {
		return ""
	}
	if idx := strings.LastIndex(name, "-"); idx > 0 && idx+1 < len(name) {
		next := name[idx+1]
		if next >= '0' && next <= '9' {
			return name[:idx]
		}
	}
	return name
}

func freeBSDUpdateOutputHasPendingUpdates(output string) bool {
	if output == "" {
		return false
	}
	if strings.Contains(output, "No updates needed") || strings.Contains(output, "No updates are available") {
		return false
	}
	return strings.Contains(output, "will be updated") || strings.Contains(output, "will be installed")
}

// PatchRunsStore provides patch run access.
type PatchRunsStore struct {
	db database.DBProvider
}

// NewPatchRunsStore creates a new patch runs store.
// Pass DBProvider (e.g. DBResolver) for per-tenant DB in multi-host mode.
func NewPatchRunsStore(db database.DBProvider) *PatchRunsStore {
	return &PatchRunsStore{db: db}
}

// CreateRunOpts holds optional fields for CreateRun.
type CreateRunOpts struct {
	// ValidationRunID is the dry run or the request that led to this run. CreateRun uses up a passed dry run with it, and
	// returns ErrDryRunNotUsable for any other run.
	ValidationRunID  *string
	ApprovedByUserID *string
	// InitialStatus overrides the default status derivation. When empty the
	// status is "pending_validation" for dry runs, "scheduled" when scheduledAt
	// is set, "queued" otherwise. Set to "pending_approval" with dryRun=false
	// to represent a "submit for approval" run that hasn't been executed and
	// isn't a dry-run either.
	InitialStatus         string
	Items                 []NewPatchRunItem
	WindowsIncludeUpdates *bool
	WindowsIncludeApps    *bool
	MacOSScope            []byte
	RebootPolicy          string
	BatchID               *string
	// PolicyClaim makes the insert conditional on the scheduler's claim still naming this run.
	PolicyClaim *PolicyClaim
	// DispatchDeadline, when set, is when a run that has not started is timed out instead.
	DispatchDeadline *time.Time
	// RunOptions is the package manager options document sent to the agent with the run.
	RunOptions []byte
	// PackageVersions pins a selected-package run to these versions, name to version.
	PackageVersions []byte
	// ApprovalRequired pins approval.approver_must_differ as it was when the run was created.
	ApprovalRequired *bool
	// Requester is the requester snapshot; nil records triggeredByUserID.
	Requester *string
	// Audit is written in the same transaction as the run or, for ApproveAndCreateRun, the approval.
	Audit *AuditEntry
	// ApprovalRecheck runs in the insert's transaction while policy writes are held off, and refuses
	// the run (normally with ErrApprovalRuleChanged) if the approval rule it was decided on has changed.
	ApprovalRecheck func(ctx context.Context, q *db.Queries) error
	// RetryOf is the failed run this run retries; the insert fails with ErrRunAlreadyRetried if it already has one.
	RetryOf *string
	// Actions are the actions of the host's policy when the run was created.
	Actions []byte
	// APICredentialID and APICredentialName are the API credential the run was asked for with.
	APICredentialID, APICredentialName *string
}

// ErrDryRunNotUsable means the run that was named is not a passed dry run of the host, or was used already.
var ErrDryRunNotUsable = errors.New("not a dry run that can be used")

// ErrRunAlreadyRetried means the run was already retried by another request.
var ErrRunAlreadyRetried = errors.New("patch run already retried")

// ErrRetrySourceNotFound means the run to retry no longer exists.
var ErrRetrySourceNotFound = errors.New("patch run to retry not found")

// ErrPatchRunHostNotFound means the run's host was deleted while the run was being written.
var ErrPatchRunHostNotFound = errors.New("patch run host not found")

func lockRunHost(ctx context.Context, q *db.Queries, hostID string) error {
	_, err := q.LockHostForPatchRunWrite(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPatchRunHostNotFound
	}
	return err
}

// ErrRunNotRetryable means the run to retry is no longer in a status that can be retried.
var ErrRunNotRetryable = errors.New("patch run can no longer be retried")

// IsRetryableRunStatus reports whether a run in status can be retried.
func IsRetryableRunStatus(status string) bool {
	switch status {
	case "failed", "timed_out", "agent_disconnected", "cancelled":
		return true
	}
	return false
}

func retrySourceError(row db.LockPatchRunForRetryRow, err error) error {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return ErrRetrySourceNotFound
	case err != nil:
		return err
	case row.RetriedAsRunID != nil:
		return ErrRunAlreadyRetried
	case !IsRetryableRunStatus(row.Status):
		return ErrRunNotRetryable
	}
	return nil
}

// ErrApprovalRuleChanged means the host's approval rule changed while the run was being created or approved.
var ErrApprovalRuleChanged = errors.New("host approval rule changed")

func recheckApproval(ctx context.Context, tx pgx.Tx, q *db.Queries, opts *CreateRunOpts) error {
	if opts == nil || opts.ApprovalRecheck == nil {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared(hashtext('policies_write'))"); err != nil {
		return err
	}
	return opts.ApprovalRecheck(ctx, q)
}

// Reasons a run's options were not sent to the agent.
const (
	RunOptionsAgentTooOld   = "agent_too_old"
	RunOptionsNotOnPlatform = "not_supported_on_platform"
)

// ClearRunOptionsIgnored removes a run_options_ignored marker once the options have been sent.
func (s *PatchRunsStore) ClearRunOptionsIgnored(ctx context.Context, id string) error {
	return s.db.DB(ctx).Queries.ClearRunOptionsIgnored(ctx, id)
}

// MarkRunOptionsIgnored records in the run's snapshot why its options were not sent.
func (s *PatchRunsStore) MarkRunOptionsIgnored(ctx context.Context, id, reason string) error {
	return s.db.DB(ctx).Queries.MarkRunOptionsIgnored(ctx, db.MarkRunOptionsIgnoredParams{ID: id, Reason: reason})
}

// ManualTriggerMessage is why a run its policy queued is cancelled once the host's trigger is Manual.
const ManualTriggerMessage = "Cancelled before it started: this host's trigger is now Manual, so its policy no longer patches it"

// UnapprovedPolicyRun reports whether a policy queued the run and nobody approved it.
func (s *PatchRunsStore) UnapprovedPolicyRun(ctx context.Context, id string) (bool, error) {
	return s.db.DB(ctx).Queries.IsUnapprovedPolicyRun(ctx, id)
}

// CancelUnapprovedPolicyRun cancels a run a policy queued, unless somebody approved it or it has started.
func (s *PatchRunsStore) CancelUnapprovedPolicyRun(ctx context.Context, id string) (bool, error) {
	msg := ManualTriggerMessage
	n, err := s.db.DB(ctx).Queries.CancelUnapprovedPolicyRun(ctx, db.CancelUnapprovedPolicyRunParams{ID: id, ErrorMessage: &msg})
	return n > 0, err
}

// WindowClosedMessage is the error a run gets when its dispatch deadline passes before it starts.
const WindowClosedMessage = "The maintenance window closed before the run could start"

// CloseWindow times out the run if its dispatch deadline has passed and it has not started; nil when it was left alone.
func (s *PatchRunsStore) CloseWindow(ctx context.Context, id string) (*db.CloseWindowForPatchRunRow, error) {
	msg := WindowClosedMessage
	row, err := s.db.DB(ctx).Queries.CloseWindowForPatchRun(ctx, db.CloseWindowForPatchRunParams{ID: id, ErrorMessage: &msg})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// PolicyClaim names the policy scheduler claim a run belongs to: a recurring fire when FireAt is set,
// otherwise the host's on-available trigger row.
type PolicyClaim struct {
	PolicyID string
	FireAt   *time.Time
	// RolloutHostID names a rollout ring host claim instead.
	RolloutHostID string
}

// ErrPolicyClaimLost is returned when the scheduler claim a run was created for no longer names it.
var ErrPolicyClaimLost = errors.New("policy scheduler claim no longer names this run")

func lockPolicyClaim(ctx context.Context, q *db.Queries, c *PolicyClaim, hostID, runID string) error {
	var err error
	if c.RolloutHostID != "" {
		_, err = q.LockRolloutHostClaim(ctx, db.LockRolloutHostClaimParams{ID: c.RolloutHostID, PatchRunID: &runID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyClaimLost
		}
		return err
	}
	if c.FireAt == nil {
		_, err = q.LockPolicyTriggerClaim(ctx, db.LockPolicyTriggerClaimParams{HostID: hostID, PatchRunID: &runID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyClaimLost
		}
		return err
	}
	if _, err = q.LockPolicyFireClaim(ctx, db.LockPolicyFireClaimParams{PolicyID: c.PolicyID, FireAt: pgtime.From(*c.FireAt), HostID: hostID, PatchRunID: &runID}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPolicyClaimLost
		}
		return err
	}
	other, err := q.PolicyFireHasOtherRun(ctx, db.PolicyFireHasOtherRunParams{HostID: hostID, RunID: runID, PolicyID: c.PolicyID, FireAt: c.FireAt.UTC().Format(time.RFC3339)})
	if err != nil {
		return err
	}
	if other {
		return ErrPolicyClaimLost
	}
	return nil
}

// Reboot policies a patch run can carry.
const (
	RebootPolicyNever      = "never"
	RebootPolicyIfRequired = "if_required"
	RebootPolicyAlways     = "always"
)

// ValidRebootPolicy reports whether p is a reboot_policy value; empty is not.
func ValidRebootPolicy(p string) bool {
	return p == RebootPolicyNever || p == RebootPolicyIfRequired || p == RebootPolicyAlways
}

// ErrHostHasActivePatchRun is returned when a host already has a queued,
// validating or running patch run; patch_runs_one_active_per_host enforces it.
var ErrHostHasActivePatchRun = errors.New("host already has an active patch run")

// ErrValidationNotApprovable is returned when the validation run was approved
// by a concurrent request or is no longer awaiting approval.
var ErrValidationNotApprovable = errors.New("validation run is no longer awaiting approval")

const (
	activePatchRunIndex = "patch_runs_one_active_per_host"
	policyFireRunIndex  = "patch_runs_one_per_policy_fire"
	rolloutRunIndex     = "patch_runs_one_per_rollout_host"
)

// MarkStarted applies an agent's started report. first is true only when this report
// started the run; a repeat, or a run no longer startable, returns false with no error.
func (s *PatchRunsStore) MarkStarted(ctx context.Context, id string) (first bool, err error) {
	first, err = s.db.DB(ctx).Queries.UpdatePatchRunStarted(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, mapActiveRunConflict(err)
	}
	return first, nil
}

func mapActiveRunConflict(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		switch pgErr.ConstraintName {
		case activePatchRunIndex:
			return ErrHostHasActivePatchRun
		case policyFireRunIndex, rolloutRunIndex:
			return ErrPolicyClaimLost
		}
	}
	return err
}

// CreateRun creates a new patch run. If id is empty, a new UUID is generated.
// triggeredByUserID is the user who initiated the run (optional; nil for agent/system).
// dryRun when true creates a validation-only run with status "pending_validation".
// scheduledAt is when the patch will run (optional; nil for immediate runs).
// policyID, policyName, policySnapshot capture the effective policy at trigger time (all optional).
// opts.InitialStatus, if non-empty, overrides the dry-run-derived status.
// Returns ErrHostHasActivePatchRun when the host already has an active run.
func (s *PatchRunsStore) CreateRun(ctx context.Context, id, hostID, jobID, patchType string, packageName *string, packageNames []string, triggeredByUserID *string, dryRun bool, scheduledAt *time.Time, policyID, policyName *string, policySnapshot []byte, opts *CreateRunOpts) (string, error) {
	params, err := newCreatePatchRunParams(id, hostID, jobID, patchType, packageName, packageNames, triggeredByUserID, dryRun, scheduledAt, policyID, policyName, policySnapshot, opts)
	if err != nil {
		return "", err
	}
	d := s.db.DB(ctx)
	params.PolicySnapshot = clientSnapshot(ctx, params.PolicySnapshot)
	within := apiscope.Groups(ctx)
	if within == nil && !clientscope.IsClient(ctx) && (opts == nil || (opts.ValidationRunID == nil && len(opts.Items) == 0 && opts.PolicyClaim == nil && opts.ApprovalRecheck == nil && opts.RetryOf == nil && opts.Audit == nil)) {
		if err := d.Queries.CreatePatchRun(ctx, params); err != nil {
			return params.ID, mapActiveRunConflict(err)
		}
		return params.ID, nil
	}
	tx, err := clientscope.Begin(ctx, d.Begin)
	if err != nil {
		return params.ID, err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	if err := recheckApproval(ctx, tx, q, opts); err != nil {
		return params.ID, err
	}
	if err := lockRunHost(ctx, q, hostID); err != nil {
		if errors.Is(err, ErrPatchRunHostNotFound) && opts != nil && opts.RetryOf != nil {
			return params.ID, ErrRetrySourceNotFound
		}
		return params.ID, err
	}
	if within != nil {
		if err := lockWithin(ctx, q, hostID, within); err != nil {
			return params.ID, err
		}
	}
	if opts == nil {
		opts = &CreateRunOpts{}
	}
	if opts.PolicyClaim != nil {
		if err := lockPolicyClaim(ctx, q, opts.PolicyClaim, hostID, params.ID); err != nil {
			return params.ID, err
		}
	}
	if opts.RetryOf != nil {
		// Taken before the insert so a second retry waits here, not on the one-active-run index.
		if err := retrySourceError(q.LockPatchRunForRetry(ctx, *opts.RetryOf)); err != nil {
			return params.ID, err
		}
	}
	if opts.ValidationRunID != nil {
		n, err := q.UseValidatedDryRun(ctx, db.UseValidatedDryRunParams{ID: *opts.ValidationRunID, HostID: hostID})
		if err != nil {
			return params.ID, err
		}
		if n == 0 {
			return params.ID, ErrDryRunNotUsable
		}
	}
	if err := q.CreatePatchRun(ctx, params); err != nil {
		return params.ID, mapActiveRunConflict(err)
	}
	if err := insertPatchRunItems(ctx, q, params.ID, hostID, opts.Items); err != nil {
		return params.ID, err
	}
	if opts.Audit != nil {
		if err := insertAuditLog(ctx, q, *opts.Audit); err != nil {
			return params.ID, err
		}
	}
	if opts.RetryOf != nil {
		n, err := q.ClaimPatchRunRetry(ctx, db.ClaimPatchRunRetryParams{ID: *opts.RetryOf, RetriedAsRunID: &params.ID})
		if err != nil {
			return params.ID, err
		}
		if n == 0 {
			if err := retrySourceError(q.LockPatchRunForRetry(ctx, *opts.RetryOf)); err != nil {
				return params.ID, err
			}
			return params.ID, ErrRunAlreadyRetried
		}
	}
	return params.ID, tx.Commit(ctx)
}

// ApproveAndCreateRun marks the validation run approved and creates the linked
// execution run in one transaction, so a refused run never consumes the approval.
// Returns ErrValidationNotApprovable or ErrHostHasActivePatchRun on conflict.
// opts may carry Items and the Windows scope flags; its ValidationRunID and ApprovedByUserID are ignored.
func (s *PatchRunsStore) ApproveAndCreateRun(ctx context.Context, validationRunID string, approvedByUserID *string, id, hostID, jobID, patchType string, packageName *string, packageNames []string, triggeredByUserID *string, scheduledAt *time.Time, policyID, policyName *string, policySnapshot []byte, opts *CreateRunOpts) error {
	runOpts := CreateRunOpts{}
	if opts != nil {
		runOpts = *opts
	}
	runOpts.ValidationRunID = &validationRunID
	runOpts.ApprovedByUserID = approvedByUserID
	runOpts.InitialStatus = ""
	params, err := newCreatePatchRunParams(id, hostID, jobID, patchType, packageName, packageNames, triggeredByUserID, false, scheduledAt, policyID, policyName, policySnapshot, &runOpts)
	if err != nil {
		return err
	}
	d := s.db.DB(ctx)
	params.PolicySnapshot = clientSnapshot(ctx, params.PolicySnapshot)
	tx, err := clientscope.Begin(ctx, d.Begin)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	if err := recheckApproval(ctx, tx, q, &runOpts); err != nil {
		return err
	}
	if err := lockRunHost(ctx, q, hostID); err != nil {
		return err
	}
	n, err := q.MarkValidationApproved(ctx, db.MarkValidationApprovedParams{
		ID:               validationRunID,
		ApprovedByUserID: approvedByUserID,
	})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrValidationNotApprovable
	}
	if err := q.CreatePatchRun(ctx, params); err != nil {
		return mapActiveRunConflict(err)
	}
	if err := insertPatchRunItems(ctx, q, params.ID, hostID, runOpts.Items); err != nil {
		return err
	}
	if runOpts.Audit != nil {
		if err := insertAuditLog(ctx, q, *runOpts.Audit); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func newCreatePatchRunParams(id, hostID, jobID, patchType string, packageName *string, packageNames []string, triggeredByUserID *string, dryRun bool, scheduledAt *time.Time, policyID, policyName *string, policySnapshot []byte, opts *CreateRunOpts) (db.CreatePatchRunParams, error) {
	if id == "" {
		id = uuid.New().String()
	}
	var pkgNames []byte
	if len(packageNames) > 0 {
		var err error
		pkgNames, err = json.Marshal(packageNames)
		if err != nil {
			return db.CreatePatchRunParams{}, err
		}
	}
	status := "queued"
	if dryRun {
		status = "pending_validation"
	} else if scheduledAt != nil {
		status = "scheduled"
	}
	if opts != nil && opts.InitialStatus != "" {
		status = opts.InitialStatus
	}
	var validationRunID *string
	var approvedByUserID *string
	var includeUpdates, includeApps *bool
	var macOSScope []byte
	rebootPolicy := RebootPolicyNever
	var batchID *string
	var deadline *time.Time
	var runOptions []byte
	var packageVersions []byte
	var approvalRequired *bool
	var actions []byte
	var credentialID, credentialName *string
	requester := triggeredByUserID
	if opts != nil {
		credentialID, credentialName = opts.APICredentialID, opts.APICredentialName
		actions = opts.Actions
		approvalRequired = opts.ApprovalRequired
		if opts.Requester != nil {
			requester = opts.Requester
		}
		if opts.RebootPolicy != "" {
			rebootPolicy = opts.RebootPolicy
		}
		batchID = opts.BatchID
		deadline = opts.DispatchDeadline
		runOptions = opts.RunOptions
		packageVersions = opts.PackageVersions
		macOSScope = opts.MacOSScope
		validationRunID = opts.ValidationRunID
		approvedByUserID = opts.ApprovedByUserID
		includeUpdates = opts.WindowsIncludeUpdates
		includeApps = opts.WindowsIncludeApps
	}
	return db.CreatePatchRunParams{
		ID:                        id,
		HostID:                    hostID,
		JobID:                     jobID,
		PatchType:                 patchType,
		PackageName:               packageName,
		PackageNames:              pkgNames,
		Status:                    status,
		ShellOutput:               "",
		TriggeredByUserID:         triggeredByUserID,
		DryRun:                    dryRun,
		ScheduledAt:               pgtime.FromPtr(scheduledAt),
		PolicyID:                  policyID,
		PolicyName:                policyName,
		PolicySnapshot:            policySnapshot,
		ValidationRunID:           validationRunID,
		ApprovedByUserID:          approvedByUserID,
		WindowsIncludeUpdates:     includeUpdates,
		WindowsIncludeApps:        includeApps,
		MacosScope:                macOSScope,
		RebootPolicy:              rebootPolicy,
		BatchID:                   batchID,
		DispatchDeadline:          pgtime.FromPtr(deadline),
		RunOptions:                runOptions,
		PackageVersions:           packageVersions,
		ApprovalRequiredByPolicy:  approvalRequired,
		RequestedByUserIDSnapshot: requester,
		Actions:                   actions,
		ApiCredentialID:           credentialID,
		ApiCredentialName:         credentialName,
	}, nil
}

// ExecutionRunID returns the run created when the run id was approved, or "" if none.
func (s *PatchRunsStore) ExecutionRunID(ctx context.Context, id string) (string, error) {
	run, err := s.db.DB(ctx).Queries.GetApprovedExecutionRunID(ctx, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return run, err
}

// GetWithOutput returns a patch run by ID with host info and its output, which can take 2 MB. GetByID leaves the output empty.
func (s *PatchRunsStore) GetWithOutput(ctx context.Context, id string) (*db.GetPatchRunByIDRow, error) {
	d := s.db.DB(ctx)
	row, err := d.Queries.GetPatchRunByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// GetByID returns a patch run by ID with host info, and an empty ShellOutput.
func (s *PatchRunsStore) GetByID(ctx context.Context, id string) (*db.GetPatchRunByIDRow, error) {
	d := s.db.DB(ctx)
	row, err := d.Queries.GetPatchRunWithoutOutput(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	run := db.GetPatchRunByIDRow(row)
	return &run, nil
}

// StageStopping is reported by an agent that has asked the package manager to stop and waits until it has ended.
const StageStopping = "stopping"

// StageInterrupted is reported by an agent that finds, after a start, a run it had not ended.
const StageInterrupted = "interrupted"

// OutputSize returns how many bytes of output a patch run has, 0 when there is no such run.
func (s *PatchRunsStore) OutputSize(ctx context.Context, id string) (int64, error) {
	n, err := s.db.DB(ctx).Queries.GetPatchRunOutputSize(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return n, err
}

// UpdateOutput updates patch run based on agent stage.
// Valid stages: started, progress, completed, failed, dry_run_completed, cancelled, stopping, interrupted.
//
// osType is the host's OS type (e.g. "ubuntu", "freebsd"). It gates the
// synthetic "freebsd-base" package emission so that only FreeBSD hosts can
// ever produce a "freebsd-base" entry in packages_affected.
//
// Semantics:
//   - "started" clears any prior output and flips status=running
//   - "progress" APPENDS the chunk to shell_output (live streaming)
//   - Terminal stages (completed, failed, cancelled, dry_run_completed) REPLACE
//     shell_output with the authoritative full output from the agent. This
//     avoids duplication of progress chunks already appended during the run.
//   - "stopping" changes no status, but the run counts as at work until its end is reported
//   - "interrupted" fails a run without an end and keeps the output streamed so far
//
// The bool is true when this report moved a real run into completed, failed or cancelled.
func (s *PatchRunsStore) UpdateOutput(ctx context.Context, id, osType, stage, output, errorMessage string) (bool, error) {
	output, errorMessage = CutOutput(output), CutText(errorMessage, maxErrorText)
	if stage == StageStopping {
		return false, s.db.DB(ctx).Queries.MarkPatchRunStopping(ctx, id)
	}
	if stage == StageInterrupted {
		cause, evidence := failureCause(patchfailure.Interrupted, &errorMessage, "")
		rows, err := s.db.DB(ctx).Queries.UpdatePatchRunCutOff(ctx, db.UpdatePatchRunCutOffParams{ID: id, ErrorMessage: &errorMessage, FailureCause: cause, FailureEvidence: evidence})
		return rows > 0, err
	}
	if IsWindowsOSType(osType) {
		return s.updateWindowsOutput(ctx, id, stage, output, errorMessage)
	}
	d := s.db.DB(ctx)
	switch stage {
	case "started":
		_, err := s.MarkStarted(ctx, id)
		return false, err
	case "progress":
		if output == "" {
			return false, d.Queries.TouchPatchRunProgress(ctx, id)
		}
		return false, d.Queries.UpdatePatchRunProgress(ctx, db.UpdatePatchRunProgressParams{ID: id, Output: output})
	case "completed":
		rows, err := d.Queries.UpdatePatchRunCompleted(ctx, db.UpdatePatchRunCompletedParams{ID: id, ShellOutput: output, ErrorMessage: macOSSkippedSummary(osType, output, errorMessage)})
		if err != nil {
			return false, mapActiveRunConflict(err)
		}
		// Parse packages_affected from real run output for visibility.
		// Uses a multi-format parser covering apt "Unpacking"/"Setting up" lines
		// and dnf/yum "Upgrading:"/"Installing:" lines.
		if rows == 0 {
			return false, nil
		}
		if pkgs := parsePackagesAffectedFromRealOutput(osType, output); len(pkgs) > 0 {
			b, _ := json.Marshal(cutNames(pkgs))
			_ = d.Queries.UpdatePatchRunPackagesAffected(ctx, db.UpdatePatchRunPackagesAffectedParams{ID: id, PackagesAffected: b})
		}
		return true, nil
	case "dry_run_completed":
		pkgs := parsePackagesAffectedFromDryRunOutput(osType, output)
		var b []byte
		if len(pkgs) > 0 {
			b, _ = json.Marshal(cutNames(pkgs))
		}
		_, err := d.Queries.UpdatePatchRunValidated(ctx, db.UpdatePatchRunValidatedParams{ID: id, ShellOutput: output, PackagesAffected: b, ErrorMessage: macOSSkippedSummary(osType, output, errorMessage)})
		return false, err
	case "failed":
		cause, evidence := failureCause("failed", &errorMessage, output)
		rows, err := d.Queries.UpdatePatchRunFailedByAgent(ctx, db.UpdatePatchRunFailedByAgentParams{
			ID:              id,
			ShellOutput:     output,
			ErrorMessage:    &errorMessage,
			FailureCause:    cause,
			FailureEvidence: evidence,
		})
		return rows > 0, err
	case "cancelled":
		errPtr := &errorMessage
		if errorMessage == "" {
			errPtr = nil
		}
		cause, evidence := failureCause("cancelled", errPtr, output)
		rows, err := d.Queries.UpdatePatchRunCancelled(ctx, db.UpdatePatchRunCancelledParams{
			ID:              id,
			ShellOutput:     output,
			ErrorMessage:    errPtr,
			FailureCause:    cause,
			FailureEvidence: evidence,
		})
		if err != nil {
			return false, err
		}
		if rows == 0 {
			// The status guard blocked the transition. On the COMMON path this
			// is not a conflict at all: StopRun marks the row cancelled in the
			// database first and only then signals the agent, so by the time the
			// agent honours patch_run_stop and posts its cancelled-stage report
			// the row is already status='cancelled'. Rejecting it outright threw
			// away both the agent's authoritative captured output and the
			// packages-actually-applied parse — the entire point of reporting a
			// cancelled run.
			//
			// Retry as a fields-only update scoped to status='cancelled'. It
			// changes no status, so the protection that stops a late 'completed'
			// from overwriting a cancelled run is untouched.
			outRows, outErr := d.Queries.UpdatePatchRunCancelledOutput(ctx, db.UpdatePatchRunCancelledOutputParams{
				ID:           id,
				ShellOutput:  output,
				ErrorMessage: errPtr,
			})
			if outErr != nil {
				return false, outErr
			}
			if outRows == 0 {
				// Genuinely a different terminal state (completed / failed /
				// timed_out). Leave it alone.
				return false, nil
			}
		}
		// Record packages that were actually applied before the stop so the
		// UI can still show partial state on a cancelled run.
		if pkgs := parsePackagesAffectedFromRealOutput(osType, output); len(pkgs) > 0 {
			b, _ := json.Marshal(cutNames(pkgs))
			_ = d.Queries.UpdatePatchRunPackagesAffected(ctx, db.UpdatePatchRunPackagesAffectedParams{ID: id, PackagesAffected: b})
		}
		return true, nil
	default:
		return false, nil
	}
}

// updateWindowsOutput applies the same stage transitions as UpdateOutput, but takes
// packages_affected from the run's items instead of parsing package manager output.
func (s *PatchRunsStore) updateWindowsOutput(ctx context.Context, id, stage, output, errorMessage string) (bool, error) {
	d := s.db.DB(ctx)
	affected := func() ([]byte, error) {
		items, err := d.Queries.ListPatchRunItems(ctx, id)
		if err != nil {
			return nil, err
		}
		pkgs := windowsPackagesAffected(stage, items)
		if len(pkgs) == 0 {
			return nil, nil
		}
		return json.Marshal(cutNames(pkgs))
	}
	var rows int64
	var err error
	switch stage {
	case "started":
		_, err := s.MarkStarted(ctx, id)
		return false, err
	case "progress":
		if output == "" {
			return false, d.Queries.TouchPatchRunProgress(ctx, id)
		}
		return false, d.Queries.UpdatePatchRunProgress(ctx, db.UpdatePatchRunProgressParams{ID: id, Output: output})
	case "dry_run_completed":
		b, err := affected()
		if err != nil {
			return false, err
		}
		_, err = d.Queries.UpdatePatchRunValidated(ctx, db.UpdatePatchRunValidatedParams{ID: id, ShellOutput: output, PackagesAffected: b, ErrorMessage: nonEmpty(errorMessage)})
		return false, err
	case "completed":
		rows, err = d.Queries.UpdatePatchRunCompleted(ctx, db.UpdatePatchRunCompletedParams{ID: id, ShellOutput: output, ErrorMessage: nonEmpty(errorMessage)})
	case "failed":
		cause, evidence := failureCause("failed", &errorMessage, output)
		rows, err = d.Queries.UpdatePatchRunFailedByAgent(ctx, db.UpdatePatchRunFailedByAgentParams{ID: id, ShellOutput: output, ErrorMessage: &errorMessage, FailureCause: cause, FailureEvidence: evidence})
	case "cancelled":
		errPtr := &errorMessage
		if errorMessage == "" {
			errPtr = nil
		}
		cause, evidence := failureCause("cancelled", errPtr, output)
		rows, err = d.Queries.UpdatePatchRunCancelled(ctx, db.UpdatePatchRunCancelledParams{ID: id, ShellOutput: output, ErrorMessage: errPtr, FailureCause: cause, FailureEvidence: evidence})
		if err == nil && rows == 0 {
			rows, err = d.Queries.UpdatePatchRunCancelledOutput(ctx, db.UpdatePatchRunCancelledOutputParams{ID: id, ShellOutput: output, ErrorMessage: errPtr})
		}
	default:
		return false, nil
	}
	if err != nil || rows == 0 {
		return false, mapActiveRunConflict(err)
	}
	b, err := affected()
	if err != nil {
		return true, err
	}
	if b != nil {
		if err := d.Queries.UpdatePatchRunPackagesAffected(ctx, db.UpdatePatchRunPackagesAffectedParams{ID: id, PackagesAffected: b}); err != nil {
			return true, err
		}
	}
	return true, nil
}

// ActivateScheduledRun moves a scheduled run to queued when its window arrives;
// false means no longer scheduled, ErrHostHasActivePatchRun means the host is busy.
func (s *PatchRunsStore) ActivateScheduledRun(ctx context.Context, id string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.ActivateScheduledPatchRun(ctx, id)
	if err != nil {
		return false, mapActiveRunConflict(err)
	}
	return n > 0, nil
}

// SkipScheduledRun terminates a scheduled run without dispatching it.
func (s *PatchRunsStore) SkipScheduledRun(ctx context.Context, id, reason string) error {
	d := s.db.DB(ctx)
	_, err := d.Queries.SkipScheduledPatchRun(ctx, db.SkipScheduledPatchRunParams{ID: id, ErrorMessage: &reason})
	return err
}

// Requeue resets a run awaiting an offline agent; false means it left the
// awaiting-dispatch states and its task must be dropped.
func (s *PatchRunsStore) Requeue(ctx context.Context, id, status string) (bool, error) {
	d := s.db.DB(ctx)
	n, err := d.Queries.RequeuePatchRun(ctx, db.RequeuePatchRunParams{ID: id, Status: status})
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// CreateBatch records a bulk patch trigger so its runs can share a concurrency limit.
func (s *PatchRunsStore) CreateBatch(ctx context.Context, id string, createdBy *string, maxConcurrent, staggerSeconds int) error {
	return s.db.DB(ctx).Queries.CreatePatchBatch(ctx, db.CreatePatchBatchParams{
		ID:              id,
		CreatedByUserID: createdBy,
		MaxConcurrent:   safeconv.ClampToInt32(maxConcurrent),
		StaggerSeconds:  safeconv.ClampToInt32(staggerSeconds),
	})
}

// UndoDispatch returns a claimed run to status when the agent could not be sent the task.
func (s *PatchRunsStore) UndoDispatch(ctx context.Context, id, status string) error {
	_, err := s.db.DB(ctx).Queries.UndoPatchRunDispatch(ctx, db.UndoPatchRunDispatchParams{ID: id, Status: status})
	return err
}

// DisruptionTx is what a dispatch reads and changes while it holds a host's disruption lock.
type DisruptionTx interface {
	PatchRunHold(ctx context.Context, hostID string) (*RunHold, error)
	HostRebootInProgress(ctx context.Context, hostID string) (bool, error)
	BatchAtLimit(ctx context.Context, batchID string) (bool, error)
	ClaimRun(ctx context.Context, runID string, batchID *string) (bool, error)
	MarkRebootSent(ctx context.Context, id string, bootTime *time.Time) (bool, error)
	CoordinationHold(ctx context.Context, hostID string, reboot bool, dueAt time.Time) (*CoordinationHold, error)
	GuestIsPatching(ctx context.Context, nodeHostID string) (bool, error)
	NodeIsBusy(ctx context.Context, nodeHostID string) (bool, error)
	StartActions(ctx context.Context, runID string) error
}

// CoordinationHold is the coordination rule that holds a disruption back, and why.
type CoordinationHold struct {
	RuleID, RuleName, Reason string
	// WaitMinutes is how long the rule lets a held job wait; nil leaves it to the default.
	WaitMinutes *int32
}

type disruptionTx struct{ q *db.Queries }

// Disrupt runs fn in one transaction holding hostID's advisory lock, so a patch run and a reboot
// can never both be dispatched to the host.
func (s *PatchRunsStore) Disrupt(ctx context.Context, hostID string, fn func(DisruptionTx) error) error {
	return s.DisruptHosts(ctx, []string{hostID}, fn)
}

// DisruptHosts is Disrupt holding the locks of several hosts, taken in ID order.
func (s *PatchRunsStore) DisruptHosts(ctx context.Context, hostIDs []string, fn func(DisruptionTx) error) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	for _, id := range slices.Sorted(slices.Values(hostIDs)) {
		if err := q.LockHostForDisruption(ctx, id); err != nil {
			return err
		}
	}
	if err := fn(disruptionTx{q: q}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (t disruptionTx) PatchRunHold(ctx context.Context, hostID string) (*RunHold, error) {
	return runHold(ctx, t.q, hostID)
}

func (t disruptionTx) HostRebootInProgress(ctx context.Context, hostID string) (bool, error) {
	return t.q.HostRebootInProgress(ctx, hostID)
}

func (t disruptionTx) GuestIsPatching(ctx context.Context, nodeHostID string) (bool, error) {
	return t.q.GuestOfHostIsPatching(ctx, nodeHostID)
}

func (t disruptionTx) NodeIsBusy(ctx context.Context, nodeHostID string) (bool, error) {
	return t.q.HostIsPatchingOrRebooting(ctx, nodeHostID)
}

// StartActions puts a claimed run in phase pre with its steps.
func (t disruptionTx) StartActions(ctx context.Context, runID string) error {
	n, err := t.q.StartPatchRunActions(ctx, runID)
	if err != nil || n == 0 {
		return err
	}
	for i, kind := range []string{StepGuestCheck, StepGuestSnapshot, StepHealthCheck} {
		if err := t.q.InsertPatchRunStep(ctx, db.InsertPatchRunStepParams{ID: uuid.NewString(), PatchRunID: runID, Ordinal: int32(i + 1), Kind: kind}); err != nil {
			return err
		}
	}
	return nil
}

func (t disruptionTx) BatchAtLimit(ctx context.Context, batchID string) (bool, error) {
	b, err := t.q.GetPatchBatch(ctx, batchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	n, err := t.q.CountBatchDisruptions(ctx, &batchID)
	if err != nil {
		return false, err
	}
	return int64(n) >= int64(b.MaxConcurrent), nil
}

// ClaimRun moves the run to running. A batch run also needs a free slot, checked under the batch row lock
// so two hosts cannot take the last one; a batch host still restarting from its post-patch reboot holds a slot.
func (t disruptionTx) ClaimRun(ctx context.Context, runID string, batchID *string) (bool, error) {
	if batchID != nil {
		limit, err := t.q.LockPatchBatch(ctx, *batchID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return false, err
		default:
			n, err := t.q.CountBatchDisruptions(ctx, batchID)
			if err != nil {
				return false, err
			}
			if int64(n) >= int64(limit) {
				return false, nil
			}
		}
	}
	n, err := t.q.MarkPatchRunDispatched(ctx, runID)
	return n > 0, err
}

// CoordinationHold locks every enabled coordination rule the host is a member of, in ID order, and returns
// the one holding the disruption back (the one with the shortest wait when several do), or nil. A rule with
// reboots_only ignores patch runs: they neither count nor are held.
func (t disruptionTx) CoordinationHold(ctx context.Context, hostID string, reboot bool, dueAt time.Time) (*CoordinationHold, error) {
	rules, err := t.q.ListCoordinationRulesForHost(ctx, hostID)
	if err != nil || len(rules) == 0 {
		return nil, err
	}
	for _, r := range rules {
		if err := t.q.LockCoordinationRule(ctx, r.ID); err != nil {
			return nil, err
		}
	}
	var hold *CoordinationHold
	for _, r := range rules {
		if r.RebootsOnly && !reboot {
			continue
		}
		var why string
		switch r.Kind {
		case "max_concurrent", "mutually_exclusive":
			n, err := t.q.CountCoordinationDisruptions(ctx, db.CountCoordinationDisruptionsParams{HostID: hostID, RebootsOnly: r.RebootsOnly, RuleID: r.ID,
				IsReboot: reboot, DueAt: pgtime.From(dueAt)})
			if err != nil {
				return nil, err
			}
			limit := int32(1)
			if r.Kind == "max_concurrent" && r.LimitCount != nil {
				limit = *r.LimitCount
			}
			if n >= limit {
				why = fmt.Sprintf("coordination rule %q allows %d disrupted at a time and %d other hosts are", r.Name, limit, n)
				if r.Kind == "mutually_exclusive" {
					why = fmt.Sprintf("coordination rule %q: another of its hosts is disrupted", r.Name)
				}
			}
		case "after":
			n, err := t.q.CountPendingPredecessors(ctx, db.CountPendingPredecessorsParams{HostID: hostID, RebootsOnly: r.RebootsOnly, DueAt: pgtime.From(dueAt), RuleID: r.ID})
			if err != nil {
				return nil, err
			}
			if n > 0 {
				why = fmt.Sprintf("coordination rule %q: %d hosts that go first have not finished", r.Name, n)
			}
		}
		if why == "" {
			continue
		}
		h := &CoordinationHold{RuleID: r.ID, RuleName: r.Name, Reason: why, WaitMinutes: r.WaitMinutes}
		if hold == nil || (h.WaitMinutes != nil && (hold.WaitMinutes == nil || *h.WaitMinutes < *hold.WaitMinutes)) {
			hold = h
		}
	}
	return hold, nil
}

func (t disruptionTx) MarkRebootSent(ctx context.Context, id string, bootTime *time.Time) (bool, error) {
	n, err := t.q.MarkHostRebootSent(ctx, db.MarkHostRebootSentParams{ID: id, BootTime: pgtime.FromPtrTz(bootTime)})
	return n > 0, err
}

// GuestIsStuck reports whether a snapshot may have left the host locked, paused or frozen.
func (s *PatchRunsStore) GuestIsStuck(ctx context.Context, hostID string) (bool, error) {
	snap, err := StuckSnapshotOf(ctx, s.db.DB(ctx).Queries, hostID)
	return snap != nil, err
}

// LinkedNode is the hypervisor node a host has a verified link to, or "".
func (s *PatchRunsStore) LinkedNode(ctx context.Context, hostID string) (string, error) {
	id, err := s.db.DB(ctx).Queries.GetLinkedNodeID(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// GetBatch returns a patch batch, or nil when it does not exist.
func (s *PatchRunsStore) GetBatch(ctx context.Context, id string) (*db.PatchBatch, error) {
	b, err := s.db.DB(ctx).Queries.GetPatchBatch(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ReserveBatchSlots reserves count stagger positions in the batch and returns the first.
func (s *PatchRunsStore) ReserveBatchSlots(ctx context.Context, batchID string, count int) (int, error) {
	first, err := s.db.DB(ctx).Queries.ReservePatchBatchSlots(ctx, db.ReservePatchBatchSlotsParams{ID: batchID, Count: safeconv.ClampToInt32(count)})
	return int(first), err
}

// BatchHasOpenWork reports whether the batch has no runs yet or still has a run or post-patch reboot in progress.
func (s *PatchRunsStore) BatchHasOpenWork(ctx context.Context, batchID string) (bool, error) {
	open, err := s.db.DB(ctx).Queries.PatchBatchHasOpenWork(ctx, &batchID)
	return open != nil && *open, err
}

// HostHasActiveRun reports whether the host has a queued, validating or running patch run.
func (s *PatchRunsStore) HostHasActiveRun(ctx context.Context, hostID string) (bool, error) {
	return s.db.DB(ctx).Queries.HostHasActivePatchRun(ctx, hostID)
}

// MarkEndedByAgent records that the agent reported the end of the run, whatever status the run already has.
func (s *PatchRunsStore) MarkEndedByAgent(ctx context.Context, id string) error {
	return s.db.DB(ctx).Queries.MarkPatchRunEndedByAgent(ctx, id)
}

// MarkDispatched moves a run to running only if it is still awaiting dispatch.
func (s *PatchRunsStore) MarkDispatched(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	_, err := d.Queries.MarkPatchRunDispatched(ctx, id)
	return err
}

// Cancel transitions a patch run to the cancelled terminal state on a
// user-initiated stop. Returns the number of rows affected; zero means another
// caller already terminated the run (status guard). Deliberately does NOT
// update shell_output so progress chunks streamed after our caller read the
// row are preserved.
func (s *PatchRunsStore) Cancel(ctx context.Context, id, errorMessage string) (int64, error) {
	d := s.db.DB(ctx)
	var errPtr *string
	if errorMessage != "" {
		errPtr = &errorMessage
	}
	params := db.MarkPatchRunCancelledByUserParams{ID: id, ErrorMessage: errPtr}
	if !clientscope.IsClient(ctx) {
		return d.Queries.MarkPatchRunCancelledByUser(ctx, params)
	}
	tx, err := clientscope.Begin(ctx, d.Begin)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	n, err := d.Queries.WithTx(tx).MarkPatchRunCancelledByUser(ctx, params)
	if err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}

// QueryRow reads one row from the request's database.
func (s *PatchRunsStore) QueryRow(ctx context.Context) clientscope.QueryRow {
	return s.db.DB(ctx).RawQueryRow
}

// clientSnapshot notes in a run's policy snapshot which client asked for it, so the queue can check again before it starts.
func clientSnapshot(ctx context.Context, snapshot []byte) []byte {
	if s, ok := clientscope.From(ctx); ok {
		return withRunClient(snapshot, s.ClientID)
	}
	return snapshot
}

// KeepRunClient copies the client a run was requested by into the snapshot of the run that replaces it.
func KeepRunClient(from, to []byte) []byte {
	var was struct {
		ClientID string `json:"client_id"`
	}
	if json.Unmarshal(from, &was) != nil || was.ClientID == "" {
		return to
	}
	return withRunClient(to, was.ClientID)
}

func withRunClient(snapshot []byte, clientID string) []byte {
	m := map[string]json.RawMessage{}
	_ = json.Unmarshal(snapshot, &m)
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	m["client_id"], _ = json.Marshal(clientID)
	out, _ := json.Marshal(m)
	return out
}

// CancelOrphanedDryRunUse cancels a run that was never queued and, in the same transaction, gives back the dry run it used up.
func (s *PatchRunsStore) CancelOrphanedDryRunUse(ctx context.Context, hostID, runID, dryRunID, errorMessage string) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := d.Queries.WithTx(tx)
	if err := lockRunHost(ctx, q, hostID); err != nil {
		return err
	}
	n, err := q.MarkPatchRunCancelledByUser(ctx, db.MarkPatchRunCancelledByUserParams{ID: runID, ErrorMessage: nonEmpty(errorMessage)})
	if err != nil {
		return err
	}
	if n > 0 {
		if err := q.GiveBackDryRun(ctx, dryRunID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ApprovedDryRuns returns those of ids that are dry runs with the status approved, with the run that came of each.
func (s *PatchRunsStore) ApprovedDryRuns(ctx context.Context, ids []string) ([]db.ListApprovedDryRunsRow, error) {
	return s.db.DB(ctx).Queries.ListApprovedDryRuns(ctx, ids)
}

// CancelOrphanedRetry cancels a retry whose task never reached the queue and frees the run it retried,
// so that run can be retried again. Returns the number of runs cancelled.
func (s *PatchRunsStore) CancelOrphanedRetry(ctx context.Context, hostID, runID, sourceID, errorMessage string) (int64, error) {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	if err := lockRunHost(ctx, q, hostID); err != nil {
		return 0, err
	}
	n, err := q.MarkPatchRunCancelledByUser(ctx, db.MarkPatchRunCancelledByUserParams{ID: runID, ErrorMessage: nonEmpty(errorMessage)})
	if err != nil {
		return 0, err
	}
	if n > 0 {
		if _, err := q.ReleasePatchRunRetry(ctx, db.ReleasePatchRunRetryParams{ID: sourceID, RetriedAsRunID: &runID}); err != nil {
			return 0, err
		}
	}
	return n, tx.Commit(ctx)
}

// MarkRunsAgentDisconnected marks every running patch run for the given host
// as agent_disconnected. Returns the number of rows updated.
func (s *PatchRunsStore) MarkRunsAgentDisconnected(ctx context.Context, hostID, errorMessage string) (int64, error) {
	d := s.db.DB(ctx)
	var errPtr *string
	if errorMessage != "" {
		errPtr = &errorMessage
	}
	return d.Queries.MarkPatchRunsAgentDisconnected(ctx, db.MarkPatchRunsAgentDisconnectedParams{
		ErrorMessage: errPtr,
		HostID:       hostID,
	})
}

// SetPolicySnapshot stores the effective policy snapshot on a run (called at trigger/approve time).
func (s *PatchRunsStore) SetPolicySnapshot(ctx context.Context, id string, policyID, policyName *string, snapshot []byte) error {
	d := s.db.DB(ctx)
	return d.Queries.SetPatchRunPolicySnapshot(ctx, db.SetPatchRunPolicySnapshotParams{
		ID:             id,
		PolicyID:       policyID,
		PolicyName:     policyName,
		PolicySnapshot: snapshot,
	})
}

// SetScheduledAt stores when a queued patch run is scheduled to execute.
func (s *PatchRunsStore) SetScheduledAt(ctx context.Context, id string, scheduledAt time.Time) error {
	d := s.db.DB(ctx)
	return d.Queries.UpdatePatchRunScheduledAt(ctx, db.UpdatePatchRunScheduledAtParams{
		ID:          id,
		ScheduledAt: pgtime.From(scheduledAt),
	})
}

// ClearScheduledAt removes the scheduled_at field (used when a run executes immediately).
func (s *PatchRunsStore) ClearScheduledAt(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.ClearScheduledAt(ctx, id)
}

// ErrRunNotDeletable means the run has started, ended or gone since it was read.
var ErrRunNotDeletable = errors.New("patch run can no longer be deleted")

// Delete removes a run someone decided against. When a host policy started it, its host is not patched
// again in the same window or rollout.
func (s *PatchRunsStore) Delete(ctx context.Context, id, hostID string, userID *string) error {
	d := s.db.DB(ctx)
	tx, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	if err := lockRunHost(ctx, q, hostID); err != nil {
		if errors.Is(err, ErrPatchRunHostNotFound) {
			return nil
		}
		return err
	}
	if _, err := q.LockDeletablePatchRun(ctx, id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRunNotDeletable
		}
		return err
	}
	reason := "its patch run was deleted before it started"
	if err := q.RefusePolicyFireOfRun(ctx, db.RefusePolicyFireOfRunParams{Refusal: &reason, RunID: id}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM rollouts ro JOIN patch_runs r ON ro.id = r.policy_snapshot ->> 'rollout_id' WHERE r.id = $1 FOR KEY SHARE OF ro`, id); err != nil {
		return err
	}
	if err := q.MoveRolloutHostToApprovedRun(ctx, &id); err != nil {
		return err
	}
	skipped, err := q.SkipRolloutHostOfRun(ctx, db.SkipRolloutHostOfRunParams{Detail: &reason, RunID: id})
	if err != nil {
		return err
	}
	for _, h := range skipped {
		if err := rolloutEvent(ctx, q, h.RolloutID, "host_skipped", &h.HostID, userID, map[string]any{"ring": h.RingOrdinal, "reason": reason}); err != nil {
			return err
		}
	}
	if err := q.DeletePatchRun(ctx, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// List returns paginated patch runs with optional filters and sort.
func (s *PatchRunsStore) List(ctx context.Context, hostID, status, patchType, sortBy, sortDir string, limit, offset int) ([]db.ListPatchRunsRow, int64, error) {
	d := s.db.DB(ctx)
	dbParams := db.ListPatchRunsParams{
		HostID:    hostID,
		Status:    status,
		PatchType: patchType,
		LimitArg:  safeconv.ClampToInt32(limit),
		OffsetArg: safeconv.ClampToInt32(offset),
	}
	orderParams := db.ListPatchRunsOrderByStartedAtParams{
		HostID: hostID, Status: status, PatchType: patchType,
		OffsetArg: safeconv.ClampToInt32(offset), LimitArg: safeconv.ClampToInt32(limit),
	}
	countParams := db.CountPatchRunsParams{HostID: hostID, Status: status, PatchType: patchType}

	var rows []db.ListPatchRunsRow
	var err error

	switch sortBy {
	case "started_at":
		if sortDir == "asc" {
			r, e := d.Queries.ListPatchRunsOrderByStartedAtAsc(ctx, db.ListPatchRunsOrderByStartedAtAscParams(orderParams))
			err = e
			rows = convertStartedAtAscRows(r)
		} else {
			r, e := d.Queries.ListPatchRunsOrderByStartedAt(ctx, orderParams)
			err = e
			rows = convertStartedAtRows(r)
		}
	case "completed_at":
		if sortDir == "asc" {
			r, e := d.Queries.ListPatchRunsOrderByCompletedAtAsc(ctx, db.ListPatchRunsOrderByCompletedAtAscParams(orderParams))
			err = e
			rows = convertCompletedAtAscRows(r)
		} else {
			r, e := d.Queries.ListPatchRunsOrderByCompletedAt(ctx, db.ListPatchRunsOrderByCompletedAtParams(orderParams))
			err = e
			rows = convertCompletedAtRows(r)
		}
	case "status":
		if sortDir == "desc" {
			r, e := d.Queries.ListPatchRunsOrderByStatusDesc(ctx, db.ListPatchRunsOrderByStatusDescParams(orderParams))
			err = e
			rows = convertStatusDescRows(r)
		} else {
			r, e := d.Queries.ListPatchRunsOrderByStatus(ctx, db.ListPatchRunsOrderByStatusParams(orderParams))
			err = e
			rows = convertStatusRows(r)
		}
	case "created_at":
		if sortDir == "asc" {
			r, e := d.Queries.ListPatchRunsOrderByCreatedAtAsc(ctx, db.ListPatchRunsOrderByCreatedAtAscParams(orderParams))
			err = e
			rows = convertCreatedAtAscRows(r)
		} else {
			rows, err = d.Queries.ListPatchRuns(ctx, dbParams)
		}
	default:
		// created_at (default)
		rows, err = d.Queries.ListPatchRuns(ctx, dbParams)
	}

	if err != nil {
		return nil, 0, err
	}
	count, err := d.Queries.CountPatchRuns(ctx, countParams)
	if err != nil {
		return nil, 0, err
	}
	return rows, count, nil
}

func convertStartedAtRows(r []db.ListPatchRunsOrderByStartedAtRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertStartedAtAscRows(r []db.ListPatchRunsOrderByStartedAtAscRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertCompletedAtRows(r []db.ListPatchRunsOrderByCompletedAtRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertCompletedAtAscRows(r []db.ListPatchRunsOrderByCompletedAtAscRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertStatusRows(r []db.ListPatchRunsOrderByStatusRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertStatusDescRows(r []db.ListPatchRunsOrderByStatusDescRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

func convertCreatedAtAscRows(r []db.ListPatchRunsOrderByCreatedAtAscRow) []db.ListPatchRunsRow {
	out := make([]db.ListPatchRunsRow, len(r))
	for i := range r {
		out[i] = db.ListPatchRunsRow(r[i])
	}
	return out
}

// ListActive returns runs with status queued or running.
func (s *PatchRunsStore) ListActive(ctx context.Context) ([]db.ListActivePatchRunsRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListActivePatchRuns(ctx)
}

// GetDashboard returns dashboard summary: total count, by status, recent runs, active runs.
// nil hostIDs is unscoped; a non-nil slice (even empty) scopes total, byStatus and recent.
func (s *PatchRunsStore) GetDashboard(ctx context.Context, hostIDs []string) (total int64, byStatus map[string]int, recent []db.ListRecentPatchRunsRow, active []db.ListActivePatchRunsRow, err error) {
	d := s.db.DB(ctx)
	total, err = d.Queries.CountPatchRunsTotal(ctx, hostIDs)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	statusRows, err := d.Queries.ListPatchRunsByStatus(ctx, hostIDs)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	byStatus = make(map[string]int)
	for _, r := range statusRows {
		byStatus[r.Status] = int(r.Count)
	}
	recent, err = d.Queries.ListRecentPatchRuns(ctx, db.ListRecentPatchRunsParams{HostIds: hostIDs, RowLimit: 10})
	if err != nil {
		return 0, nil, nil, nil, err
	}
	active, err = d.Queries.ListActivePatchRuns(ctx)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	return total, byStatus, recent, active, nil
}

// OtherApprovers says whether a user other than userID could approve a run that does not reboot its host,
// and one that may.
func (s *PatchRunsStore) OtherApprovers(ctx context.Context, userID string) (withoutReboot, withReboot bool, err error) {
	row, err := s.db.DB(ctx).Queries.OtherPatchRunApprovers(ctx, userID)
	return row.WithoutReboot, row.WithReboot, err
}

// RunsThatNeedYou are the counts behind the runs list's "Needs you" line.
type RunsThatNeedYou struct {
	// AwaitingFromOthers is runs waiting for approval, inside their window, that userID did not request.
	AwaitingFromOthers int
	// OwnHostIDs has one host per run userID requested that waits for approval without a pinned four-eyes rule.
	OwnHostIDs []string
	// FailedRecent is runs that failed, timed out or lost their agent since failedSince.
	FailedRecent int
}

// RunsThatNeedYou counts what the runs list's "Needs you" line shows to userID.
func (s *PatchRunsStore) RunsThatNeedYou(ctx context.Context, userID string, now, failedSince time.Time) (*RunsThatNeedYou, error) {
	q := s.db.DB(ctx).Queries
	c, err := q.CountRunsThatNeedYou(ctx, db.CountRunsThatNeedYouParams{Now: pgtime.From(now), UserID: userID, FailedSince: pgtime.From(failedSince)})
	if err != nil {
		return nil, err
	}
	out := &RunsThatNeedYou{AwaitingFromOthers: int(c.AwaitingFromOthers), FailedRecent: int(c.FailedRecent)}
	if userID != "" {
		if out.OwnHostIDs, err = q.ListOwnRunsAwaitingApproval(ctx, db.ListOwnRunsAwaitingApprovalParams{Now: pgtime.From(now), UserID: userID}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *PatchRunsStore) CountByStatus(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.DB(ctx).Queries.CountAllPatchRunsByStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Status] = int(r.Count)
	}
	return out, nil
}

// PatchPoliciesStore provides patch policy access.
type PatchPoliciesStore struct {
	db database.DBProvider
}

// NewPatchPoliciesStore creates a new patch policies store.
func NewPatchPoliciesStore(db database.DBProvider) *PatchPoliciesStore {
	return &PatchPoliciesStore{db: db}
}

// ResolveEffectivePolicy returns the effective patch policy for a host.
// Precedence: direct host assignment > first group assignment (by created_at) that contains host.
// Exclusions only apply to group-based assignments; a direct assignment cannot be excluded.
func (s *PatchPoliciesStore) ResolveEffectivePolicy(ctx context.Context, hostID string) (*db.PatchPolicy, error) {
	d := s.db.DB(ctx)
	// 1. Direct host assignment - exclusions do not apply here.
	policy, err := d.Queries.GetDirectPatchPolicyAssignment(ctx, hostID)
	if err == nil {
		return &policy, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	// 2. Group assignments - exclusions apply.
	groupIDs, err := d.Queries.GetHostGroupMemberships(ctx, hostID)
	if err != nil {
		return nil, err
	}
	for _, gid := range groupIDs {
		policy, err := d.Queries.GetPatchPolicyByGroupAssignment(ctx, gid)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		excluded, err := d.Queries.ExistsPatchPolicyExclusion(ctx, db.ExistsPatchPolicyExclusionParams{
			PatchPolicyID: policy.ID,
			HostID:        hostID,
		})
		if err != nil {
			return nil, err
		}
		if !excluded {
			return &policy, nil
		}
	}
	return nil, nil
}

// ScheduleMeta describes the timezone resolution applied to a fixed-time policy
// computation. The caller (handler) uses it to populate the policy snapshot
// stored on the run and to log scheduling decisions for audit.
type ScheduleMeta struct {
	// Timezone is the IANA name actually used to compute the run instant.
	// "UTC" when the policy is not a fixed_time schedule or when the resolved
	// zone could not be loaded.
	Timezone string
	// Source is one of "org", "utc-fallback", or "n/a" (for non-fixed-time
	// schedules where timezone is irrelevant).
	Source string
	// Err is non-nil when fixed_time_utc could not be parsed; the caller
	// should log it and treat the run as immediate (now).
	Err error
}

// ParseHHMM parses an HH:MM or HH:MM:SS string and returns the components.
// Range-validates each component. Exported so handler-level input validation
// rejects the same malformed values that the scheduler would later reject.
func ParseHHMM(s string) (h, m, sec int, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, 0, 0, errors.New("empty time value")
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, 0, errors.New("expected HH:MM or HH:MM:SS")
	}
	hh, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, 0, err
	}
	mm, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, 0, err
	}
	ss := 0
	if len(parts) == 3 {
		ss, err = strconv.Atoi(parts[2])
		if err != nil {
			return 0, 0, 0, err
		}
	}
	if hh < 0 || hh > 23 || mm < 0 || mm > 59 || ss < 0 || ss > 59 {
		return 0, 0, 0, errors.New("time component out of range")
	}
	return hh, mm, ss, nil
}

// NextFixedWallClockUTC returns the next absolute time at which the wall-clock
// time hhmm (HH:MM or HH:MM:SS) elapses in loc, on or after now. The result is
// returned as a UTC instant. Errors on malformed input.
//
// DST behavior (Go's time.Date semantics):
//   - Spring-forward (the local hour does not exist, e.g. 02:30 on the
//     transition day): time.Date normalizes forward, so 02:30 local becomes
//     03:30 local on that day.
//   - Fall-back (the local hour occurs twice): time.Date selects the
//     standard-time (post-shift) occurrence — i.e. the later of the two
//     wall-clock instants.
//
// Both behaviors are documented in the admin guide.
func NextFixedWallClockUTC(now time.Time, hhmm string, loc *time.Location) (time.Time, error) {
	h, m, s, err := ParseHHMM(hhmm)
	if err != nil {
		return time.Time{}, err
	}
	if loc == nil {
		loc = time.UTC
	}
	// Anchor "today" in the target location so the calendar date matches the
	// zone in which the operator set the policy.
	nowLocal := now.In(loc)
	candidate := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), h, m, s, 0, loc)
	if !candidate.After(now) {
		// Build the next-day instant via time.Date (not AddDate on the
		// absolute instant) so the wall-clock hour is preserved across DST
		// transitions.
		candidate = time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+1, h, m, s, 0, loc)
	}
	return candidate.UTC(), nil
}

// ComputeRunAtWithMeta returns when a patch should run based on policy and the
// timezone resolution that was applied. The orgTimezone parameter should be
// the resolved organization-wide IANA name (via config.ResolveTimezone in the
// caller). For fixed_time schedules, the policy's own Timezone column is
// intentionally ignored: scheduling is governed by the org-resolved zone so
// there is a single source of truth across the system.
//
// Returns UTC; storage via pgtype.Timestamp expects UTC (see pgtime package).
func (s *PatchPoliciesStore) ComputeRunAtWithMeta(policy *db.PatchPolicy, orgTimezone string) (time.Time, ScheduleMeta) {
	now := time.Now().UTC()
	if policy == nil || policy.PatchDelayType == "immediate" {
		return now, ScheduleMeta{Timezone: "UTC", Source: "n/a"}
	}
	if policy.PatchDelayType == "delayed" && policy.DelayMinutes != nil {
		return now.Add(time.Duration(*policy.DelayMinutes) * time.Minute), ScheduleMeta{Timezone: "UTC", Source: "n/a"}
	}
	if policy.PatchDelayType == "fixed_time" && policy.FixedTimeUtc != nil && *policy.FixedTimeUtc != "" {
		loc, source, tzName := resolveScheduleLocation(orgTimezone)
		runAt, err := NextFixedWallClockUTC(now, *policy.FixedTimeUtc, loc)
		if err != nil {
			return now, ScheduleMeta{Timezone: tzName, Source: source, Err: err}
		}
		return runAt, ScheduleMeta{Timezone: tzName, Source: source}
	}
	return now, ScheduleMeta{Timezone: "UTC", Source: "n/a"}
}

// resolveScheduleLocation loads the time.Location for orgTimezone, falling
// back to UTC when the value is empty or unparseable. Returns the location,
// the source label ("org" / "utc-fallback"), and the IANA name actually used.
func resolveScheduleLocation(orgTimezone string) (*time.Location, string, string) {
	if orgTimezone != "" {
		if loc, err := time.LoadLocation(orgTimezone); err == nil {
			return loc, "org", orgTimezone
		}
	}
	return time.UTC, "utc-fallback", "UTC"
}

// List returns all patch policies.
func (s *PatchPoliciesStore) List(ctx context.Context) ([]db.PatchPolicy, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListPatchPolicies(ctx)
}

// GetByID returns a patch policy by ID.
func (s *PatchPoliciesStore) GetByID(ctx context.Context, id string) (*db.PatchPolicy, error) {
	d := s.db.DB(ctx)
	policy, err := d.Queries.GetPatchPolicyByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &policy, nil
}

// Create creates a new patch policy.
func (s *PatchPoliciesStore) Create(ctx context.Context, name, description, patchDelayType string, delayMinutes *int32, fixedTimeUtc, timezone *string) (string, error) {
	d := s.db.DB(ctx)
	id := uuid.New().String()
	var desc *string
	if description != "" {
		desc = &description
	}
	err := d.Queries.CreatePatchPolicy(ctx, db.CreatePatchPolicyParams{
		ID:             id,
		Name:           name,
		Description:    desc,
		PatchDelayType: patchDelayType,
		DelayMinutes:   delayMinutes,
		FixedTimeUtc:   fixedTimeUtc,
		Timezone:       timezone,
	})
	return id, err
}

// Update updates a patch policy.
func (s *PatchPoliciesStore) Update(ctx context.Context, id, name, description, patchDelayType string, delayMinutes *int32, fixedTimeUtc, timezone *string) error {
	d := s.db.DB(ctx)
	var desc *string
	if description != "" {
		desc = &description
	}
	return d.Queries.UpdatePatchPolicy(ctx, db.UpdatePatchPolicyParams{
		ID:             id,
		Name:           name,
		Description:    desc,
		PatchDelayType: patchDelayType,
		DelayMinutes:   delayMinutes,
		FixedTimeUtc:   fixedTimeUtc,
		Timezone:       timezone,
	})
}

// Delete deletes a patch policy.
func (s *PatchPoliciesStore) Delete(ctx context.Context, id string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeletePatchPolicy(ctx, id)
}

// PatchPolicyAssignmentsStore provides patch policy assignment access.
type PatchPolicyAssignmentsStore struct {
	db database.DBProvider
}

// NewPatchPolicyAssignmentsStore creates a new patch policy assignments store.
func NewPatchPolicyAssignmentsStore(db database.DBProvider) *PatchPolicyAssignmentsStore {
	return &PatchPolicyAssignmentsStore{db: db}
}

// ListByPolicy returns assignments for a policy.
func (s *PatchPolicyAssignmentsStore) ListByPolicy(ctx context.Context, policyID string) ([]db.PatchPolicyAssignment, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListPatchPolicyAssignmentsByPolicy(ctx, policyID)
}

// Create creates an assignment.
func (s *PatchPolicyAssignmentsStore) Create(ctx context.Context, policyID, targetType, targetID string) (string, error) {
	d := s.db.DB(ctx)
	id := uuid.New().String()
	err := d.Queries.CreatePatchPolicyAssignment(ctx, db.CreatePatchPolicyAssignmentParams{
		ID:            id,
		PatchPolicyID: policyID,
		TargetType:    targetType,
		TargetID:      targetID,
	})
	return id, err
}

// Delete deletes an assignment by ID.
func (s *PatchPolicyAssignmentsStore) Delete(ctx context.Context, assignmentID string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeletePatchPolicyAssignment(ctx, assignmentID)
}

// GetByID returns an assignment by ID.
func (s *PatchPolicyAssignmentsStore) GetByID(ctx context.Context, id string) (*db.PatchPolicyAssignment, error) {
	d := s.db.DB(ctx)
	a, err := d.Queries.GetPatchPolicyAssignmentByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return &a, nil
}

// PatchPolicyExclusionsStore provides patch policy exclusion access.
type PatchPolicyExclusionsStore struct {
	db database.DBProvider
}

// NewPatchPolicyExclusionsStore creates a new patch policy exclusions store.
func NewPatchPolicyExclusionsStore(db database.DBProvider) *PatchPolicyExclusionsStore {
	return &PatchPolicyExclusionsStore{db: db}
}

// ListByPolicy returns exclusions for a policy with host info.
func (s *PatchPolicyExclusionsStore) ListByPolicy(ctx context.Context, policyID string) ([]db.ListPatchPolicyExclusionsRow, error) {
	d := s.db.DB(ctx)
	return d.Queries.ListPatchPolicyExclusions(ctx, policyID)
}

// Create creates an exclusion.
func (s *PatchPolicyExclusionsStore) Create(ctx context.Context, policyID, hostID string) (string, error) {
	d := s.db.DB(ctx)
	id := uuid.New().String()
	err := d.Queries.CreatePatchPolicyExclusion(ctx, db.CreatePatchPolicyExclusionParams{
		ID:            id,
		PatchPolicyID: policyID,
		HostID:        hostID,
	})
	return id, err
}

// Delete deletes an exclusion.
func (s *PatchPolicyExclusionsStore) Delete(ctx context.Context, policyID, hostID string) error {
	d := s.db.DB(ctx)
	return d.Queries.DeletePatchPolicyExclusion(ctx, db.DeletePatchPolicyExclusionParams{
		PatchPolicyID: policyID,
		HostID:        hostID,
	})
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func failureCause(status string, errorMessage *string, output string) (*string, *string) {
	msg := ""
	if errorMessage != nil {
		msg = *errorMessage
	}
	cause, evidence := patchfailure.Classify(status, msg, output)
	return nonEmpty(cause), nonEmpty(evidence)
}

// BackfillFailureCauses stores the likely cause of up to maxRows failed runs that have none (runs that
// failed before causes were stored), reading at most about maxBytes of their logs. Returns how many it stored.
func BackfillFailureCauses(ctx context.Context, q *db.Queries, maxRows int32, maxBytes int64) (int, error) {
	rows, err := q.ListUnclassifiedFailedPatchRuns(ctx, maxRows)
	if err != nil {
		return 0, err
	}
	stored := 0
	var read int64
	for i, r := range rows {
		if i > 0 && read+r.OutputBytes > maxBytes {
			break
		}
		read += r.OutputBytes
		in, err := q.GetUnclassifiedFailedPatchRun(ctx, r.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return stored, err
		}
		cause, evidence := failureCause("failed", in.ErrorMessage, in.ShellOutput)
		if cause == nil {
			continue
		}
		n, err := q.SetPatchRunFailureCause(ctx, db.SetPatchRunFailureCauseParams{ID: r.ID, FailureCause: cause, FailureEvidence: evidence})
		if err != nil {
			return stored, err
		}
		stored += int(n)
	}
	return stored, nil
}

// ErrRunNotAwaitingApproval is returned when a run to decline is no longer waiting for approval.
var ErrRunNotAwaitingApproval = errors.New("patch run is no longer waiting for approval")

// Decline ends a run that is waiting for approval as declined, with the audit entry in the same
// transaction, and returns the status it had. Returns ErrRunNotAwaitingApproval when it was not waiting.
func (s *PatchRunsStore) Decline(ctx context.Context, id string, declinedBy *string, reason string, audit *AuditEntry) (*db.DeclinePatchRunRow, error) {
	d := s.db.DB(ctx)
	tx, err := clientscope.Begin(ctx, d.Begin)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback(context.WithoutCancel(ctx))
	}()
	q := d.Queries.WithTx(tx)
	row, err := q.DeclinePatchRun(ctx, db.DeclinePatchRunParams{ID: id, DeclinedByUserID: declinedBy, DeclineReason: &reason})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrRunNotAwaitingApproval
	}
	if err != nil {
		return nil, err
	}
	if audit != nil {
		if err := insertAuditLog(ctx, q, *audit); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &row, nil
}

// ActiveRunForHost returns the host's queued, validating or running run, or nil.
func (s *PatchRunsStore) ActiveRunForHost(ctx context.Context, hostID string) (*db.GetActivePatchRunForHostRow, error) {
	row, err := s.db.DB(ctx).Queries.GetActivePatchRunForHost(ctx, hostID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
