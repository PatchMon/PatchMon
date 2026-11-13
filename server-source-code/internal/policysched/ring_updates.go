package policysched

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Package set keys for updates the inventory only lists while they are missing: a Windows Update by its
// UpdateID, with its revision as the version, and a macOS system update by its softwareupdate label.
const (
	wuaKeyPrefix            = "wua:"
	softwareUpdateKeyPrefix = "softwareupdate:"
	wingetKeyPrefix         = "winget:"
	maxRingPackages         = 100
)

// CapabilityMacOSConfirmedUpdates is what a macOS agent announces when it posts the softwareupdate items it
// confirmed in InstallHistory.plist.
const CapabilityMacOSConfirmedUpdates = "macos-confirmed-updates"

var wuaInstalledStatuses = map[string]bool{"installed": true, "installed_pending_reboot": true, "already_installed": true}

// verifiedRunUpdates are the Windows Updates and macOS system updates a run installed, as package set keys.
// A softwareupdate item counts only when the run planned that label in that version, so an item for
// anything else the run did not set out to install is ignored.
func verifiedRunUpdates(ctx context.Context, q *db.Queries, runID string, planned map[string]string) (map[string]string, error) {
	out := map[string]string{}
	items, err := q.ListRunInstalledWUA(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if wuaInstalledStatuses[it.Status] && it.Revision > 0 {
			out[wuaKeyPrefix+strings.ToLower(it.Identifier)] = strconv.Itoa(int(it.Revision))
		}
	}
	confirmed, err := q.ListRunConfirmedSoftwareUpdates(ctx, runID)
	if err != nil {
		return nil, err
	}
	for _, it := range confirmed {
		key := softwareUpdateKeyPrefix + it.Identifier
		if planned[it.Identifier] == it.Version || planned[key] == it.Version {
			out[key] = it.Version
		}
	}
	return out, nil
}

// hasMacOSUpdates reports whether any pending row is a macOS system update.
func hasMacOSUpdates(pending []db.ListHostPendingPackagesRow) bool {
	for _, row := range pending {
		if row.MacosUpdate {
			return true
		}
	}
	return false
}

// majorOSUpgrade reports a macOS system update to a different major release than the host runs.
func majorOSUpgrade(p db.ListHostPendingPackagesRow, osVersion string) bool {
	if !p.MacosUpdate || !strings.HasPrefix(strings.ToLower(p.Name), "macos ") {
		return false
	}
	to, from := MajorRelease("macOS", p.AvailableVersion), MajorRelease("macOS", osVersion)
	return to != "" && from != "" && to != from
}

// ringPlan is what one ring host's run installs: names for the run, planned as package set keys for the
// check after the run, and versions to pin by name.
type ringPlan struct {
	names                                      []string
	planned, versions                          map[string]string
	held, notVerified, unverifiable, majorHeld []string
	firstRingFiltered                          bool
}

func (p *ringPlan) add(name, key, version string, pin bool) {
	p.names = append(p.names, name)
	p.planned[key] = version
	if pin {
		p.versions[name] = version
	}
}

func newRingPlan() *ringPlan {
	return &ringPlan{planned: map[string]string{}, versions: map[string]string{}}
}

// planFirstRing: ring 1 patches as the policy says, except macOS major upgrades the policy does not allow.
func planFirstRing(pending []db.ListHostPendingPackagesRow, security, allowMajor bool, osVersion string) *ringPlan {
	p := newRingPlan()
	for _, row := range pending {
		if security && !row.IsSecurityUpdate {
			continue
		}
		if !allowMajor && majorOSUpgrade(row, osVersion) {
			p.majorHeld = append(p.majorHeld, row.Name+" "+row.AvailableVersion)
			p.firstRingFiltered = true
			continue
		}
		p.names = append(p.names, row.Name)
		p.planned[row.Name] = row.AvailableVersion
	}
	return p
}

