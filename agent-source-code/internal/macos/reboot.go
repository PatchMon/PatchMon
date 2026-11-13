package macos

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const installHistoryPath = "/Library/Receipts/InstallHistory.plist"

// InstallRecord is one entry of /Library/Receipts/InstallHistory.plist.
type InstallRecord struct {
	Date        time.Time
	DisplayName string
	Version     string
	ProcessName string
}

// ParseInstallHistory reads the decoded InstallHistory.plist array. It is used
// instead of `softwareupdate --history`, whose dates follow the user's locale.
func ParseInstallHistory(v any) []InstallRecord {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []InstallRecord
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		r := InstallRecord{}
		r.Date, _ = m["date"].(time.Time)
		r.DisplayName, _ = m["displayName"].(string)
		r.Version, _ = m["displayVersion"].(string)
		r.ProcessName, _ = m["processName"].(string)
		if r.Date.IsZero() || r.DisplayName == "" {
			continue
		}
		out = append(out, r)
	}
	return out
}

// ReadInstallHistory loads the system install history.
func ReadInstallHistory() ([]InstallRecord, error) {
	v, err := ReadPlist(installHistoryPath)
	if err != nil {
		return nil, err
	}
	return ParseInstallHistory(v), nil
}

// InstalledSince reports whether the history has an install of the softwareupdate item, in exactly this
// version at or after since. The record's name must be the item's title, or the label must be that name
// plus "-" and the version; an OS release is recorded as "macOS <version>", without the title's codename.
func InstalledSince(history []InstallRecord, title, label, version string, since time.Time) bool {
	if version == "" {
		return false
	}
	title = strings.TrimSpace(title)
	for _, r := range history {
		if r.Version != version || r.Date.Before(since) {
			continue
		}
		name := strings.TrimSpace(r.DisplayName)
		switch {
		case name == "":
		case strings.EqualFold(name, title), label == name+"-"+version:
			return true
		case strings.HasPrefix(strings.ToLower(title), "macos ") && strings.EqualFold(name, "macOS "+version):
			return true
		}
	}
	return false
}

// needsRestartRecord picks out OS releases; softwareupdated also installs
// XProtect, MRT and Gatekeeper data every few days, which never need a restart.
func needsRestartRecord(r InstallRecord) bool {
	if r.ProcessName != "softwareupdated" {
		return false
	}
	name := strings.ToLower(r.DisplayName)
	return strings.HasPrefix(name, "macos ") ||
		strings.Contains(name, "security response") ||
		strings.Contains(name, "background security")
}

const updatesDir = "/Library/Updates"

// StagedUpdate is a downloaded Apple update that finishes on the next restart.
type StagedUpdate struct {
	Product string
	Name    string
}

var (
	distRestartRe = regexp.MustCompile(`onConclusion="Require(?:Restart|Shutdown)"`)
	distTitleRe   = regexp.MustCompile(`<title>([^<]+)</title>`)
	distPkgRefRe  = regexp.MustCompile(`<pkg-ref id="([^"]+)"`)
)

// ParseUpdatesIndex returns the product directories listed in
// /Library/Updates/index.plist.
func ParseUpdatesIndex(v any) []string {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	paths, _ := m["ProductPaths"].(map[string]any)
	var out []string
	for _, p := range paths {
		s, ok := p.(string)
		if !ok || s == "" || strings.Contains(s, "/") || strings.Contains(s, "..") {
			continue
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// ParseDistRestart reports whether a product .dist needs a restart, and a name for it.
func ParseDistRestart(dist string) (bool, string) {
	if !distRestartRe.MatchString(dist) {
		return false, ""
	}
	if m := distTitleRe.FindStringSubmatch(dist); m != nil && !strings.HasPrefix(m[1], "SU_") {
		return true, strings.TrimSpace(m[1])
	}
	if m := distPkgRefRe.FindStringSubmatch(dist); m != nil {
		return true, m[1]
	}
	return true, ""
}

// ReadStagedRestartUpdates lists downloaded updates in /Library/Updates that
// complete on restart.
func ReadStagedRestartUpdates() ([]StagedUpdate, error) {
	v, err := ReadPlist(filepath.Join(updatesDir, "index.plist"))
	if err != nil {
		if _, statErr := os.Stat(filepath.Join(updatesDir, "index.plist")); errors.Is(statErr, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var staged []StagedUpdate
	for _, product := range ParseUpdatesIndex(v) {
		dists, _ := filepath.Glob(filepath.Join(updatesDir, product, "*.dist"))
		for _, dist := range dists {
			data, err := readCapped(dist, 1<<20)
			if err != nil {
				continue
			}
			if restart, name := ParseDistRestart(string(data)); restart {
				staged = append(staged, StagedUpdate{Product: product, Name: firstNonEmpty(name, product)})
				break
			}
		}
	}
	return staged, nil
}

func readCapped(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// RebootRequired decides whether the Mac needs a restart: an OS or security
// release installed after the current boot, or a downloaded update staged for
// restart. An update that is only available does not count.
func RebootRequired(staged []StagedUpdate, history []InstallRecord, boot time.Time) (bool, string) {
	if !boot.IsZero() {
		var newest *InstallRecord
		for i := range history {
			r := &history[i]
			if !needsRestartRecord(*r) || !r.Date.After(boot) {
				continue
			}
			if newest == nil || r.Date.After(newest.Date) {
				newest = r
			}
		}
		if newest != nil {
			name := newest.DisplayName
			if newest.Version != "" && !strings.Contains(name, newest.Version) {
				name += " " + newest.Version
			}
			return true, fmt.Sprintf("%s installed after last boot", name)
		}
	}
	if len(staged) > 0 {
		return true, fmt.Sprintf("Downloaded update awaiting restart: %s", staged[0].Name)
	}
	return false, ""
}
