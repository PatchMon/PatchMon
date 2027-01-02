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

// MaxEvidenceRunes is where a line of evidence is cut, also in the middle of a word.
const MaxEvidenceRunes = 300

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
	{DiskFull, []string{
		"no space left on device", "you don't have enough free space", "disk quota exceeded",
		"more space on the ", "more space needed on the ", "insufficient space in download directory", "database or disk is full",
	}},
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
	notFoundHints = []string{
		"no match for argument: ", "unable to find a match: ", "no packages marked for ", "no package ",
		"unable to locate package ", "' has no installation candidate", "' was not found", "no provider of '", "' not found",
		" (no such package)", "target not found: ", "no packages available to ", "not found in the current inventory",
		"no available formula with the name ", "no cask with this name exists",
	}
	notFound = regexp.MustCompile(`unable to find a match: \S` +
		`|unable to locate package \S` +
		`|package '[^']+' has no installation candidate` +
		`|version '[^']+' for '[^']+' was not found` +
		`|no provider of '[^']+' found` +
		`|package '[^']+' not found` +
		`|\S \(no such package\)` +
		`|target not found: \S` +
		`|no packages available to (install|upgrade) matching '` +
		`|no available formula with the name "` +
		`|cask '[^']+' is unavailable: no cask with this name exists`)
	noneMarked = regexp.MustCompile(`no packages marked for (upgrade|update)`)

	// dnf, yum and the macOS agent print these also while other packages go ahead. They are the
	// cause only when the log says that nothing was left to do or that the preview was refused.
	notFoundWarning  = regexp.MustCompile(`no match for argument: \S|no package \S+ available|patchmon: skipped .+: not found in the current inventory`)
	nothingWentAhead = []string{
		"no packages marked for ", "unable to find a match: ", "failed to resolve the transaction", "error: nothing to do",
		"operation aborted.", "exiting on user command", "none of the requested packages can be patched",
	}

	othersWentAhead = []string{
		"running transaction", " newly installed, ", " going to be ", ") upgrading ", ") installing ",
		":: processing package changes", "will be affected (of ", "==> upgrading ", "softwareupdate --install",
		"patchmon: installed ", "patchmon: confirmed ", "patchmon: would-install ",
	}
	agentLimit = []string{"stopped by the agent: ", "time limit was reached"}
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
		if line := missingPackage(shellOutput, errorMessage); line != "" {
			return PackageNotFound, evidenceLine(line)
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

func lastMatch(text string) (string, string) {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		lower := strings.Join(strings.Fields(strings.ToLower(lines[i])), " ")
		for _, r := range rules {
			if containsAny(lower, r.needles) {
				return r.cause, lines[i]
			}
		}
	}
	return "", ""
}

func containsAny(text string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(text, n) {
			return true
		}
	}
	return false
}

// missingPackage returns the line that names the package that ended the run by not being found, or an empty string.
func missingPackage(shellOutput, errorMessage string) string {
	output, message := strings.ToLower(shellOutput), strings.ToLower(errorMessage)
	logged := func(needles []string) bool { return containsAny(output, needles) || containsAny(message, needles) }
	if !logged(notFoundHints) || logged(othersWentAhead) || logged(agentLimit) {
		return ""
	}
	warningCounts := logged(nothingWentAhead)
	unnamed := ""
	for _, text := range []string{shellOutput, errorMessage} {
		lines := strings.Split(text, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			lower := strings.ToLower(lines[i])
			switch {
			case !containsAny(lower, notFoundHints):
			case notFound.MatchString(lower), warningCounts && notFoundWarning.MatchString(lower):
				return lines[i]
			case unnamed == "" && noneMarked.MatchString(lower):
				unnamed = lines[i]
			}
		}
	}
	return unnamed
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
	if r := []rune(t); len(r) > MaxEvidenceRunes {
		t = string(r[:MaxEvidenceRunes])
	}
	return t
}
