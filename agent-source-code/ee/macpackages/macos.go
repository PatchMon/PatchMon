// Package macpackages collects a Mac's packages and repositories and plans its patch runs.
package macpackages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"patchmon-agent/ee/homebrew"
	"patchmon-agent/ee/macos"
	"patchmon-agent/internal/procgroup"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// Source repositories and category reported for macOS packages.
const (
	MacOSSourceSoftwareUpdate = macos.SoftwareUpdateRepoName
	MacOSCategoryUpdate       = "macos-update"
	MacOSSourceAppStore       = macos.AppStoreRepoName
	MacOSCategoryAppStore     = "app-store"
)

// appStoreCachePath holds the 24 h iTunes lookup cache. A var so tests can move it.
var appStoreCachePath = "/etc/patchmon/appstore_lookup.json"

// appStoreSuffix marks an App Store app whose name clashes with another package.
const appStoreSuffix = " (App Store)"

const (
	brewUpdateInterval = 6 * time.Hour
	brewQueryTimeout   = 3 * time.Minute
	brewUpdateTimeout  = 5 * time.Minute
)

// brewUpdateStampPath records the last `brew update`. A var so tests can move it.
var brewUpdateStampPath = "/etc/patchmon/brew_update_last_run"

// MacOSInventory is everything patchable on a Mac.
type MacOSInventory struct {
	Brew            BrewInventory
	BrewAvailable   bool
	SoftwareUpdates []macos.SoftwareUpdate
	OSVersion       string

	AppStore              []AppStoreEntry
	AppStoreAutoUpdate    *bool
	AppStoreLookupEnabled bool
}

// AppStoreEntry is an installed App Store app and its update state.
type AppStoreEntry struct {
	App    macos.AppStoreApp
	Update macos.AppStoreUpdate
}

var (
	agentStopping = procgroup.Stopping
	brewStatus    = homebrew.Status
	brewRun       = homebrew.Run
)

// MacOSManager collects Homebrew, Apple software update and App Store inventory.
type MacOSManager struct {
	logger         *logrus.Logger
	appStoreLookup bool
	refresher      func(ctx context.Context, manager string) error
}

// SetRefresher makes f decide about each Homebrew refresh instead of running brew update; nil restores it.
func (m *MacOSManager) SetRefresher(f func(ctx context.Context, manager string) error) {
	m.refresher = f
}

// SetAppStoreLookupEnabled controls the iTunes lookup that detects App Store updates.
func (m *MacOSManager) SetAppStoreLookupEnabled(enabled bool) { m.appStoreLookup = enabled }

// NewMacOSManager creates a macOS package manager.
func NewMacOSManager(logger *logrus.Logger) *MacOSManager {
	return &MacOSManager{logger: logger, appStoreLookup: true}
}

// GetPackages returns Homebrew formulae and casks plus pending Apple updates.
func (m *MacOSManager) GetPackages() ([]models.Package, error) {
	inv, err := m.Inventory(true)
	if err != nil {
		return nil, err
	}
	return inv.Packages(), nil
}

// Inventory collects the current macOS inventory. refresh allows the rate-limited
// `brew update`.
func (m *MacOSManager) Inventory(refresh bool) (MacOSInventory, error) {
	inv := MacOSInventory{Brew: BrewInventory{Items: map[string]BrewItem{}}}
	if v, err := macos.ReadSwVers(); err == nil {
		inv.OSVersion = v.ProductVersion
	}

	var brewErr error
	if err := brewStatus(); err == nil {
		inv.BrewAvailable = true
		if refresh {
			m.maybeBrewUpdate()
		}
		inv.Brew, brewErr = m.brewInventory()
		if brewErr != nil && !agentStopping() {
			m.logger.WithError(brewErr).Warn("Failed to collect Homebrew packages")
		}
	} else if !errors.Is(err, homebrew.ErrNotInstalled) {
		m.logger.WithError(err).Warn("Homebrew found but not usable")
	}
	if agentStopping() {
		return inv, procgroup.ErrStopping
	}

	updates, suErr := macos.ListSoftwareUpdates()
	if suErr != nil {
		m.logger.WithError(suErr).Warn("Failed to list Apple software updates")
	}
	inv.SoftwareUpdates = updates

	m.collectAppStore(&inv)

	if brewErr != nil && suErr != nil {
		return inv, fmt.Errorf("homebrew: %w; softwareupdate: %w", brewErr, suErr)
	}
	return inv, nil
}

