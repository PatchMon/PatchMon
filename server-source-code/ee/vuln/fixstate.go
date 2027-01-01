package vuln

// The fix states, as the API, MCP and exports name them.
const (
	FixAvailable         = "available"
	FixNotInRepositories = "not_in_repositories"
	FixNone              = "none"
	FixRestartRequired   = "restart_required"
	FixUnknown           = "unknown"
)

// FixState is the fix state of a stored status. A CVE that waits for the decision of a distribution is FixUnknown.
func FixState(status string) string {
	switch status {
	case statusFixable:
		return FixAvailable
	case statusRebootRequired:
		return FixRestartRequired
	case statusNotOffered:
		return FixNotInRepositories
	case statusNoFix:
		return FixNone
	}
	return FixUnknown
}

func fixStateSQL(status string) string {
	sql := "CASE " + status
	for _, s := range statusByRank[1:] {
		sql += " WHEN '" + s + "' THEN '" + FixState(s) + "'"
	}
	return sql + " ELSE '" + FixUnknown + "' END"
}

func confirmedSQL(status string) string { return status + " <> '" + statusUnconfirmed + "'" }

var fixStates = []string{FixAvailable, FixRestartRequired, FixNotInRepositories, FixNone, FixUnknown}

// canPatch is whether PatchMon itself can install the update of a row.
func canPatch(source, status string) bool {
	return status == statusFixable && (source == "package" || source == "kernel")
}

// fixNote explains a state that the words for it do not fit, or is nil.
func fixNote(source, status string, held bool) any {
	switch {
	case status != statusNotOffered:
	case held:
		return "Held on this host."
	case source == sourceAgentUpdate:
		return "Update the PatchMon agent."
	case source == "application" || source == "unmanaged" || source == "website":
		return "PatchMon can't install this update. Update the program itself."
	}
	return nil
}
