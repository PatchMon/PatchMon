// Package vulngate is the narrow view of host policies that the CVE module depends on.
package vulngate

import "context"

// VulnScanGate reports whether CVE scanning is enabled for hosts in the request's context.
// On error it returns false (or a nil map), never true.
type VulnScanGate interface {
	VulnScanningEnabled(ctx context.Context, hostID string) (bool, error)
	// VulnScanningEnabledFor resolves every host in one query; unknown host IDs map to false.
	VulnScanningEnabledFor(ctx context.Context, hostIDs []string) (map[string]bool, error)
}
