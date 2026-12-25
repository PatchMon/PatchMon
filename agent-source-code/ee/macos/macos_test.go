package macos

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../internal/macos/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParseSoftwareUpdateListFixture(t *testing.T) {
	got := ParseSoftwareUpdateList(readFixture(t, "softwareupdate_list.txt"))
	want := []SoftwareUpdate{
		{Label: "Safari27.0TahoeAuto-27.0", Title: "Safari", Version: "27.0", SizeKiB: 249465, Recommended: true},
		{Label: "Command Line Tools for Xcode 27.0-27.0", Title: "Command Line Tools for Xcode 27.0", Version: "27.0", SizeKiB: 519460, Recommended: true},
		{Label: "macOS Tahoe 26.7.1-25G241", Title: "macOS Tahoe 26.7.1", Version: "26.7.1", SizeKiB: 2960823, Recommended: true, Action: "restart"},
		{Label: "macOS 27.0.1-26A434", Title: "macOS 27.0.1", Version: "27.0.1", SizeKiB: 11713682, Recommended: true, Action: "restart"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if got[0].RequiresRestart() || !got[2].RequiresRestart() {
		t.Error("RequiresRestart wrong")
	}
}

func TestParseSoftwareUpdateListEdgeCases(t *testing.T) {
	out := "Software Update Tool\n\nFinding available software\nNo new software available.\n"
	if got := ParseSoftwareUpdateList(out); len(got) != 0 {
		t.Fatalf("expected none, got %+v", got)
	}

	out = "* Label: Foo, Bar Update-1.0\n\tTitle: Foo, Bar Update, Version: 1.0, Size: 10KiB, Recommended: NO, Action: shut down,\n" +
		"* Label: Bare\n\tTitle: Bare Item,\n" +
		"* Label: NoTitle\n"
	got := ParseSoftwareUpdateList(out)
	want := []SoftwareUpdate{
		{Label: "Foo, Bar Update-1.0", Title: "Foo, Bar Update", Version: "1.0", SizeKiB: 10, Action: "shut down"},
		{Label: "Bare", Title: "Bare Item"},
		{Label: "NoTitle", Title: "NoTitle"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if !got[0].RequiresRestart() {
		t.Error("shut down should require restart")
	}
}

func TestSoftwareUpdateIsSecurity(t *testing.T) {
	if !(SoftwareUpdate{Title: "Background Security Improvement 26.6.2 (a)"}).IsSecurity() {
		t.Error("expected security")
	}
	if (SoftwareUpdate{Title: "Safari"}).IsSecurity() {
		t.Error("Safari is not labelled security")
	}
}

func TestParseSwVersFixture(t *testing.T) {
	got := ParseSwVers(readFixture(t, "sw_vers.txt"))
	if got.ProductName != "macOS" || got.ProductVersion != "26.6.2" || got.BuildVersion != "25G83" {
		t.Fatalf("got %+v", got)
	}
}

func TestParseBootTimeFixture(t *testing.T) {
	got, err := ParseBootTime(readFixture(t, "kern_boottime.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Unix(1791984819, 0).UTC(); !got.Equal(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if _, err := ParseBootTime("kern.boottime: garbage"); err == nil {
		t.Error("expected error")
	}
}

func TestParseScutilDNSFixture(t *testing.T) {
	got := ParseScutilDNS(readFixture(t, "scutil_dns.txt"))
	if want := []string{"192.168.40.1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestParsePlistXMLTypes(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
	<key>s</key><string>a &amp; b</string>
	<key>t</key><true/>
	<key>f</key><false/>
	<key>i</key><integer>42</integer>
	<key>r</key><real>1.5</real>
	<key>d</key><date>2026-10-14T20:37:56Z</date>
	<key>b</key><data>aGk=</data>
	<key>a</key><array><string>x</string><integer>1</integer></array>
	<key>e</key><string></string>
</dict></plist>`
	v, err := ParsePlistXML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"s": "a & b", "t": true, "f": false, "i": int64(42), "r": 1.5,
		"d": time.Date(2026, 10, 14, 20, 37, 56, 0, time.UTC),
		"b": []byte("hi"), "a": []any{"x", int64(1)}, "e": "",
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("got %#v\nwant %#v", v, want)
	}
	if lastFullScanFrom(map[string]any{"LastFullSuccessfulDate": want["d"]}) != want["d"] {
		t.Error("lastFullScanFrom")
	}
}

func TestNeedsFullScan(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		last time.Time
		want bool
	}{
		{time.Time{}, true},
		{now.Add(-25 * time.Hour), true},
		{now.Add(-2 * time.Hour), false},
	}
	for _, c := range cases {
		if got := NeedsFullScan(c.last, now); got != c.want {
			t.Errorf("NeedsFullScan(%v) = %v", c.last, got)
		}
	}
}

func installHistoryFixture(t *testing.T) []InstallRecord {
	t.Helper()
	v, err := ParsePlistXML([]byte(readFixture(t, "install_history.plist")))
	if err != nil {
		t.Fatal(err)
	}
	h := ParseInstallHistory(v)
	if len(h) == 0 {
		t.Fatal("no install history records parsed")
	}
	return h
}

func TestRebootRequired(t *testing.T) {
	history := installHistoryFixture(t)
	osInstall := time.Date(2026, 8, 30, 11, 50, 7, 0, time.UTC)
	staged := []StagedUpdate{{Product: "001-00001", Name: "macOS Tahoe 26.7.1"}}

	cases := []struct {
		name   string
		staged []StagedUpdate
		boot   time.Time
		want   bool
		reason string
	}{
		{"OS installed after boot", nil, osInstall.Add(-time.Hour), true, "macOS 26.6.2 installed after last boot"},
		{"only background data after boot", nil, osInstall.Add(time.Minute), false, ""},
		{"staged update awaiting restart", staged, osInstall.Add(time.Minute), true, "awaiting restart: macOS Tahoe 26.7.1"},
		{"install history wins over staged", staged, osInstall.Add(-time.Hour), true, "installed after last boot"},
		{"unknown boot time, nothing staged", nil, time.Time{}, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, reason := RebootRequired(c.staged, history, c.boot)
			if got != c.want || !strings.Contains(reason, c.reason) {
				t.Fatalf("got (%v, %q), want (%v, contains %q)", got, reason, c.want, c.reason)
			}
		})
	}
}

func TestStagedUpdatesParsing(t *testing.T) {
	v, err := ParsePlistXML([]byte(readFixture(t, "updates_index.plist")))
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseUpdatesIndex(v); !reflect.DeepEqual(got, []string{"047-48781", "082-83364"}) {
		t.Fatalf("index: %v", got)
	}
	if got := ParseUpdatesIndex(map[string]any{"ProductPaths": map[string]any{"a": "../etc", "b": "x/y", "c": "ok"}}); !reflect.DeepEqual(got, []string{"ok"}) {
		t.Fatalf("unsafe paths not filtered: %v", got)
	}

	if restart, _ := ParseDistRestart(readFixture(t, "safari_staged.dist")); restart {
		t.Error("staged Safari does not need a restart")
	}
	dist := `<installer-gui-script><title>SU_TITLE</title><pkg-ref id="macOSUpd26.7.1" onConclusion="RequireRestart">x.pkg</pkg-ref></installer-gui-script>`
	if restart, name := ParseDistRestart(dist); !restart || name != "macOSUpd26.7.1" {
		t.Errorf("got (%v, %q)", restart, name)
	}
	dist = `<title>Security Update 2026-001</title><pkg-ref id="x" onConclusion="RequireShutdown"/>`
	if restart, name := ParseDistRestart(dist); !restart || name != "Security Update 2026-001" {
		t.Errorf("got (%v, %q)", restart, name)
	}
}

func TestParseManagedPrefs(t *testing.T) {
	doc := `<plist version="1.0"><dict>
	<key>ServerURL</key><string> https://patchmon.example.com/ </string>
	<key>AutoEnrollKey</key><string>patchmon_ae_key</string>
	<key>AutoEnrollSecret</key><string>s3cret</string>
	<key>SkipSSLVerify</key><true/>
	<key>InstallMacTools</key><true/>
	<key>PayloadUUID</key><string>ignored</string>
	<key>Installed</key><date>2026-10-14T20:37:56Z</date>
</dict></plist>`
	v, err := ParsePlistXML([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseManagedPrefs(v)
	if err != nil {
		t.Fatal(err)
	}
	want := ManagedPrefs{ServerURL: "https://patchmon.example.com", AutoEnrollKey: "patchmon_ae_key", AutoEnrollSecret: "s3cret", SkipSSLVerify: true}
	if got != want || !got.Complete() {
		t.Fatalf("got %+v", got)
	}

	got, _ = ParseManagedPrefs(map[string]any{"ServerURL": "https://x", "SkipSSLVerify": "YES"})
	if got.Complete() || !got.SkipSSLVerify {
		t.Fatalf("incomplete prefs: %+v", got)
	}
	if _, err := ParseManagedPrefs([]any{}); err == nil {
		t.Error("expected error for non-dict")
	}
}

func TestInstalledSinceMatchesTheHistoryEntryOfTheItem(t *testing.T) {
	history := installHistoryFixture(t)
	before := time.Date(2026, 7, 24, 14, 0, 0, 0, time.UTC)
	after := time.Date(2026, 7, 24, 15, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		title, label, version string
		since                 time.Time
		want                  bool
	}{
		{"Command Line Tools for Xcode 26.6", "Command Line Tools for Xcode 26.6-26.6", "26.6", before, true},
		{"", "Command Line Tools for Xcode 26.6-26.6", "26.6", before, true},
		{"Command Line Tools for Xcode 26.6", "Command Line Tools for Xcode 26.6-26.6", "26.6", after, false},
		{"Command Line Tools for Xcode 26.6", "Command Line Tools for Xcode 26.6-26.6", "26.7", before, false},
		{"macOS Tahoe 26.5.1", "macOS Tahoe 26.5.1-25F80", "26.5.1", time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC), true},
		{"macOS Tahoe 26.7.1", "macOS Tahoe 26.7.1-25G241", "26.7.1", time.Date(2026, 7, 18, 0, 0, 0, 0, time.UTC), false},
		{"Safari", "Safari19.0-19.0", "19.0", before, false},
		{"", "XProtectPlistConfigData-5351", "5351", before, true},
		{"", "XProtectPlistConfigData2-5351", "5351", before, false},
		{"", "MRTConfigData Extra-1.93", "1.93", before, false},
	} {
		if got := InstalledSince(history, c.title, c.label, c.version, c.since); got != c.want {
			t.Errorf("InstalledSince(%q, %q, %q, %s) = %v, want %v", c.title, c.label, c.version, c.since, got, c.want)
		}
	}
}
