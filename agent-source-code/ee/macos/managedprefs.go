package macos

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"strings"
)

// ManagedPrefsPath is where MDM delivers the net.patchmon.agent preferences.
const ManagedPrefsPath = "/Library/Managed Preferences/net.patchmon.agent.plist"

// EnrolmentLockedMessage is shown wherever the MDM enrolment lock refuses an action.
const EnrolmentLockedMessage = "Enrolment is locked by your organisation's device management profile. Remove the PatchMon profile via MDM to change it."

// ErrEnrolmentLocked is returned when the MDM enrolment lock refuses an action.
var ErrEnrolmentLocked error = enrolmentLockedError{}

type enrolmentLockedError struct{}

func (enrolmentLockedError) Error() string { return EnrolmentLockedMessage }

// ManagedPrefs is the enrolment configuration an MDM profile supplies.
type ManagedPrefs struct {
	ServerURL        string
	AutoEnrollKey    string
	AutoEnrollSecret string
	SkipSSLVerify    bool
	EnrolmentLocked  bool
}

// EnrolmentPolicy is the MDM enrolment lock and the server it pins the Mac to.
type EnrolmentPolicy struct {
	Locked    bool
	ServerURL string
}

// Complete reports whether the prefs carry everything auto-enrolment needs.
func (p ManagedPrefs) Complete() bool {
	return p.ServerURL != "" && p.AutoEnrollKey != "" && p.AutoEnrollSecret != ""
}

func plistBool(v any) bool {
	switch b := v.(type) {
	case bool:
		return b
	case string:
		return strings.EqualFold(b, "true") || b == "1" || strings.EqualFold(b, "yes")
	case int64:
		return b != 0
	}
	return false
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
	return ManagedPrefs{
		ServerURL:        strings.TrimRight(str("ServerURL"), "/"),
		AutoEnrollKey:    str("AutoEnrollKey"),
		AutoEnrollSecret: str("AutoEnrollSecret"),
		SkipSSLVerify:    plistBool(m["SkipSSLVerify"]),
		EnrolmentLocked:  plistBool(m["EnrolmentLocked"]),
	}, nil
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

// LoadEnrolmentPolicy reads the lock from the system managed preferences only,
// and errors rather than trust a file that is not root-owned and protected.
func LoadEnrolmentPolicy() (EnrolmentPolicy, error) {
	if runtime.GOOS != "darwin" {
		return EnrolmentPolicy{}, nil
	}
	return loadEnrolmentPolicy(ManagedPrefsPath, fileUID, convertPlistToXML)
}

// EnrolmentLocked reports whether an MDM profile has locked enrolment.
func EnrolmentLocked() (bool, error) {
	p, err := LoadEnrolmentPolicy()
	return p.Locked, err
}

func loadEnrolmentPolicy(path string, ownerUID func(os.FileInfo) (uint32, bool), toXML func([]byte) ([]byte, error)) (EnrolmentPolicy, error) {
	v, err := loadTrustedPrefs(path, ownerUID, toXML)
	if errors.Is(err, fs.ErrNotExist) {
		return EnrolmentPolicy{}, nil
	}
	if err != nil {
		return EnrolmentPolicy{}, err
	}
	p, err := ParseManagedPrefs(v)
	if err != nil {
		return EnrolmentPolicy{}, err
	}
	return EnrolmentPolicy{Locked: p.EnrolmentLocked, ServerURL: p.ServerURL}, nil
}

// LoadMacToolsPolicy reads InstallMacTools from the trusted managed
// preferences. set is false when no profile sets the key.
func LoadMacToolsPolicy() (enabled, set bool, err error) {
	if runtime.GOOS != "darwin" {
		return false, false, nil
	}
	return loadMacToolsPolicy(ManagedPrefsPath, fileUID, convertPlistToXML)
}

func loadMacToolsPolicy(path string, ownerUID func(os.FileInfo) (uint32, bool), toXML func([]byte) ([]byte, error)) (enabled, set bool, err error) {
	v, err := loadTrustedPrefs(path, ownerUID, toXML)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false, false, errors.New("managed preferences are not a dictionary")
	}
	raw, set := m["InstallMacTools"]
	return set && plistBool(raw), set, nil
}

func loadTrustedPrefs(path string, ownerUID func(os.FileInfo) (uint32, bool), toXML func([]byte) ([]byte, error)) (any, error) {
	data, err := readRootOwnedFile(path, ownerUID)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		if data, err = toXML(data); err != nil {
			return nil, fmt.Errorf("plutil %s: %w", path, err)
		}
	}
	return ParsePlistXML(data)
}

func readRootOwnedFile(path string, ownerUID func(os.FileInfo) (uint32, bool)) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, info) {
		return nil, fmt.Errorf("%s changed while it was being read", path)
	}
	if uid, ok := ownerUID(info); !ok || uid != 0 {
		return nil, fmt.Errorf("%s is not owned by root", path)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return nil, fmt.Errorf("%s is writable by group or others", path)
	}
	return io.ReadAll(io.LimitReader(f, 1<<20))
}

func convertPlistToXML(data []byte) ([]byte, error) {
	cmd, cancel := boundedCommand(quickTimeout, PlutilPath, "-convert", "xml1", "-o", "-", "-")
	defer cancel()
	cmd.Stdin = bytes.NewReader(data)
	return cappedOutput(cmd)
}