func (m *MacOSManager) brewInventory() (BrewInventory, error) {
	out, err := brewRun(brewQueryTimeout, "info", "--json=v2", "--installed")
	if err != nil {
		return BrewInventory{Items: map[string]BrewItem{}}, err
	}
	inv, err := ParseBrewInfo(out)
	if err != nil {
		return BrewInventory{Items: map[string]BrewItem{}}, err
	}
	outdated, err := brewRun(brewQueryTimeout, "outdated", "--json=v2")
	if err != nil {
		m.logger.WithError(err).Warn("brew outdated failed, using brew info outdated flags")
		return inv, nil
	}
	if err := inv.ApplyBrewOutdated(outdated); err != nil {
		m.logger.WithError(err).Warn("Failed to parse brew outdated")
	}
	return inv, nil
}

func (m *MacOSManager) collectAppStore(inv *MacOSInventory) {
	inv.AppStoreLookupEnabled = m.appStoreLookup
	if on, known := macos.AppStoreAutoUpdate(); known {
		inv.AppStoreAutoUpdate = &on
	}
	apps, err := macos.ListAppStoreApps()
	if err != nil {
		m.logger.WithError(err).Warn("Failed to list App Store apps")
		return
	}
	var results map[string]macos.AppStoreLookupResult
	if m.appStoreLookup {
		var ids []string
		for _, a := range apps {
			if a.AdamID != "" {
				ids = append(ids, a.AdamID)
			}
		}
		results, err = macos.LookupAppStoreVersions(ids, macos.StorefrontCountries(), appStoreCachePath, time.Now(), macos.FetchAppStoreLookup)
		if err != nil {
			m.logger.WithError(err).Warn("App Store update lookup failed")
		}
	}
	inv.AppStore = make([]AppStoreEntry, 0, len(apps))
	for _, a := range apps {
		var r *macos.AppStoreLookupResult
		if found, ok := results[a.AdamID]; ok && a.AdamID != "" {
			r = &found
		}
		inv.AppStore = append(inv.AppStore, AppStoreEntry{App: a, Update: macos.EvaluateAppStoreApp(a, r, inv.OSVersion)})
	}
}

// AppStoreReportName is the package name for an App Store app, suffixed when
// a Homebrew package or Apple update already uses the bare name.
func (inv MacOSInventory) AppStoreReportName(e AppStoreEntry) string {
	for _, item := range inv.Brew.Items {
		if inv.Brew.ReportName(item) == e.App.Name {
			return e.App.Name + appStoreSuffix
		}
	}
	for _, u := range inv.SoftwareUpdates {
		if u.Label == e.App.Name {
			return e.App.Name + appStoreSuffix
		}
	}
	return e.App.Name
}

// maybeBrewUpdate runs `brew update` at most every brewUpdateInterval. It only
// runs as root, where the timestamp can be persisted.
func (m *MacOSManager) maybeBrewUpdate() {
	if m.refresher != nil {
		if err := m.refresher(context.Background(), "brew"); err != nil {
			m.logger.WithError(err).Warn("Failed to update Homebrew")
		}
		return
	}
	if os.Geteuid() != 0 {
		return
	}
	if info, err := os.Stat(brewUpdateStampPath); err == nil && time.Since(info.ModTime()) < brewUpdateInterval {
		return
	}
	if _, err := brewRun(brewUpdateTimeout, "update", "--quiet"); err != nil {
		m.logger.WithError(err).Warn("brew update failed")
	}
	if err := touchStamp(brewUpdateStampPath); err != nil {
		m.logger.WithError(err).Debug("Failed to record brew update time")
	}
}

