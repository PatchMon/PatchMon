package vuln

// The fix states, as the API, MCP and exports name them.
const (
	FixAvailable         = "available"
	FixNotInRepositories = "not_in_repositories"
	FixNone              = "none"
	FixRestartRequired   = "restart_required"
	FixUnknown           = "unknown"
)

// FixState is the fix state of a stored status.
func FixState(status string) string {
	switch status {
	case statusFixable:
		return FixAvailable
	case statusRebootRequired:
		return FixRestartRequired
	case statusNotOffered:
		return FixNotInRepositories
	case statusNoFix, statusUnconfirmed:
		return FixNone
	}
	return FixUnknown
}
