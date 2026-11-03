package macos

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseMdlsFixture(t *testing.T) {
	v := ParseMdls(readFixture(t, "mdls_pages.txt"))
	if v["kMDItemAppStoreAdamID"] != "361309726" || v["kMDItemCFBundleIdentifier"] != "com.apple.Pages" || v["kMDItemVersion"] != "15.1.1" || v["kMDItemDisplayName"] != "Pages" {
		t.Fatalf("got %v", v)
	}
	if v := ParseMdls("kMDItemAppStoreAdamID = (null)\n"); v["kMDItemAppStoreAdamID"] != "" {
		t.Errorf("(null) should be empty, got %q", v["kMDItemAppStoreAdamID"])
	}
}

func TestAppPathsAndReceiptScan(t *testing.T) {
	got := appPathsFromMdfind("/Applications/Slack.app\nrelative.app\n/Applications/Xcode.app/Contents/Developer\n/Applications/A b.app\n")
	if !reflect.DeepEqual(got, []string{"/Applications/A b.app", "/Applications/Slack.app"}) {
		t.Fatalf("mdfind paths: %v", got)
	}
	dir := t.TempDir()
	for _, app := range []string{"Store.app/Contents/_MASReceipt", "Plain.app/Contents"} {
		if err := os.MkdirAll(filepath.Join(dir, app), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := receiptScan(dir); !reflect.DeepEqual(got, []string{filepath.Join(dir, "Store.app")}) {
		t.Fatalf("receipt scan: %v", got)
	}
}

func TestParseAppStoreLookupFixture(t *testing.T) {
	got, err := ParseAppStoreLookup([]byte(readFixture(t, "itunes_lookup.json")))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 5 || got[3].TrackID != 1451685025 || got[3].Kind != "mac-software" || got[0].Kind != "software" || got[4].MinimumOSVersion != "13.0" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseAppleLocale(t *testing.T) {
	cases := map[string]string{"en_GB": "gb", "en_US@rg=dezzzz": "de", "fr": "", "zh-Hans_CN": "cn", "": "", "en_1A": ""}
	for in, want := range cases {
		if got := ParseAppleLocale(in); got != want {
			t.Errorf("ParseAppleLocale(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCompareLooseVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"15.4", "15.1.1", 1}, {"1.0.16", "1.0.16", 0}, {"4.52.178", "4.52.180", -1},
		{"2.0", "2.0.0", 0}, {"10.0", "9.9", 1}, {"1.2b", "1.2a", 1}, {"", "1", -1},
	}
	for _, c := range cases {
		if got := CompareLooseVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareLooseVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestEvaluateAppStoreApp(t *testing.T) {
	app := AppStoreApp{Name: "Slack", BundleID: "com.tinyspeck.slackmacgap", Version: "4.50.0"}
	low := "App Store version check is low confidence for this app"
	cases := []struct {
		name string
		app  AppStoreApp
		r    *AppStoreLookupResult
		host string
		want AppStoreUpdate
	}{
		{"no result", app, nil, "26.6", AppStoreUpdate{}},
		{"up to date", app, &AppStoreLookupResult{BundleID: app.BundleID, Version: "4.50.0", Kind: "mac-software"}, "26.6", AppStoreUpdate{}},
		{"mac update", app, &AppStoreLookupResult{BundleID: app.BundleID, Version: "4.52.178", Kind: "mac-software", MinimumOSVersion: "13.0"}, "26.6", AppStoreUpdate{Available: "4.52.178", NeedsUpdate: true}},
		{"needs newer macOS", app, &AppStoreLookupResult{BundleID: app.BundleID, Version: "5.0", Kind: "mac-software", MinimumOSVersion: "27.0"}, "26.6.2", AppStoreUpdate{Available: "5.0", Note: "App Store update requires macOS 27.0"}},
		{"universal listing ignores iOS minimum", app, &AppStoreLookupResult{BundleID: app.BundleID, Version: "5.0", Kind: "software", MinimumOSVersion: "99.0"}, "26.6", AppStoreUpdate{Available: "5.0", NeedsUpdate: true}},
		{"bundle id differs", app, &AppStoreLookupResult{BundleID: "com.other", Version: "5.0", Kind: "mac-software"}, "26.6", AppStoreUpdate{Available: "5.0", Note: low}},
		{"bundle id missing", app, &AppStoreLookupResult{Version: "5.0", Kind: "software"}, "26.6", AppStoreUpdate{Available: "5.0", Note: low}},
		{"version not comparable", AppStoreApp{BundleID: "x", Version: "beta"}, &AppStoreLookupResult{BundleID: "x", Version: "2.0", Kind: "mac-software"}, "26.6", AppStoreUpdate{Available: "2.0", Note: low}},
	}
	for _, c := range cases {
		if got := EvaluateAppStoreApp(c.app, c.r, c.host); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}

func TestEvaluateIWorkFromRealLookup(t *testing.T) {
	results, err := ParseAppStoreLookup([]byte(readFixture(t, "itunes_lookup.json")))
	if err != nil {
		t.Fatal(err)
	}
	byID := map[int64]AppStoreLookupResult{}
	for _, r := range results {
		byID[r.TrackID] = r
	}
	installed := []struct {
		id  int64
		app AppStoreApp
	}{
		{361285480, AppStoreApp{Name: "Keynote", BundleID: "com.apple.Keynote", Version: "15.1.1"}},
		{361304891, AppStoreApp{Name: "Numbers", BundleID: "com.apple.Numbers", Version: "15.1"}},
		{361309726, AppStoreApp{Name: "Pages", BundleID: "com.apple.Pages", Version: "15.1.1"}},
	}
	for _, in := range installed {
		r, ok := byID[in.id]
		if !ok || r.Kind != "software" {
			t.Fatalf("%s: fixture should hold a universal listing, got %+v", in.app.Name, r)
		}
		if got := EvaluateAppStoreApp(in.app, &r, "26.6.2"); !got.NeedsUpdate || got.Available != "15.4" || got.Note != "" {
			t.Errorf("%s: got %+v", in.app.Name, got)
		}
	}
	wg := byID[1451685025]
	if got := EvaluateAppStoreApp(AppStoreApp{BundleID: "com.wireguard.macos", Version: "1.0.16"}, &wg, "26.6.2"); got != (AppStoreUpdate{}) {
		t.Errorf("WireGuard is current: %+v", got)
	}
}

func TestLookupAppStoreVersionsCacheAndFallback(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "appstore_lookup.json")
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	var calls []string
	fetch := func(ids []string, cc string) ([]AppStoreLookupResult, error) {
		calls = append(calls, cc+":"+strings.Join(ids, ","))
		var out []AppStoreLookupResult
		for _, id := range ids {
			if id == "1" || (id == "2" && cc == "us") {
				n := int64(1)
				if id == "2" {
					n = 2
				}
				out = append(out, AppStoreLookupResult{TrackID: n, Version: "9", Kind: "mac-software"})
			}
		}
		return out, nil
	}

	got, err := LookupAppStoreVersions([]string{"1", "2", "3"}, []string{"de", "gb", "us"}, cache, now, fetch)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	if want := []string{"de:1,2,3", "gb:2,3", "us:2,3"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("storefront fallback calls %v, want %v", calls, want)
	}

	calls = nil
	if _, err := LookupAppStoreVersions([]string{"1", "3"}, []string{"de", "gb", "us"}, cache, now.Add(time.Hour), fetch); err != nil || len(calls) != 0 {
		t.Fatalf("fresh cache should be used, calls %v err %v", calls, err)
	}
	if _, _ = LookupAppStoreVersions([]string{"1"}, []string{"de"}, cache, now.Add(25*time.Hour), fetch); len(calls) != 1 {
		t.Fatalf("stale cache should refetch, calls %v", calls)
	}
	calls = nil
	if _, _ = LookupAppStoreVersions([]string{"1", "4"}, []string{"de"}, cache, now.Add(25*time.Hour), fetch); len(calls) != 1 {
		t.Fatalf("uncovered id should refetch, calls %v", calls)
	}

	failing := func([]string, string) ([]AppStoreLookupResult, error) { return nil, errors.New("offline") }
	if _, err := LookupAppStoreVersions([]string{"9"}, []string{"gb"}, filepath.Join(t.TempDir(), "c.json"), now, failing); err == nil {
		t.Error("expected error when every fetch fails")
	}
}

func TestConsoleUserArgs(t *testing.T) {
	cu := ConsoleUser{Name: "alice", UID: 501, Home: "/Users/alice"}
	got := consoleUserArgs(cu, "/opt/homebrew/bin/mas", "update", "803453959")
	want := []string{"asuser", "501", "/usr/bin/sudo", "-n", "-u", "alice", "--", "/usr/bin/env", "-i",
		"HOME=/Users/alice", "USER=alice", "LOGNAME=alice", "PATH=/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "NONINTERACTIVE=1",
		"/opt/homebrew/bin/mas", "update", "803453959"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestTrustedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("ownership checks are Unix-only")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "mas")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	me := uint32(os.Getuid())
	if err := trustedPath(bin, 99999, 99998); err == nil {
		t.Error("untrusted owners must be refused")
	}
	if err := os.Chmod(bin, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := trustedPath(bin, 0, me); err == nil || !strings.Contains(err.Error(), "writable") {
		t.Errorf("group-writable binary must be refused, got %v", err)
	}
	if err := os.Chown(bin, -1, adminGID); err == nil {
		if err := trustedPath(bin, 0, me); err != nil {
			t.Errorf("admin-group-writable binary should be trusted: %v", err)
		}
		if err := os.Chmod(bin, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := trustedPath(bin, 0, me); err == nil {
			t.Error("world-writable binary must be refused")
		}
	}
	if err := trustedPath("/usr/bin/true", 0); err != nil {
		t.Errorf("/usr/bin/true should be trusted: %v", err)
	}
}