func touchStamp(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strconv.FormatInt(time.Now().Unix(), 10)+"\n"), 0o600)
}

// Packages converts the inventory to report packages.
func (inv MacOSInventory) Packages() []models.Package {
	pkgs := make([]models.Package, 0, len(inv.Brew.Items)+len(inv.SoftwareUpdates))
	for _, item := range inv.Brew.Sorted() {
		pkgs = append(pkgs, models.Package{
			Name:             inv.Brew.ReportName(item),
			Description:      item.Description,
			Category:         item.Kind,
			CurrentVersion:   item.Installed,
			AvailableVersion: item.Available,
			NeedsUpdate:      item.Outdated,
			SourceRepository: item.Tap,

			Homepage:           item.Homepage,
			Deprecated:         item.Deprecated,
			Disabled:           item.Disabled,
			DeprecationReason:  item.DeprecationReason,
			AutoUpdates:        item.AutoUpdates,
			InstalledOnRequest: item.InstalledOnRequest,
		})
	}
	for _, u := range inv.SoftwareUpdates {
		current := ""
		if strings.HasPrefix(u.Title, "macOS ") {
			current = inv.OSVersion
		}
		pkgs = append(pkgs, models.Package{
			Name:             u.Label,
			Description:      u.Title,
			Category:         MacOSCategoryUpdate,
			CurrentVersion:   current,
			AvailableVersion: u.Version,
			NeedsUpdate:      true,
			IsSecurityUpdate: u.IsSecurity(),
			SourceRepository: MacOSSourceSoftwareUpdate,
		})
	}
	for _, e := range inv.AppStore {
		pkgs = append(pkgs, models.Package{
			Name:             inv.AppStoreReportName(e),
			Description:      e.Update.Note,
			Category:         MacOSCategoryAppStore,
			CurrentVersion:   e.App.Version,
			AvailableVersion: e.Update.Available,
			NeedsUpdate:      e.Update.NeedsUpdate,
			SourceRepository: MacOSSourceAppStore,
			Homepage:         appStoreURL(e.App.AdamID),
		})
	}
	return pkgs
}

