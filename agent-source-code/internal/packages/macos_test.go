package packages

import (
	"encoding/json"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"patchmon-agent/internal/macos"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

func brewFixtureInventory(t *testing.T) BrewInventory {
	t.Helper()
	info, err := os.ReadFile("testdata/homebrew/info_installed.json")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := ParseBrewInfo(info)
	if err != nil {
		t.Fatal(err)
	}
	outdated, err := os.ReadFile("testdata/homebrew/outdated.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.ApplyBrewOutdated(outdated); err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestParseBrewFixture(t *testing.T) {
	inv := brewFixtureInventory(t)
	want := map[string]BrewItem{
		"actionlint": {Name: "actionlint", ShortName: "actionlint", Kind: BrewKindFormula, Tap: "homebrew/core", Installed: "1.7.12", Homepage: "https://rhysd.github.io/actionlint/"},
		"curl":       {Name: "curl", ShortName: "curl", Kind: BrewKindFormula, Tap: "homebrew/core", Installed: "8.22.0_1", Available: "8.23.0", Outdated: true, Homepage: "https://curl.se"},
		"bash":       {Name: "bash", ShortName: "bash", Kind: BrewKindFormula, Tap: "homebrew/core", Installed: "5.3.15", Available: "5.3.20", Outdated: true, Homepage: "https://www.gnu.org/software/bash/"},
		"herd":       {Name: "herd", ShortName: "herd", Kind: BrewKindCask, Tap: "homebrew/cask", Installed: "1.30.0", Available: "1.30.2", Homepage: "https://herd.laravel.com/", AutoUpdates: true},
		"stats":      {Name: "stats", ShortName: "stats", Kind: BrewKindCask, Tap: "homebrew/cask", Installed: "3.0.9", Homepage: "https://github.com/exelban/stats", AutoUpdates: true},
	}
	if len(inv.Items) != len(want) {
		t.Fatalf("got %d items: %+v", len(inv.Items), inv.Items)
	}
	for name, w := range want {
		got := inv.Items[brewKey(w.Kind, name)]
		if got.InstalledOnRequest == nil || (w.Kind == BrewKindCask && !*got.InstalledOnRequest) {
			t.Errorf("%s: installed_on_request %v", name, got.InstalledOnRequest)
		}
		got.Description, got.InstalledOnRequest = "", nil
		if got != w {
			t.Errorf("%s: got %+v\nwant %+v", name, got, w)
		}
	}
	if inv.Items["formula:actionlint"].Description == "" {
		t.Error("description not parsed")
	}
}

func TestParseBrewInfoTapsPinsAndInstallers(t *testing.T) {
	data := []byte(`{
	"formulae": [
		{"name": "foo@2", "full_name": "acme/tools/foo@2", "tap": "acme/tools", "installed": [{"version": "2.0"}, {"version": "2.1"}], "linked_keg": "", "versions": {"stable": "2.2"}, "pinned": true, "outdated": true},
		{"name": "notinstalled", "full_name": "notinstalled", "installed": []}
	],
	"casks": [
		{"token": "vpn-client", "full_token": "vpn-client", "installed": "1.0", "version": "1.1", "outdated": true, "artifacts": [{"pkg": ["VPN.pkg"]}, {"uninstall": []}]},
		{"token": "gone", "full_token": "gone", "installed": null}
	]
}`)
	inv, err := ParseBrewInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	foo, ok := inv.Lookup("foo@2")
	if !ok || foo.Name != "acme/tools/foo@2" || foo.Installed != "2.1" || !foo.Pinned || foo.Available != "2.2" {
		t.Fatalf("foo@2: %+v", foo)
	}
	if _, ok := inv.Items["formula:notinstalled"]; ok {
		t.Error("formula without an installed keg must be ignored")
	}
	if vpn := inv.Items["cask:vpn-client"]; !vpn.PkgInstaller {
		t.Error("pkg cask not detected")
	}
	if _, ok := inv.Items["cask:gone"]; ok {
		t.Error("cask with null installed must be ignored")
	}
	if _, err := ParseBrewInfo([]byte("not json")); err == nil {
		t.Error("expected error")
	}
}

func TestMacOSInventoryPackages(t *testing.T) {
	inv := MacOSInventory{
		Brew:      brewFixtureInventory(t),
		OSVersion: "26.6.2",
		SoftwareUpdates: []macos.SoftwareUpdate{
			{Label: "macOS Tahoe 26.7.1-25G241", Title: "macOS Tahoe 26.7.1", Version: "26.7.1", Action: "restart"},
			{Label: "Safari27.0TahoeAuto-27.0", Title: "Safari", Version: "27.0"},
		},
	}
	pkgs := inv.Packages()
	if len(pkgs) != 7 {
		t.Fatalf("got %d packages", len(pkgs))
	}
	byName := map[string]int{}
	for i, p := range pkgs {
		byName[p.Name] = i
		if p.SourceRepository == "" || p.Category == "" {
			t.Errorf("%s missing source or category", p.Name)
		}
	}
	osUpdate := pkgs[byName["macOS Tahoe 26.7.1-25G241"]]
	if osUpdate.CurrentVersion != "26.6.2" || osUpdate.AvailableVersion != "26.7.1" || !osUpdate.NeedsUpdate || osUpdate.Category != MacOSCategoryUpdate || osUpdate.SourceRepository != "Apple Software Update" {
		t.Errorf("os update: %+v", osUpdate)
	}
	if safari := pkgs[byName["Safari27.0TahoeAuto-27.0"]]; safari.CurrentVersion != "" {
		t.Errorf("safari current version should be unknown: %+v", safari)
	}
	if herd := pkgs[byName["herd"]]; herd.Category != BrewKindCask || herd.NeedsUpdate || !herd.AutoUpdates || herd.AvailableVersion != "1.30.2" || herd.Homepage == "" || herd.SourceRepository != "homebrew/cask" {
		t.Errorf("auto-updating cask must never need an update: %+v", herd)
	}
}

func TestPlanMacOSPatch(t *testing.T) {
	brew := brewFixtureInventory(t)
	brew.Items["formula:acme/tools/foo@2"] = BrewItem{Name: "acme/tools/foo@2", ShortName: "foo@2", Kind: BrewKindFormula, Installed: "2.1", Available: "2.2", Outdated: true}
	brew.Items["formula:pinned"] = BrewItem{Name: "pinned", ShortName: "pinned", Kind: BrewKindFormula, Outdated: true, Pinned: true}
	brew.Items["cask:vpn-client"] = BrewItem{Name: "vpn-client", ShortName: "vpn-client", Kind: BrewKindCask, Outdated: true, PkgInstaller: true}
	brew.Items["cask:firefox"] = BrewItem{Name: "firefox", ShortName: "firefox", Kind: BrewKindCask, Outdated: true}
	inv := MacOSInventory{
		Brew: brew,
		SoftwareUpdates: []macos.SoftwareUpdate{
			{Label: "macOS Tahoe 26.7.1-25G241", Version: "26.7.1", Action: "restart"},
			{Label: "Command Line Tools for Xcode 27.0-27.0", Version: "27.0"},
		},
	}

	all := PlanMacOSPatch(inv, true, nil)
	if got := names(all.Formulae); !reflect.DeepEqual(got, []string{"acme/tools/foo@2", "bash", "curl"}) {
		t.Errorf("patch_all formulae: %v", got)
	}
	if got := names(all.Casks); !reflect.DeepEqual(got, []string{"firefox"}) {
		t.Errorf("patch_all casks: %v", got)
	}
	if got := names(all.SoftwareUpdates); !reflect.DeepEqual(got, []string{"Command Line Tools for Xcode 27.0-27.0"}) {
		t.Errorf("patch_all softwareupdate: %v", got)
	}
	if got := skipped(all); !reflect.DeepEqual(got, []string{"pinned", "vpn-client", "macOS Tahoe 26.7.1-25G241"}) {
		t.Errorf("patch_all skipped: %v", got)
	}

	some := PlanMacOSPatch(inv, false, []string{"foo@2", "actionlint", "missing", "curl", "curl", "macOS Tahoe 26.7.1-25G241", "Command Line Tools for Xcode 27.0-27.0", "herd"})
	if got := names(some.Formulae); !reflect.DeepEqual(got, []string{"acme/tools/foo@2", "curl"}) {
		t.Errorf("patch_package formulae: %v", got)
	}
	if got := skipped(some); !reflect.DeepEqual(got, []string{"actionlint", "missing", "macOS Tahoe 26.7.1-25G241", "herd"}) {
		t.Errorf("patch_package skipped: %v", got)
	}
	if len(some.SoftwareUpdates) != 1 || some.Empty() {
		t.Errorf("patch_package softwareupdate: %+v", some.SoftwareUpdates)
	}

	if none := PlanMacOSPatch(inv, false, []string{"vpn-client"}); !none.Empty() || len(none.Skipped) != 1 {
		t.Errorf("pkg cask must be refused: %+v", none)
	}
}

func names(actions []MacOSPatchAction) []string {
	out := []string{}
	for _, a := range actions {
		out = append(out, a.Name)
	}
	return out
}

func skipped(p MacOSPatchPlan) []string {
	out := []string{}
	for _, s := range p.Skipped {
		out = append(out, s.Name)
	}
	return out
}

func TestValidMacOSPackageName(t *testing.T) {
	valid := []string{
		"curl", "python@3.13", "acme/tools/foo@2", "visual-studio-code",
		"Command Line Tools for Xcode 27.0-27.0", "macOS Tahoe 26.7.1-25G241", "Safari27.0TahoeAuto-27.0", "4k-video-downloader+",
	}
	for _, n := range valid {
		if !ValidMacOSPackageName(n) {
			t.Errorf("%q should be valid", n)
		}
	}
	invalid := []string{
		"", "-rf", "--cask", " leading", "trailing ", "new\nline", "tab\tname", "nul\x00", "esc\x1b[0m", "\xff\xfe",
		string(make([]byte, 257)),
	}
	for _, n := range invalid {
		if ValidMacOSPackageName(n) {
			t.Errorf("%q should be invalid", n)
		}
	}
}

func TestBrewFormulaCaskNameCollision(t *testing.T) {
	data := []byte(`{
	"formulae": [{"name": "docker", "full_name": "docker", "installed": [{"version": "28.0"}], "outdated": true, "versions": {"stable": "28.1"}}],
	"casks": [{"token": "docker", "full_token": "docker", "installed": "4.40", "version": "4.41", "outdated": true, "artifacts": []}]
}`)
	inv, err := ParseBrewInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(inv.Items) != 2 {
		t.Fatalf("both kinds must be kept: %+v", inv.Items)
	}
	if item, _ := inv.Lookup("docker"); item.Kind != BrewKindFormula {
		t.Errorf("Lookup should prefer the formula, got %+v", item)
	}
	if item, ok := inv.LookupKind(BrewKindCask, "docker"); !ok || item.Installed != "4.40" {
		t.Errorf("LookupKind cask: %+v", item)
	}
	pkgs := (MacOSInventory{Brew: inv}).Packages()
	got := []string{}
	for _, p := range pkgs {
		got = append(got, p.Name+"="+p.Category)
	}
	if !reflect.DeepEqual(got, []string{"docker=formula", "docker (cask)=cask"}) {
		t.Errorf("reported names: %v", got)
	}
	if item, ok := inv.Resolve("docker (cask)"); !ok || item.Kind != BrewKindCask {
		t.Errorf("Resolve cask suffix: %+v", item)
	}
	if item, ok := inv.Resolve("docker"); !ok || item.Kind != BrewKindFormula {
		t.Errorf("Resolve bare name: %+v", item)
	}

	plan := PlanMacOSPatch(MacOSInventory{Brew: inv}, false, []string{"docker (cask)"})
	if len(plan.Casks) != 1 || len(plan.Formulae) != 0 || plan.Casks[0].Name != "docker" || plan.Casks[0].ReportName != "docker (cask)" {
		t.Errorf("cask plan: %+v", plan)
	}
	plan = PlanMacOSPatch(MacOSInventory{Brew: inv}, true, nil)
	if len(plan.Casks) != 1 || plan.Casks[0].ReportName != "docker (cask)" || len(plan.Formulae) != 1 || plan.Formulae[0].ReportName != "docker" {
		t.Errorf("patch_all plan: %+v", plan)
	}

	if (BrewInventory{Items: map[string]BrewItem{"cask:herd": {Name: "herd", Kind: BrewKindCask}}}).ReportName(BrewItem{Name: "herd", Kind: BrewKindCask}) != "herd" {
		t.Error("a cask without a clashing formula keeps its bare name")
	}
}

func TestDedupePackageNames(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	in := []models.Package{
		{Name: "curl", Category: BrewKindFormula},
		{Name: "Safari", Category: MacOSCategoryUpdate},
		{Name: "curl", Category: BrewKindCask},
		{Name: "wget"},
	}
	got := dedupePackageNames(logger, in)
	if len(got) != 3 || got[0].Category != BrewKindFormula || got[2].Name != "wget" {
		t.Fatalf("got %+v", got)
	}
}

func TestAppStorePackagesAndPlan(t *testing.T) {
	inv := MacOSInventory{
		Brew: BrewInventory{Items: map[string]BrewItem{
			"cask:slack": {Name: "slack", ShortName: "slack", Kind: BrewKindCask, Installed: "4.1"},
			"cask:Xcode": {Name: "Xcode", ShortName: "Xcode", Kind: BrewKindCask, Installed: "1"},
		}},
		AppStore: []AppStoreEntry{
			{App: macos.AppStoreApp{Name: "Slack", AdamID: "803453959", Version: "4.50"}, Update: macos.AppStoreUpdate{Available: "4.52", NeedsUpdate: true}},
			{App: macos.AppStoreApp{Name: "Xcode", AdamID: "497799835", Version: "26.0"}},
			{App: macos.AppStoreApp{Name: "Pages", AdamID: "361309726", Version: "15.1"}, Update: macos.AppStoreUpdate{Available: "15.4", Note: "App Store version check is low confidence for this app"}},
			{App: macos.AppStoreApp{Name: "Old", Version: "1"}, Update: macos.AppStoreUpdate{Available: "2", NeedsUpdate: true}},
		},
	}
	byName := map[string]models.Package{}
	for _, p := range inv.Packages() {
		byName[p.Name] = p
	}
	if p, ok := byName["Xcode (App Store)"]; !ok || p.Category != MacOSCategoryAppStore || p.SourceRepository != "Mac App Store" {
		t.Errorf("clashing name must be suffixed: %v", byName)
	}
	if p := byName["Slack"]; !p.NeedsUpdate || p.AvailableVersion != "4.52" || p.Homepage != "https://apps.apple.com/app/id803453959" {
		t.Errorf("Slack: %+v", p)
	}
	if p := byName["Old"]; p.Homepage != "" {
		t.Errorf("an app without an adamId must have no store link: %+v", p)
	}
	for _, id := range []string{"", "abc", "123/../x", "+1", "-1"} {
		if got := appStoreURL(id); got != "" {
			t.Errorf("appStoreURL(%q) = %q", id, got)
		}
	}
	if p := byName["Pages"]; p.NeedsUpdate || p.Description == "" {
		t.Errorf("low-confidence app must not be outdated: %+v", p)
	}

	all := PlanMacOSPatch(inv, true, nil)
	if len(all.AppStore) != 1 || all.AppStore[0].Name != "803453959" || all.AppStore[0].ReportName != "Slack" {
		t.Errorf("patch_all App Store: %+v", all.AppStore)
	}
	if got := skipped(all); !reflect.DeepEqual(got, []string{"Old"}) {
		t.Errorf("app without adamId must be skipped: %v", got)
	}

	some := PlanMacOSPatch(inv, false, []string{"Pages", "Xcode (App Store)", "Slack"})
	if len(some.AppStore) != 1 || !reflect.DeepEqual(skipped(some), []string{"Pages", "Xcode (App Store)"}) {
		t.Errorf("patch_package App Store: %+v", some)
	}
}

func TestBrewLifecycleMetadata(t *testing.T) {
	data := []byte(`{
	"formulae": [
		{"name": "old", "full_name": "old", "installed": [{"version": "1", "installed_on_request": false}], "homepage": "javascript:alert(1)",
		 "deprecated": true, "deprecation_reason": "repo_archived", "deprecation_date": "2025-06-01"},
		{"name": "gone", "full_name": "gone", "installed": [{"version": "1", "installed_on_request": true}], "homepage": "https://example.com/gone",
		 "deprecated": true, "disabled": true, "deprecation_reason": "unmaintained", "disable_reason": "does_not_build", "disable_date": "2026-01-01"},
		{"name": "plain", "full_name": "plain", "installed": [{"version": "1"}], "homepage": "ftp://example.com"}
	],
	"casks": [
		{"token": "dated", "full_token": "dated", "installed": "1", "version": "1", "homepage": "https://u:p@example.com",
		 "deprecated": true, "deprecation_reason": null, "deprecation_date": "2026-03-01\nPATCHMON: injected", "auto_updates": false, "artifacts": []}
	]
}`)
	inv, err := ParseBrewInfo(data)
	if err != nil {
		t.Fatal(err)
	}
	old := inv.Items["formula:old"]
	if old.Homepage != "" || !old.Deprecated || old.Disabled || old.DeprecationReason != "repo archived, since 2025-06-01" || old.InstalledOnRequest == nil || *old.InstalledOnRequest {
		t.Errorf("old: %+v", old)
	}
	gone := inv.Items["formula:gone"]
	if gone.Homepage != "https://example.com/gone" || !gone.Disabled || gone.DeprecationReason != "does not build, since 2026-01-01" || !*gone.InstalledOnRequest {
		t.Errorf("disabled reason should win: %+v", gone)
	}
	if plain := inv.Items["formula:plain"]; plain.Homepage != "" || plain.InstalledOnRequest != nil || plain.DeprecationReason != "" {
		t.Errorf("plain: %+v", plain)
	}
	dated := inv.Items["cask:dated"]
	if dated.Homepage != "" || dated.DeprecationReason != "since 2026-03-01 PATCHMON: injected" || !*dated.InstalledOnRequest {
		t.Errorf("dated: %+v", dated)
	}
	if got := lifecycleReason(strings.Repeat("x", 500), nil); len(got) != maxLifecycleReason {
		t.Errorf("reason not capped: %d", len(got))
	}
}

func TestBrewMetadataOmittedFromJSON(t *testing.T) {
	data, err := json.Marshal(models.Package{Name: "curl", CurrentVersion: "1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"homepage", "deprecated", "disabled", "deprecationReason", "autoUpdates", "installedOnRequest"} {
		if strings.Contains(string(data), key) {
			t.Errorf("%s must be omitted when unset: %s", key, data)
		}
	}
}

func TestMacOSPatchScope(t *testing.T) {
	var none *MacOSPatchScopeJSON
	if none.Scope() != FullMacOSPatchScope() {
		t.Error("absent macos_scope must select everything")
	}
	var j MacOSPatchScopeJSON
	if err := json.Unmarshal([]byte(`{"casks": false, "app_store": false}`), &j); err != nil {
		t.Fatal(err)
	}
	s := j.Scope()
	if !s.Formulae || s.Casks || s.AppStore || !s.SystemUpdates {
		t.Fatalf("scope: %+v", s)
	}
	if got := s.Excluded(); !reflect.DeepEqual(got, []string{"casks", "app_store"}) {
		t.Errorf("excluded: %v", got)
	}

	plan := MacOSPatchPlan{
		Formulae:        []MacOSPatchAction{{Name: "curl", Kind: BrewKindFormula}},
		Casks:           []MacOSPatchAction{{Name: "firefox", Kind: BrewKindCask}},
		AppStore:        []MacOSPatchAction{{Name: "803453959", Kind: MacOSCategoryAppStore}},
		SoftwareUpdates: []MacOSPatchAction{{Name: "Safari", Kind: MacOSCategoryUpdate}},
		Skipped: []MacOSSkip{
			{Name: "pinned", Kind: BrewKindFormula}, {Name: "vpn", Kind: BrewKindCask},
			{Name: "Old", Kind: MacOSCategoryAppStore}, {Name: "macOS 27", Kind: MacOSCategoryUpdate},
		},
	}
	got := plan.Filter(s)
	if names(got.Formulae)[0] != "curl" || len(got.Casks) != 0 || len(got.AppStore) != 0 || len(got.SoftwareUpdates) != 1 {
		t.Errorf("filtered plan: %+v", got)
	}
	if !reflect.DeepEqual(skipped(got), []string{"pinned", "macOS 27"}) {
		t.Errorf("skip notes of excluded categories must go: %v", skipped(got))
	}
	if all := plan.Filter(FullMacOSPatchScope()); !reflect.DeepEqual(all, plan) {
		t.Error("full scope must leave the plan unchanged")
	}
	if empty := plan.Filter(MacOSPatchScope{}); !empty.Empty() || len(empty.Skipped) != 0 {
		t.Errorf("empty scope: %+v", empty)
	}
}
