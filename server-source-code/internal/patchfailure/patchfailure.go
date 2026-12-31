// Package patchfailure names the likely cause of a patch run that did not succeed.
package patchfailure

import (
	"regexp"
	"strings"
)

// Causes a run can be classified with.
const (
	DpkgInterrupted      = "dpkg_interrupted"
	PackageManagerLocked = "package_manager_locked"
	NetworkUnreachable   = "network_unreachable"
	DiskFull             = "disk_full"
	HeldPackages         = "held_packages"
	RepoAuth             = "repo_auth"
	InstallScriptFailed  = "install_script_failed"
	AgentDisconnected    = "agent_disconnected"
	Interrupted          = "interrupted"
	TimedOut             = "timed_out"
	WindowClosed         = "window_closed"
	Cancelled            = "cancelled"
	NoSnapshot           = "no_snapshot"
	WentOffline          = "went_offline"
	PackageNotFound      = "package_not_found"
	Unknown              = "unknown"
)

const maxEvidenceRunes = 300

type rule struct {
	cause   string
	needles []string
}

var rules = []rule{
	{NoSnapshot, []string{"the snapshot before patching could not be taken"}},
	{WentOffline, []string{"agent was offline when patching should have started"}},
	{DpkgInterrupted, []string{"dpkg was interrupted", "dpkg --configure -a"}},
	{PackageManagerLocked, []string{
		"could not get lock", "unable to acquire the dpkg frontend lock", "is held by process",
		"waiting for process with pid", "another app is currently holding the yum lock",
		"database is locked", "system management is locked",
	}},
	{DiskFull, []string{"no space left on device", "you don't have enough free space", "disk quota exceeded"}},
	{RepoAuth, []string{
		"no_pubkey", "signatures couldn't be verified", "gpg check failed", "is not signed",
		"401 unauthorized", "403 forbidden",
	}},
	{InstallScriptFailed, []string{
		"subprocess installed post-installation script returned error",
		"post-installation script subprocess returned error", "scriptlet failed", "error processing package",
	}},
	{HeldPackages, []string{"held packages", "have held broken packages", "unmet dependencies", "conflicts with", "problem: ", "nothing provides"}},
	{NetworkUnreachable, []string{
		"could not resolve", "temporary failure resolving", "failed to fetch", "cannot retrieve repository",
		"curl error", "connection timed out", "no route to host", "all mirrors were tried", "failed to download metadata",
	}},
}

// Checked only when no rule matches: a package is also not found when its repository could not be read.
var (
	packageNotFound = regexp.MustCompile(`no match for argument: \S` +
		`|unable to find a match: \S` +
		`|no package \S+ available` +
		`|unable to locate package \S` +
		`|package '[^']+' has no installation candidate` +
		`|version '[^']+' for '[^']+' was not found` +
		`|no provider of '[^']+' found` +
		`|package '[^']+' not found` +
		`|\S \(no such package\)` +
		`|target not found: \S` +
		`|no packages available to \S+ matching '`)
	noPackageMarked = regexp.MustCompile(`no packages marked for (upgrade|update)`)
)

// Applies reports whether a run in status has a failure cause.
func Applies(status string) bool {
	switch status {
	case "failed", "timed_out", "agent_disconnected", "cancelled":
		return true
	}
	return false
}

// Classify returns the cause code and the log line that shows it for a run in status, or two empty
// strings for a status that is not a failure. Evidence is empty when no single line shows the cause.
func Classify(status, errorMessage, shellOutput string) (cause, evidence string) {
	switch status {
	case "failed":
		for _, text := range []string{shellOutput, errorMessage} {
			if c, line := lastMatch(text); c != "" {
				return c, evidenceLine(line)
			}
		}
		for _, re := range []*regexp.Regexp{packageNotFound, noPackageMarked} {
			for _, text := range []string{shellOutput, errorMessage} {
				if line := lastLine(text, re.MatchString); line != "" {
					return PackageNotFound, evidenceLine(line)
				}
			}
		}
		return Unknown, ""
	case "timed_out":
		msg := strings.ToLower(errorMessage)
		if strings.Contains(msg, "maintenance window") || strings.Contains(msg, "window closed") {
			return WindowClosed, firstLine(errorMessage)
		}
		return TimedOut, firstLine(errorMessage)
	case "agent_disconnected":
		return AgentDisconnected, firstLine(errorMessage)
	case Interrupted: // not a status: a failed run whose agent or host stopped during it
		return Interrupted, firstLine(errorMessage)
	case "cancelled":
		return Cancelled, firstLine(errorMessage)
	}
	return "", ""
}

func lastMatch(text string) (cause, line string) {
	line = lastLine(text, func(l string) bool {
		for _, r := range rules {
			for _, n := range r.needles {
				if strings.Contains(l, n) {
					cause = r.cause
					return true
				}
			}
		}
		return false
	})
	return cause, line
}

// lastLine returns the last line of text whose lower-case form, with single spaces, matches.
func lastLine(text string, matches func(string) bool) string {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if matches(strings.Join(strings.Fields(strings.ToLower(lines[i])), " ")) {
			return lines[i]
		}
	}
	return ""
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := evidenceLine(l); t != "" {
			return t
		}
	}
	return ""
}

func evidenceLine(line string) string {
	t := strings.TrimSpace(strings.TrimRight(line, "\r"))
	if r := []rune(t); len(r) > maxEvidenceRunes {
		t = string(r[:maxEvidenceRunes])
	}
	return t
}