// ValidMacOSPackageName accepts Homebrew names (tap/name, name@version) and
// softwareupdate labels with spaces. Names go to argv, so a leading dash is refused.
func ValidMacOSPackageName(name string) bool {
	if name == "" || len(name) > 256 || !utf8.ValidString(name) {
		return false
	}
	if strings.HasPrefix(name, "-") || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// MacOSPatchAction is how a requested package will be patched.
type MacOSPatchAction struct {
	Name       string
	ReportName string
	Version    string
	Kind       string
	// Title is the softwareupdate item's title, matched against InstallHistory.plist after it installs.
	Title string
}

// MacOSPatchPlan groups the work for one patch run.
type MacOSPatchPlan struct {
	Formulae        []MacOSPatchAction
	Casks           []MacOSPatchAction
	SoftwareUpdates []MacOSPatchAction
	AppStore        []MacOSPatchAction
	Skipped         []MacOSSkip
}

// MacOSSkip is a requested package that will not be patched, with the reason.
type MacOSSkip struct {
	Name   string
	Reason string
	Kind   string
}

// MacOSPatchScope selects which categories a patch_all run touches.
type MacOSPatchScope struct {
	Formulae      bool
	Casks         bool
	AppStore      bool
	SystemUpdates bool
}

// FullMacOSPatchScope selects every category.
func FullMacOSPatchScope() MacOSPatchScope {
	return MacOSPatchScope{Formulae: true, Casks: true, AppStore: true, SystemUpdates: true}
}

// MacOSPatchScopeJSON is the macos_scope object of a run_patch message. A
// missing object or field means the category is selected.
type MacOSPatchScopeJSON struct {
	Formulae      *bool `json:"formulae"`
	Casks         *bool `json:"casks"`
	AppStore      *bool `json:"app_store"`
	SystemUpdates *bool `json:"system_updates"`
}

// Scope resolves the message's scope, defaulting every category to selected.
func (j *MacOSPatchScopeJSON) Scope() MacOSPatchScope {
	s := FullMacOSPatchScope()
	if j == nil {
		return s
	}
	pick := func(v *bool, def bool) bool {
		if v == nil {
			return def
		}
		return *v
	}
	s.Formulae = pick(j.Formulae, true)
	s.Casks = pick(j.Casks, true)
	s.AppStore = pick(j.AppStore, true)
	s.SystemUpdates = pick(j.SystemUpdates, true)
	return s
}

// Excluded names the categories the scope leaves out.
func (s MacOSPatchScope) Excluded() []string {
	var out []string
	for _, c := range []struct {
		name string
		on   bool
	}{{"formulae", s.Formulae}, {"casks", s.Casks}, {"app_store", s.AppStore}, {"system_updates", s.SystemUpdates}} {
		if !c.on {
			out = append(out, c.name)
		}
	}
	return out
}

func (s MacOSPatchScope) includes(kind string) bool {
	switch kind {
	case BrewKindFormula:
		return s.Formulae
	case BrewKindCask:
		return s.Casks
	case MacOSCategoryAppStore:
		return s.AppStore
	case MacOSCategoryUpdate:
		return s.SystemUpdates
	}
	return true
}

// Filter drops the actions and skip notes of categories outside the scope.
func (p MacOSPatchPlan) Filter(s MacOSPatchScope) MacOSPatchPlan {
	out := MacOSPatchPlan{}
	if s.Formulae {
		out.Formulae = p.Formulae
	}
	if s.Casks {
		out.Casks = p.Casks
	}
	if s.AppStore {
		out.AppStore = p.AppStore
	}
	if s.SystemUpdates {
		out.SoftwareUpdates = p.SoftwareUpdates
	}
	for _, sk := range p.Skipped {
		if s.includes(sk.Kind) {
			out.Skipped = append(out.Skipped, sk)
		}
	}
	return out
}

// Empty reports whether the plan has nothing to install.
func (p MacOSPatchPlan) Empty() bool {
	return len(p.Formulae) == 0 && len(p.Casks) == 0 && len(p.SoftwareUpdates) == 0 && len(p.AppStore) == 0
}

// PlanMacOSPatch resolves names against the inventory. With patchAll set,
// names is ignored and every eligible outdated item is planned.
func PlanMacOSPatch(inv MacOSInventory, patchAll bool, names []string) MacOSPatchPlan {
	var plan MacOSPatchPlan
	if patchAll {
		for _, item := range inv.Brew.Sorted() {
			if item.Outdated {
				plan.addBrew(inv.Brew, item)
			}
		}
		for _, u := range inv.SoftwareUpdates {
			plan.addSoftwareUpdate(u)
		}
		for _, e := range inv.AppStore {
			if e.Update.NeedsUpdate {
				plan.addAppStore(inv, e)
			}
		}
		return plan
	}

	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if u, ok := findSoftwareUpdate(inv.SoftwareUpdates, name); ok {
			plan.addSoftwareUpdate(u)
			continue
		}
		if e, ok := inv.findAppStore(name); ok {
			switch {
			case e.Update.NeedsUpdate:
				plan.addAppStore(inv, e)
			case e.Update.Note != "":
				plan.Skipped = append(plan.Skipped, MacOSSkip{Name: name, Reason: e.Update.Note, Kind: MacOSCategoryAppStore})
			default:
				plan.Skipped = append(plan.Skipped, MacOSSkip{Name: name, Reason: "already up to date", Kind: MacOSCategoryAppStore})
			}
			continue
		}
		item, ok := inv.Brew.Resolve(name)
		switch {
		case !ok:
			plan.Skipped = append(plan.Skipped, MacOSSkip{Name: name, Reason: "not found in the current inventory"})
		case item.AutoUpdates:
			plan.Skipped = append(plan.Skipped, MacOSSkip{Name: inv.Brew.ReportName(item), Reason: "cask updates itself; update it from within the app", Kind: item.Kind})
		case !item.Outdated:
			plan.Skipped = append(plan.Skipped, MacOSSkip{Name: inv.Brew.ReportName(item), Reason: "already up to date", Kind: item.Kind})
		default:
			plan.addBrew(inv.Brew, item)
		}
	}
	return plan
}

