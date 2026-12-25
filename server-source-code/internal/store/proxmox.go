package store

import (
	"regexp"
	"strconv"
	"strings"
)

// Debian release minus product release, unchanged since Proxmox VE 6, Mail Gateway 6 and Backup Server 1.
var proxmoxDebianOffset = map[string]int{
	"proxmox ve":            4,
	"proxmox mail gateway":  4,
	"proxmox backup server": 9,
}

// ProxmoxDebianRelease returns the Debian major release a Proxmox host is built on, or false for any other host.
func ProxmoxDebianRelease(osType, osVersion string) (int, bool) {
	offset, ok := proxmoxDebianOffset[strings.ToLower(strings.TrimSpace(osType))]
	if !ok {
		return 0, false
	}
	major, _, _ := strings.Cut(strings.TrimSpace(osVersion), ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0, false
	}
	return n + offset, true
}

// aptRemovalsMarker must match the agent's.
const aptRemovalsMarker = "[patchmon] Packages to be removed: "

// aptCleanupMarker must match the agent's. An agent that writes it reports clean-up removals with
// aptRemovalsMarker once they are done, so apt's own list after it is only a plan.
const aptCleanupMarker = "[patchmon] Clean-up plans to remove: "

// The output comes from the host and is parsed on every view of the run, so both limits bound the work.
const (
	maxRemovedPackages  = 500
	maxRemovalsExamined = 5000
)

var removedPackageName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+:\-]{0,255}$`)

// PackagesRemoved lists the packages an apt run's output says it removes, and whether the list was cut
// short. It reads the agent's own line, and apt's wording from agents that do not write it.
func PackagesRemoved(output string) ([]string, bool) {
	var names []string
	seen := map[string]bool{}
	examined := 0
	add := func(name string) bool {
		if examined++; examined > maxRemovalsExamined {
			return false
		}
		name = strings.TrimSuffix(strings.TrimSpace(name), "*")
		if seen[name] || !removedPackageName.MatchString(name) {
			return true
		}
		if len(names) == maxRemovedPackages {
			return false
		}
		seen[name] = true
		names = append(names, name)
		return true
	}
	inBlock, cleanup := false, false
	for line := range strings.Lines(output) {
		line = strings.TrimRight(line, "\r\n")
		if inBlock && strings.HasPrefix(line, "  ") {
			for n := range strings.FieldsSeq(line) {
				if !add(n) {
					return names, true
				}
			}
			continue
		}
		if strings.HasPrefix(line, aptCleanupMarker) {
			cleanup = true
		}
		inBlock = !cleanup && line == "The following packages will be REMOVED:"
		if list, ok := strings.CutPrefix(line, aptRemovalsMarker); ok {
			for n := range strings.SplitSeq(list, ", ") {
				if !add(n) {
					return names, true
				}
			}
			continue
		}
		if !strings.HasPrefix(line, "Remv ") && !strings.HasPrefix(line, "Purg ") {
			continue
		}
		if name, rest, ok := strings.Cut(line[len("Remv "):], " "); ok && strings.HasPrefix(rest, "[") && !add(name) {
			return names, true
		}
	}
	return names, false
}
