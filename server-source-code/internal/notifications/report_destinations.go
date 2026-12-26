package notifications

import "strings"

// MaxReportDestinations is how many destinations one scheduled report is sent to.
const MaxReportDestinations = 20

// UniqueDestinationIDs returns ids in their order, each once and without blanks.
func UniqueDestinationIDs(ids []string) []string {
	out := make([]string, 0, min(len(ids), MaxReportDestinations))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
