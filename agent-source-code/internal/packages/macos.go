package packages

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"patchmon-agent/internal/homebrew"
	"patchmon-agent/internal/macos"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// Source repositories and category reported for macOS packages.
const (
	MacOSSourceHomebrew       = "homebrew"
	MacOSSourceSoftwareUpdate = "softwareupdate"
	MacOSCategoryUpdate       = "macos-update"
)

const (
	brewUpdateInterval = 6 * time.Hour
	brewQueryTimeout   = 3 * time.Minute
)

// brewUpdateStampPath records the last `brew update`. A var so tests can move it.
var brewUpdateStampPath = "/etc/patchmon/brew_update_last_run"

// MacOSInventory is everything patchable on a Mac.
type MacOSInventory struct {
	Brew            BrewInventory
	BrewAvailable   bool
	SoftwareUpdates []macos.SoftwareUpdate
	OSVersion       string
}

// MacOSManager collects Homebrew and Apple software update inventory.
type MacOSManager struct {
	logger *logrus.Logger
}

// NewMacOSManager creates a macOS package manager.
func NewMacOSManager(logger *logrus.Logger) *MacOSManager {
	return &MacOSManager{logger: logger}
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
	if err := homebrew.Status(); err == nil {
		inv.BrewAvailable = true
		if refresh {
			m.maybeBrewUpdate()
		}
		inv.Brew, brewErr = m.brewInventory()
		if brewErr != nil {
			m.logger.WithError(brewErr).Warn("Failed to collect Homebrew packages")
		}
	} else if !errors.Is(err, homebrew.ErrNotInstalled) {
		m.logger.WithError(err).Warn("Homebrew found but not usable")
	}

	updates, suErr := macos.ListSoftwareUpdates()
	if suErr != nil {
		m.logger.WithError(suErr).Warn("Failed to list Apple software updates")
	}
	inv.SoftwareUpdates = updates

	if brewErr != nil && suErr != nil {
		return inv, fmt.Errorf("homebrew: %w; softwareupdate: %w", brewErr, suErr)
	}
	return inv, nil
}

func (m *MacOSManager) brewInventory() (BrewInventory, error) {
	out, err := homebrew.Run(brewQueryTimeout, "info", "--json=v2", "--installed")
	if err != nil {
		return BrewInventory{Items: map[string]BrewItem{}}, err
	}
	inv, err := ParseBrewInfo(out)
	if err != nil {
		return BrewInventory{Items: map[string]BrewItem{}}, err
	}
	outdated, err := homebrew.Run(brewQueryTimeout, "outdated", "--json=v2")
	if err != nil {
		m.logger.WithError(err).Warn("brew outdated failed, using brew info outdated flags")
		return inv, nil
	}
	if err := inv.ApplyBrewOutdated(outdated); err != nil {
		m.logger.WithError(err).Warn("Failed to parse brew outdated")
	}
	return inv, nil
}

// maybeBrewUpdate runs `brew update` at most every brewUpdateInterval. It only
// runs as root, where the timestamp can be persisted.
func (m *MacOSManager) maybeBrewUpdate() {
	if os.Geteuid() != 0 {
		return
	}
	if info, err := os.Stat(brewUpdateStampPath); err == nil && time.Since(info.ModTime()) < brewUpdateInterval {
		return
	}
	if _, err := homebrew.Run(networkCollectorTimeout, "update", "--quiet"); err != nil {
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
			SourceRepository: MacOSSourceHomebrew,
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
}

// MacOSPatchPlan groups the work for one patch run.
type MacOSPatchPlan struct {
	Formulae        []MacOSPatchAction
	Casks           []MacOSPatchAction
	SoftwareUpdates []MacOSPatchAction
	Skipped         []MacOSSkip
}

// MacOSSkip is a requested package that will not be patched, with the reason.
type MacOSSkip struct {
	Name   string
	Reason string
}

// Empty reports whether the plan has nothing to install.
func (p MacOSPatchPlan) Empty() bool {
	return len(p.Formulae) == 0 && len(p.Casks) == 0 && len(p.SoftwareUpdates) == 0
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
		item, ok := inv.Brew.Resolve(name)
		switch {
		case !ok:
			plan.Skipped = append(plan.Skipped, MacOSSkip{name, "not found in the current inventory"})
		case !item.Outdated:
			plan.Skipped = append(plan.Skipped, MacOSSkip{inv.Brew.ReportName(item), "already up to date"})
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
	case item.Pinned:
		p.Skipped = append(p.Skipped, MacOSSkip{report, "pinned in Homebrew"})
	case item.Kind == BrewKindCask && item.PkgInstaller:
		p.Skipped = append(p.Skipped, MacOSSkip{report, "cask installs through a macOS installer package and needs an administrator"})
	case item.Kind == BrewKindCask:
		p.Casks = append(p.Casks, action)
	default:
		p.Formulae = append(p.Formulae, action)
	}
}

func (p *MacOSPatchPlan) addSoftwareUpdate(u macos.SoftwareUpdate) {
	if u.RequiresRestart() {
		p.Skipped = append(p.Skipped, MacOSSkip{u.Label, "requires a restart; install it from System Settings"})
		return
	}
	p.SoftwareUpdates = append(p.SoftwareUpdates, MacOSPatchAction{Name: u.Label, ReportName: u.Label, Version: u.Version, Kind: MacOSCategoryUpdate})
}

func findSoftwareUpdate(updates []macos.SoftwareUpdate, name string) (macos.SoftwareUpdate, bool) {
	for _, u := range updates {
		if u.Label == name {
			return u, true
		}
	}
	return macos.SoftwareUpdate{}, false
}
