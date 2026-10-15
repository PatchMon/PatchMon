package macos

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writePrefs(t *testing.T, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "net.patchmon.agent.plist")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadEnrolmentPolicy(t *testing.T) {
	root := func(os.FileInfo) (uint32, bool) { return 0, true }
	noXML := func([]byte) ([]byte, error) { return nil, errors.New("unexpected conversion") }
	locked := `<plist version="1.0"><dict>
	<key>ServerURL</key><string>https://pm.example.com/</string>
	<key>EnrolmentLocked</key><true/>
</dict></plist>`

	got, err := loadEnrolmentPolicy(writePrefs(t, locked, 0o644), root, noXML)
	if err != nil || !got.Locked || got.ServerURL != "https://pm.example.com" {
		t.Fatalf("locked: %+v, %v", got, err)
	}

	for name, body := range map[string]string{
		"false":   `<plist version="1.0"><dict><key>EnrolmentLocked</key><false/></dict></plist>`,
		"missing": `<plist version="1.0"><dict><key>ServerURL</key><string>https://pm.example.com</string></dict></plist>`,
	} {
		got, err := loadEnrolmentPolicy(writePrefs(t, body, 0o644), root, noXML)
		if err != nil || got.Locked {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}

	got, err = loadEnrolmentPolicy(filepath.Join(t.TempDir(), "absent.plist"), root, noXML)
	if err != nil || got.Locked {
		t.Fatalf("absent file: %+v, %v", got, err)
	}

	binary := writePrefs(t, "bplist00\x00", 0o644)
	got, err = loadEnrolmentPolicy(binary, root, func(data []byte) ([]byte, error) {
		if !strings.HasPrefix(string(data), "bplist00") {
			t.Errorf("conversion got %q", data)
		}
		return []byte(locked), nil
	})
	if err != nil || !got.Locked {
		t.Fatalf("binary plist: %+v, %v", got, err)
	}

	notRoot := func(os.FileInfo) (uint32, bool) { return 501, true }
	if _, err := loadEnrolmentPolicy(writePrefs(t, locked, 0o644), notRoot, noXML); err == nil || !strings.Contains(err.Error(), "not owned by root") {
		t.Errorf("non-root owner must be refused, got %v", err)
	}
	unknownOwner := func(os.FileInfo) (uint32, bool) { return 0, false }
	if _, err := loadEnrolmentPolicy(writePrefs(t, locked, 0o644), unknownOwner, noXML); err == nil {
		t.Error("unknown owner must be refused")
	}

	if runtime.GOOS == "windows" {
		return
	}
	for _, mode := range []os.FileMode{0o664, 0o646} {
		if _, err := loadEnrolmentPolicy(writePrefs(t, locked, mode), root, noXML); err == nil || !strings.Contains(err.Error(), "writable") {
			t.Errorf("mode %v must be refused, got %v", mode, err)
		}
	}
	target := writePrefs(t, locked, 0o644)
	link := filepath.Join(t.TempDir(), "net.patchmon.agent.plist")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := loadEnrolmentPolicy(link, root, noXML); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("symlink must be refused, got %v", err)
	}
}

func TestParseManagedPrefsEnrolmentLocked(t *testing.T) {
	for v, want := range map[any]bool{true: true, false: false, "YES": true, "0": false, int64(1): true} {
		got, err := ParseManagedPrefs(map[string]any{"EnrolmentLocked": v})
		if err != nil || got.EnrolmentLocked != want {
			t.Errorf("EnrolmentLocked %v: got %+v, %v", v, got, err)
		}
	}
	if got, _ := ParseManagedPrefs(map[string]any{}); got.EnrolmentLocked {
		t.Error("missing key must not lock")
	}
}

func TestLoadEnrolmentPolicyOffMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("reads the real managed preferences on macOS")
	}
	if locked, err := EnrolmentLocked(); locked || err != nil {
		t.Fatalf("got %v, %v", locked, err)
	}
}

func TestLoadMacToolsPolicy(t *testing.T) {
	root := func(os.FileInfo) (uint32, bool) { return 0, true }
	notRoot := func(os.FileInfo) (uint32, bool) { return 501, true }
	noXML := func([]byte) ([]byte, error) { return nil, errors.New("unexpected conversion") }
	on := `<plist version="1.0"><dict><key>InstallMacTools</key><true/></dict></plist>`
	off := `<plist version="1.0"><dict><key>InstallMacTools</key><false/></dict></plist>`
	absent := `<plist version="1.0"><dict><key>ServerURL</key><string>https://pm.example.com</string></dict></plist>`

	if enabled, set, err := loadMacToolsPolicy(writePrefs(t, on, 0o644), root, noXML); err != nil || !set || !enabled {
		t.Errorf("true: %v %v %v", enabled, set, err)
	}
	if enabled, set, err := loadMacToolsPolicy(writePrefs(t, off, 0o644), root, noXML); err != nil || !set || enabled {
		t.Errorf("false must be authoritative: %v %v %v", enabled, set, err)
	}
	if _, set, err := loadMacToolsPolicy(writePrefs(t, absent, 0o644), root, noXML); err != nil || set {
		t.Errorf("absent key: %v %v", set, err)
	}
	if _, set, err := loadMacToolsPolicy(filepath.Join(t.TempDir(), "none.plist"), root, noXML); err != nil || set {
		t.Errorf("no profile: %v %v", set, err)
	}
	if _, set, err := loadMacToolsPolicy(writePrefs(t, on, 0o644), notRoot, noXML); err == nil || set {
		t.Errorf("a non-root-owned file must not be trusted: %v %v", set, err)
	}
	if _, _, err := loadMacToolsPolicy(writePrefs(t, on, 0o666), root, noXML); err == nil {
		t.Error("a writable file must not be trusted")
	}
}
