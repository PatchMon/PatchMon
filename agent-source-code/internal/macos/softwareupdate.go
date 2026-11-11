package macos

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SoftwareUpdate is one item from `softwareupdate --list`.
type SoftwareUpdate struct {
	Label       string
	Title       string
	Version     string
	SizeKiB     int64
	Recommended bool
	Action      string
}

// RequiresRestart reports whether installing the item restarts the Mac.
func (u SoftwareUpdate) RequiresRestart() bool {
	return strings.EqualFold(u.Action, "restart") || strings.EqualFold(u.Action, "shut down")
}

// IsSecurity reports whether Apple labels the item as a security release.
func (u SoftwareUpdate) IsSecurity() bool {
	return strings.Contains(strings.ToLower(u.Title+" "+u.Label), "security")
}

var (
	suTitleRe       = regexp.MustCompile(`Title: (.*?)(?:, (?:Version|Size|Recommended|Action): |,?\s*$)`)
	suVersionRe     = regexp.MustCompile(`Version: ([^,\s]+)`)
	suSizeRe        = regexp.MustCompile(`Size: (\d+)\s*KiB`)
	suRecommendedRe = regexp.MustCompile(`Recommended: (YES|NO)`)
	suActionRe      = regexp.MustCompile(`Action: ([A-Za-z][A-Za-z ]*?),`)
)

// ParseSoftwareUpdateList parses the output of `softwareupdate --list`.
func ParseSoftwareUpdateList(output string) []SoftwareUpdate {
	var updates []SoftwareUpdate
	chunks := strings.Split(output, "* Label: ")
	for _, chunk := range chunks[1:] {
		lines := strings.Split(chunk, "\n")
		label := strings.TrimSpace(lines[0])
		if label == "" {
			continue
		}
		u := SoftwareUpdate{Label: label, Title: label}
		for _, line := range lines[1:] {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "Title: ") {
				continue
			}
			if m := suTitleRe.FindStringSubmatch(line); m != nil && strings.TrimSpace(m[1]) != "" {
				u.Title = strings.TrimSpace(m[1])
			}
			if m := suVersionRe.FindStringSubmatch(line); m != nil {
				u.Version = m[1]
			}
			if m := suSizeRe.FindStringSubmatch(line); m != nil {
				u.SizeKiB, _ = strconv.ParseInt(m[1], 10, 64)
			}
			if m := suRecommendedRe.FindStringSubmatch(line); m != nil {
				u.Recommended = m[1] == "YES"
			}
			if m := suActionRe.FindStringSubmatch(line + ","); m != nil {
				u.Action = strings.ToLower(strings.TrimSpace(m[1]))
			}
			break
		}
		updates = append(updates, u)
	}
	return updates
}

const (
	softwareUpdatePrefs = "/Library/Preferences/com.apple.SoftwareUpdate.plist"
	fullScanMaxAge      = 24 * time.Hour
	listCacheTTL        = 10 * time.Minute
)

var (
	suMu       sync.Mutex
	suCached   []SoftwareUpdate
	suCachedEr error
	suCachedAt time.Time
)

// ListSoftwareUpdates returns pending Apple updates, reusing a full scan under a
// day old. Results and failures are cached briefly so a hung scan costs one timeout.
func ListSoftwareUpdates() ([]SoftwareUpdate, error) {
	suMu.Lock()
	defer suMu.Unlock()
	if !suCachedAt.IsZero() && time.Since(suCachedAt) < listCacheTTL {
		return suCached, suCachedEr
	}
	args := []string{"--list"}
	if !NeedsFullScan(LastFullScan(), time.Now()) {
		args = append(args, "--no-scan")
	}
	cmd, cancel := boundedCommand(scanTimeout, SoftwareUpdatePath, args...)
	defer cancel()
	cmd.Env = append(cmd.Env, "HOME=/var/root")
	out, err := cmd.CombinedOutput()
	suCachedAt = time.Now()
	if err != nil {
		suCached, suCachedEr = nil, err
		return nil, err
	}
	suCached, suCachedEr = ParseSoftwareUpdateList(string(out)), nil
	return suCached, nil
}

// InvalidateSoftwareUpdateCache forces the next ListSoftwareUpdates to rerun.
func InvalidateSoftwareUpdateCache() {
	suMu.Lock()
	suCachedAt = time.Time{}
	suMu.Unlock()
}

// LastFullScan returns the last successful full softwareupdate scan, or zero.
func LastFullScan() time.Time {
	v, err := ReadPlist(softwareUpdatePrefs)
	if err != nil {
		return time.Time{}
	}
	return lastFullScanFrom(v)
}

func lastFullScanFrom(v any) time.Time {
	m, ok := v.(map[string]any)
	if !ok {
		return time.Time{}
	}
	t, _ := m["LastFullSuccessfulDate"].(time.Time)
	return t
}

// NeedsFullScan reports whether the cached catalogue is missing or stale.
func NeedsFullScan(last, now time.Time) bool {
	return last.IsZero() || now.Sub(last) > fullScanMaxAge
}
