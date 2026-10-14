package macos

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// ManagedPrefsPath is where MDM delivers the net.patchmon.agent preferences.
const ManagedPrefsPath = "/Library/Managed Preferences/net.patchmon.agent.plist"

// ManagedPrefs is the enrolment configuration an MDM profile supplies.
type ManagedPrefs struct {
	ServerURL        string
	AutoEnrollKey    string
	AutoEnrollSecret string
	SkipSSLVerify    bool
}

// Complete reports whether the prefs carry everything auto-enrolment needs.
func (p ManagedPrefs) Complete() bool {
	return p.ServerURL != "" && p.AutoEnrollKey != "" && p.AutoEnrollSecret != ""
}

// ParseManagedPrefs reads the enrolment keys from a decoded plist dict.
func ParseManagedPrefs(v any) (ManagedPrefs, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return ManagedPrefs{}, errors.New("managed preferences are not a dictionary")
	}
	str := func(k string) string {
		s, _ := m[k].(string)
		return strings.TrimSpace(s)
	}
	p := ManagedPrefs{
		ServerURL:        strings.TrimRight(str("ServerURL"), "/"),
		AutoEnrollKey:    str("AutoEnrollKey"),
		AutoEnrollSecret: str("AutoEnrollSecret"),
	}
	switch b := m["SkipSSLVerify"].(type) {
	case bool:
		p.SkipSSLVerify = b
	case string:
		p.SkipSSLVerify = strings.EqualFold(b, "true") || b == "1" || strings.EqualFold(b, "yes")
	case int64:
		p.SkipSSLVerify = b != 0
	}
	return p, nil
}

// LoadManagedPrefs reads the managed preferences file. It returns fs.ErrNotExist
// when no profile is installed.
func LoadManagedPrefs() (ManagedPrefs, error) {
	if _, err := os.Stat(ManagedPrefsPath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return ManagedPrefs{}, fs.ErrNotExist
		}
		return ManagedPrefs{}, err
	}
	v, err := ReadPlist(ManagedPrefsPath)
	if err != nil {
		return ManagedPrefs{}, err
	}
	return ParseManagedPrefs(v)
}
