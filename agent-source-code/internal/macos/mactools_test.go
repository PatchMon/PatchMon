package macos

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHomebrewSignatureFixture(t *testing.T) {
	sig := ParsePkgutilSignature(readFixture(t, "homebrew_pkgutil.txt"))
	if !sig.AppleDistribution || !sig.Notarized || sig.TeamID != HomebrewPkgTeamID || !strings.HasPrefix(sig.Leaf, "Developer ID Installer: ") {
		t.Fatalf("parsed %+v", sig)
	}
	if err := CheckHomebrewSignature(sig); err != nil {
		t.Fatalf("real Homebrew signature rejected: %v", err)
	}
	if err := CheckSpctlInstall(readFixture(t, "homebrew_spctl.txt")); err != nil {
		t.Fatalf("real spctl output rejected: %v", err)
	}
}

func TestHomebrewSignatureRejections(t *testing.T) {
	good := ParsePkgutilSignature(readFixture(t, "homebrew_pkgutil.txt"))
	cases := map[string]PkgSignature{
		"other team":      {AppleDistribution: true, Notarized: true, Leaf: "Developer ID Installer: Evil Ltd (ABCDE12345)", TeamID: "ABCDE12345"},
		"not notarised":   {AppleDistribution: true, Leaf: good.Leaf, TeamID: good.TeamID},
		"not Apple chain": {Notarized: true, Leaf: good.Leaf, TeamID: good.TeamID},
		"app certificate": {AppleDistribution: true, Notarized: true, Leaf: "Developer ID Application: Patrick Linnane (927JGANW46)", TeamID: HomebrewPkgTeamID},
		"unsigned":        ParsePkgutilSignature("Package \"x.pkg\":\n   Status: no signature\n"),
	}
	for name, sig := range cases {
		if err := CheckHomebrewSignature(sig); err == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
	for name, out := range map[string]string{
		"rejected":     "x.pkg: rejected\nsource=Unnotarized Developer ID\norigin=Developer ID Installer: Patrick Linnane (927JGANW46)\n",
		"other origin": "x.pkg: accepted\nsource=Notarized Developer ID\norigin=Developer ID Installer: Evil Ltd (ABCDE12345)\n",
		"empty":        "",
	} {
		if err := CheckSpctlInstall(out); err == nil {
			t.Errorf("spctl %s: should be rejected", name)
		}
	}
}

func TestParseHomebrewRelease(t *testing.T) {
	asset, err := ParseHomebrewRelease([]byte(readFixture(t, "homebrew_release.json")))
	if err != nil || asset.Name != "Homebrew.pkg" || asset.Tag != "7.0.9" || asset.Size != 149711309 || !strings.HasPrefix(asset.URL, homebrewAssetURL) {
		t.Fatalf("got %+v, %v", asset, err)
	}
	for name, doc := range map[string]string{
		"foreign host": `{"assets":[{"name":"Homebrew.pkg","size":10,"browser_download_url":"https://evil.example.com/Homebrew.pkg"}]}`,
		"oversized":    `{"assets":[{"name":"Homebrew-7.0.9.pkg","size":4294967296,"browser_download_url":"https://github.com/Homebrew/brew/releases/download/7.0.9/Homebrew-7.0.9.pkg"}]}`,
		"no pkg":       `{"assets":[{"name":"brew.tar.gz","size":10,"browser_download_url":"https://github.com/Homebrew/brew/releases/download/7.0.9/brew.tar.gz"}]}`,
		"bad json":     `{`,
	} {
		if _, err := ParseHomebrewRelease([]byte(doc)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

type fakeTools struct {
	notAdmin     bool
	masErrUsable error
	brew, mas    bool
	console      bool
	brewErr      error
	masErr       error
	brewInstalls int
	masInstalls  int
	now          time.Time
	statuses     []MacToolsStatus
	failurePath  string
}

func (f *fakeTools) installer() *MacToolsInstaller {
	return &MacToolsInstaller{
		BrewPresent: func() bool { return f.brew },
		MasPresent:  func() bool { return f.mas },
		ConsoleUser: func() (ConsoleUser, error) {
			if !f.console {
				return ConsoleUser{}, ErrNoConsoleUser
			}
			return ConsoleUser{Name: "alice", UID: 501, Home: "/Users/alice"}, nil
		},
		IsAdmin:   func(ConsoleUser) bool { return !f.notAdmin },
		MasUsable: func() error { return f.masErrUsable },
		InstallHomebrew: func(context.Context) error {
			f.brewInstalls++
			if f.brewErr == nil {
				f.brew = true
			}
			return f.brewErr
		},
		InstallMas: func(context.Context) error {
			f.masInstalls++
			if f.masErr == nil {
				f.mas = true
			}
			return f.masErr
		},
		Now:         func() time.Time { return f.now },
		FailurePath: f.failurePath,
		OnStatus:    func(s MacToolsStatus) { f.statuses = append(f.statuses, s) },
	}
}

func newFakeTools(t *testing.T) *fakeTools {
	return &fakeTools{console: true, now: time.Date(2026, 10, 15, 9, 0, 0, 0, time.UTC), failurePath: filepath.Join(t.TempDir(), "failure.json")}
}

func TestMacToolsInstallsBoth(t *testing.T) {
	f := newFakeTools(t)
	st := f.installer().Run(context.Background())
	if st.Homebrew != ToolInstalled || st.Mas != ToolInstalled || st.LastError != "" || f.brewInstalls != 1 || f.masInstalls != 1 {
		t.Fatalf("got %+v, installs %d/%d", st, f.brewInstalls, f.masInstalls)
	}
	if f.statuses[0].Homebrew != ToolInstalling {
		t.Errorf("installing state not reported first: %+v", f.statuses)
	}
	st = f.installer().Run(context.Background())
	if f.brewInstalls != 1 || f.masInstalls != 1 || st.Homebrew != ToolInstalled {
		t.Error("a second run must not reinstall")
	}
}

func TestMacToolsDefersWithoutConsoleUser(t *testing.T) {
	f := newFakeTools(t)
	f.console = false
	st := f.installer().Run(context.Background())
	if f.brewInstalls != 0 || f.masInstalls != 0 || st.Homebrew != ToolMissing || !strings.Contains(st.LastError, "log in") {
		t.Fatalf("got %+v", st)
	}
	if _, err := os.Stat(f.failurePath); err == nil {
		t.Error("deferral must not start the 24 h failure window")
	}
	f.console = true
	if st := f.installer().Run(context.Background()); st.Homebrew != ToolInstalled || f.brewInstalls != 1 {
		t.Errorf("should install once a user logs in: %+v", st)
	}
}

func TestMacToolsFailureWindow(t *testing.T) {
	f := newFakeTools(t)
	f.brewErr = errors.New("download failed")
	st := f.installer().Run(context.Background())
	if st.Homebrew != ToolFailed || st.LastError != "download failed" || f.masInstalls != 0 {
		t.Fatalf("got %+v", st)
	}
	f.now = f.now.Add(23 * time.Hour)
	if st := f.installer().Run(context.Background()); f.brewInstalls != 1 || st.Homebrew != ToolFailed || st.LastError != "download failed" {
		t.Fatalf("must not retry within 24 h: %+v installs %d", st, f.brewInstalls)
	}
	f.now = f.now.Add(2 * time.Hour)
	f.brewErr = nil
	if st := f.installer().Run(context.Background()); f.brewInstalls != 2 || st.Homebrew != ToolInstalled || st.Mas != ToolInstalled || st.LastError != "" {
		t.Fatalf("should retry after 24 h: %+v", st)
	}
	if _, err := os.Stat(f.failurePath); err == nil {
		t.Error("success must clear the failure record")
	}
}

func TestMacToolsMasOnly(t *testing.T) {
	f := newFakeTools(t)
	f.brew, f.console = true, false
	f.masErr = errors.New("brew install mas: exit 1")
	st := f.installer().Run(context.Background())
	if f.brewInstalls != 0 || f.masInstalls != 1 || st.Homebrew != ToolInstalled || st.Mas != ToolFailed {
		t.Fatalf("mas needs no console user: %+v", st)
	}
	if snap := f.installer().Snapshot(true); snap.Mas != ToolFailed || snap.LastError == "" {
		t.Errorf("snapshot should show the failure: %+v", snap)
	}
	if snap := f.installer().Snapshot(false); snap.Requested || snap.LastError != "" || snap.Mas != ToolMissing {
		t.Errorf("unrequested snapshot: %+v", snap)
	}
}

func TestMacToolsWaitsForAdmin(t *testing.T) {
	f := newFakeTools(t)
	f.notAdmin = true
	st := f.installer().Run(context.Background())
	if f.brewInstalls != 0 || st.Homebrew != ToolMissing || !strings.Contains(st.LastError, "administrator") {
		t.Fatalf("got %+v", st)
	}
	if _, err := os.Stat(f.failurePath); err == nil {
		t.Error("waiting for an admin is not a failure")
	}
}

func TestMacToolsInstallerDeferredMidway(t *testing.T) {
	f := newFakeTools(t)
	f.brewErr = fmt.Errorf("%w: the administrator logged out", ErrInstallDeferred)
	st := f.installer().Run(context.Background())
	if st.Homebrew != ToolMissing || !strings.Contains(st.LastError, "logged out") {
		t.Fatalf("got %+v", st)
	}
	if _, err := os.Stat(f.failurePath); err == nil {
		t.Error("a deferral must not start the failure window")
	}
}

func TestMacToolsRateLimitRetriesHourly(t *testing.T) {
	f := newFakeTools(t)
	f.brewErr = fmt.Errorf("fetch Homebrew release: %w (HTTP 403)", ErrRateLimited)
	if st := f.installer().Run(context.Background()); st.Homebrew != ToolMissing || !strings.Contains(st.LastError, "hour") {
		t.Fatalf("got %+v", st)
	}
	f.now = f.now.Add(30 * time.Minute)
	f.installer().Run(context.Background())
	if f.brewInstalls != 1 {
		t.Fatalf("must wait an hour, installs %d", f.brewInstalls)
	}
	f.now = f.now.Add(31 * time.Minute)
	f.brewErr = nil
	if st := f.installer().Run(context.Background()); f.brewInstalls != 2 || st.Homebrew != ToolInstalled {
		t.Fatalf("should retry after an hour: %+v", st)
	}
}

func TestMacToolsUnusableMas(t *testing.T) {
	f := newFakeTools(t)
	f.brew, f.mas = true, true
	f.masErrUsable = errors.New("mas at /usr/local/bin/mas is not trusted: /usr/local/bin is writable by a group other than admin")
	st := f.installer().Run(context.Background())
	if st.Mas != ToolFailed || !strings.Contains(st.LastError, "not trusted") || f.masInstalls != 0 {
		t.Fatalf("unusable mas must be failed without reinstalling: %+v installs %d", st, f.masInstalls)
	}
}