// planLaterRing keeps the updates the host is offered in exactly the version ring 1 verified: a Windows
// Update by UpdateID and revision, a macOS system update by label and version, a winget app by its id and
// version (its display name can carry the version), anything else by name and version. A superseded Windows Update has a new UpdateID, so it is never verified by the one it replaces.
func planLaterRing(pending []db.ListHostPendingPackagesRow, verified map[string]string, security, allowMajor, confirmsUpdates bool, pm *string, osVersion string) *ringPlan {
	p := newRingPlan()
	for _, row := range pending {
		if security && !row.IsSecurityUpdate {
			continue
		}
		switch {
		case row.Unverifiable:
			p.unverifiable = append(p.unverifiable, row.Name)
		case row.WuaGuid != "":
			key := wuaKeyPrefix + row.WuaGuid
			v, ok := verified[key]
			rev := strconv.Itoa(int(row.WuaRevision))
			switch {
			case row.WuaRevision <= 0:
				p.unverifiable = append(p.unverifiable, row.Name)
			case !ok:
				p.notVerified = append(p.notVerified, row.Name+" (not installed in ring 1)")
			case v != rev:
				p.held = append(p.held, fmt.Sprintf("%s revision %s (verified revision %s)", row.Name, rev, v))
			default:
				p.add(row.Name, key, v, false)
			}
		case row.MacosUpdate:
			key := softwareUpdateKeyPrefix + row.Name
			v, ok := verified[key]
			switch {
			case !allowMajor && majorOSUpgrade(row, osVersion):
				p.majorHeld = append(p.majorHeld, row.Name+" "+row.AvailableVersion)
			case !confirmsUpdates:
				p.notVerified = append(p.notVerified, row.Name+" "+row.AvailableVersion+" (the agent did not report it can confirm system updates (older agent))")
			case !ok:
				p.notVerified = append(p.notVerified, row.Name+" "+row.AvailableVersion)
			case v != row.AvailableVersion:
				p.held = append(p.held, fmt.Sprintf("%s %s (verified %s)", row.Name, row.AvailableVersion, v))
			default:
				p.add(row.Name, key, v, false)
			}
		default:
			key := packageKey(row.Name, row.WingetID)
			v, ok := verified[key]
			switch {
			case store.PinsVersions(pm) && !store.ValidPinnedVersion(pm, row.AvailableVersion):
				p.notVerified = append(p.notVerified, row.Name+" "+row.AvailableVersion+" (not a version PatchMon can pin)")
			case !ok:
				p.notVerified = append(p.notVerified, row.Name+" "+row.AvailableVersion)
			case row.AvailableVersion == v:
				p.add(row.Name, key, v, true)
			default:
				p.held = append(p.held, fmt.Sprintf("%s %s (verified %s)", row.Name, row.AvailableVersion, v))
			}
		}
	}
	return p
}

// capNames keeps the first maxRingPackages names in order and drops the rest from the plan, so the check
// after the run looks only at what was sent; it returns how many were dropped.
func (p *ringPlan) capNames(keyOf map[string]string) int {
	sort.Strings(p.names)
	if len(p.names) <= maxRingPackages {
		return 0
	}
	for _, n := range p.names[maxRingPackages:] {
		delete(p.planned, keyOf[n])
		delete(p.versions, n)
	}
	dropped := len(p.names) - maxRingPackages
	p.names = p.names[:maxRingPackages]
	return dropped
}

// planKeys maps each planned name to its package set key.
func planKeys(pending []db.ListHostPendingPackagesRow) map[string]string {
	out := make(map[string]string, len(pending))
	for _, row := range pending {
		switch {
		case row.WuaGuid != "":
			out[row.Name] = wuaKeyPrefix + row.WuaGuid
		case row.MacosUpdate:
			out[row.Name] = softwareUpdateKeyPrefix + row.Name
		default:
			out[row.Name] = packageKey(row.Name, row.WingetID)
		}
	}
	return out
}

// verifyRunUpdates compares a later ring's Windows Updates and macOS system updates with what its run
// reported installing, and returns what differs.
func verifyRunUpdates(ctx context.Context, q *db.Queries, runID string, planned map[string]string) ([]string, error) {
	var want []string
	for k := range planned {
		if strings.HasPrefix(k, wuaKeyPrefix) || strings.HasPrefix(k, softwareUpdateKeyPrefix) {
			want = append(want, k)
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	got, err := verifiedRunUpdates(ctx, q, runID, planned)
	if err != nil {
		return nil, err
	}
	sort.Strings(want)
	var bad []string
	for _, k := range want {
		switch v, ok := got[k]; {
		case !ok && strings.HasPrefix(k, wuaKeyPrefix):
			bad = append(bad, fmt.Sprintf("Windows Update %s revision %s was not reported installed", strings.TrimPrefix(k, wuaKeyPrefix), planned[k]))
		case !ok:
			bad = append(bad, fmt.Sprintf("%s %s was not confirmed in the install history", strings.TrimPrefix(k, softwareUpdateKeyPrefix), planned[k]))
		case v != planned[k]:
			bad = append(bad, fmt.Sprintf("%s installed as %s instead of the verified %s", strings.TrimPrefix(strings.TrimPrefix(k, wuaKeyPrefix), softwareUpdateKeyPrefix), v, planned[k]))
		}
	}
	return bad, nil
}

// packageKey is a package's key in the package set: its winget id when it has one, else its name.
func packageKey(name, wingetID string) string {
	if wingetID != "" {
		return wingetKeyPrefix + wingetID
	}
	return name
}