func (p *MacOSPatchPlan) addBrew(inv BrewInventory, item BrewItem) {
	report := inv.ReportName(item)
	action := MacOSPatchAction{Name: item.Name, ReportName: report, Version: item.Available, Kind: item.Kind}
	switch {
	case !ValidMacOSPackageName(item.Name):
		p.Skipped = append(p.Skipped, MacOSSkip{Name: report, Reason: "the package name is not valid", Kind: item.Kind})
	case item.Pinned:
		p.Skipped = append(p.Skipped, MacOSSkip{Name: report, Reason: "pinned in Homebrew", Kind: item.Kind})
	case item.Kind == BrewKindCask && item.PkgInstaller:
		p.Skipped = append(p.Skipped, MacOSSkip{Name: report, Reason: "cask installs through a macOS installer package and needs an administrator", Kind: item.Kind})
	case item.Kind == BrewKindCask:
		p.Casks = append(p.Casks, action)
	default:
		p.Formulae = append(p.Formulae, action)
	}
}

func (p *MacOSPatchPlan) addSoftwareUpdate(u macos.SoftwareUpdate) {
	if !ValidMacOSPackageName(u.Label) {
		p.Skipped = append(p.Skipped, MacOSSkip{Name: u.Label, Reason: "the update label is not valid", Kind: MacOSCategoryUpdate})
		return
	}
	if u.RequiresRestart() {
		p.Skipped = append(p.Skipped, MacOSSkip{Name: u.Label, Reason: "requires a restart; install it from System Settings or your MDM", Kind: MacOSCategoryUpdate})
		return
	}
	p.SoftwareUpdates = append(p.SoftwareUpdates, MacOSPatchAction{Name: u.Label, ReportName: u.Label, Version: u.Version, Kind: MacOSCategoryUpdate, Title: u.Title})
}

func (p *MacOSPatchPlan) addAppStore(inv MacOSInventory, e AppStoreEntry) {
	report := inv.AppStoreReportName(e)
	if e.App.AdamID == "" {
		p.Skipped = append(p.Skipped, MacOSSkip{Name: report, Reason: "no App Store ID; update via the App Store", Kind: MacOSCategoryAppStore})
		return
	}
	p.AppStore = append(p.AppStore, MacOSPatchAction{Name: e.App.AdamID, ReportName: report, Version: e.Update.Available, Kind: MacOSCategoryAppStore})
}

func appStoreURL(adamID string) string {
	if _, err := strconv.ParseUint(adamID, 10, 64); err != nil {
		return ""
	}
	return "https://apps.apple.com/app/id" + adamID
}

func (inv MacOSInventory) findAppStore(name string) (AppStoreEntry, bool) {
	for _, e := range inv.AppStore {
		if inv.AppStoreReportName(e) == name {
			return e, true
		}
	}
	return AppStoreEntry{}, false
}

func findSoftwareUpdate(updates []macos.SoftwareUpdate, name string) (macos.SoftwareUpdate, bool) {
	for _, u := range updates {
		if u.Label == name {
			return u, true
		}
	}
	return macos.SoftwareUpdate{}, false
}
