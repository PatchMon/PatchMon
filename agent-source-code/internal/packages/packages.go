package packages

import (
	"context"
	"fmt"
	"os"
	"os/exec"

	"patchmon-agent/ee/macpackages"
	"patchmon-agent/internal/logutil"
	"patchmon-agent/internal/pkgmgr"
	"patchmon-agent/internal/textsan"
	"patchmon-agent/pkg/models"

	"github.com/sirupsen/logrus"
)

// CacheRefreshConfig controls whether package managers refresh their cache before collecting packages.
type CacheRefreshConfig struct {
	Mode   string // "always", "if_stale", "never"
	MaxAge int    // minutes, only used when Mode == "if_stale"
	// Refresher, when set, refreshes the cache out of process instead of running the update here.
	Refresher Refresher
}

// Refresher refreshes a package manager's metadata cache.
type Refresher func(ctx context.Context, manager string) error

// Manager handles package information collection
type Manager struct {
	logger         *logrus.Logger
	aptManager     *APTManager
	dnfManager     *DNFManager
	apkManager     *APKManager
	pacmanManager  *PacmanManager
	freebsdManager *FreeBSDManager
	zypperManager  *ZypperManager
	winManager     *WindowsManager
	macosManager   *macpackages.MacOSManager

	windowsUpdatesOmitted bool
}

// New creates a new package manager
func New(logger *logrus.Logger, cacheRefresh CacheRefreshConfig) *Manager {
	aptManager := NewAPTManager(logger, cacheRefresh)
	dnfManager := NewDNFManager(logger)
	apkManager := NewAPKManager(logger)
	apkManager.refresher = cacheRefresh.Refresher
	dnfManager.refresher = cacheRefresh.Refresher
	dnfManager.refreshMode = cacheRefresh.Mode
	pacmanManager := NewPacmanManager(logger)
	freebsdManager := NewFreeBSDManager(logger)
	winManager := NewWindowsManager(logger)
	macosManager := macpackages.NewMacOSManager(logger)
	macosManager.SetRefresher(cacheRefresh.Refresher)

	return &Manager{
		logger:         logger,
		aptManager:     aptManager,
		dnfManager:     dnfManager,
		apkManager:     apkManager,
		pacmanManager:  pacmanManager,
		freebsdManager: freebsdManager,
		zypperManager:  &ZypperManager{logger: logger, refresher: cacheRefresh.Refresher, refreshMode: cacheRefresh.Mode},
		winManager:     winManager,
		macosManager:   macosManager,
	}
}

// GetPackages gets package information based on detected package manager
func (m *Manager) GetPackages() ([]models.Package, error) {
	packageManager := m.DetectPackageManager()

	m.logger.WithField("package_manager", packageManager).Debug("Detected package manager")

	var (
		pkgs []models.Package
		err  error
	)
	switch packageManager {
	case "windows":
		pkgs, m.windowsUpdatesOmitted = m.winManager.GetPackages()
	case "apt":
		pkgs, err = m.aptManager.GetPackages()
	case "dnf", "yum":
		pkgs, err = m.dnfManager.GetPackages()
	case "apk":
		pkgs, err = m.apkManager.GetPackages()
	case "pacman":
		pkgs, err = m.pacmanManager.GetPackages()
	case "pkg":
		pkgs, err = m.freebsdManager.GetPackages()
	case "zypper":
		pkgs, err = m.zypperManager.GetPackages()
	case "macos":
		pkgs, err = m.macosManager.GetPackages()
		pkgs = dedupePackageNames(m.logger, textsan.CleanPackages(pkgs))
	default:
		return nil, fmt.Errorf("unsupported package manager: %s", packageManager)
	}
	if err != nil {
		return nil, err
	}
	// Cleaning here, at the single collection choke point, keeps the canonical
	// hash and the report payload consistent — both are derived downstream.
	return textsan.CleanPackages(pkgs), nil
}

// dedupePackageNames keeps the first package of each name: the server's bulk
// upsert fails the whole report when one name appears twice.
func dedupePackageNames(logger *logrus.Logger, pkgs []models.Package) []models.Package {
	seen := make(map[string]bool, len(pkgs))
	out := pkgs[:0]
	for _, p := range pkgs {
		if seen[p.Name] {
			logger.WithFields(logrus.Fields{"package": logutil.Sanitize(p.Name), "category": logutil.Sanitize(p.Category)}).Warn("Dropping duplicate package name from report")
			continue
		}
		seen[p.Name] = true
		out = append(out, p)
	}
	return out
}

// SetAppStoreLookupEnabled controls the macOS App Store update lookup.
func (m *Manager) SetAppStoreLookupEnabled(enabled bool) {
	m.macosManager.SetAppStoreLookupEnabled(enabled)
}

// SetAPKSecDBEnabled controls whether Alpine hosts look up security fixes in secdb.
func (m *Manager) SetAPKSecDBEnabled(enabled bool) { m.apkManager.SetSecDBEnabled(enabled) }

// WindowsUpdatesOmitted reports whether the last GetPackages left out Windows Update rows
// because a patch run was using Windows Update.
func (m *Manager) WindowsUpdatesOmitted() bool { return m.windowsUpdatesOmitted }

// DetectPackageManager detects which package manager is available on the system.
// Returns one of: apt, dnf, yum, apk, pacman, zypper, pkg, windows, macos, or unknown.
func (m *Manager) DetectPackageManager() string {
	return pkgmgr.Detect()
}

// GetPkgBinaryPath returns the path to the FreeBSD pkg binary.
// Used when running patch commands on FreeBSD (PATH may be minimal under rc.d).
func GetPkgBinaryPath() string {
	if path, err := exec.LookPath("pkg"); err == nil {
		return path
	}
	for _, p := range []string{"/usr/sbin/pkg", "/usr/local/sbin/pkg"} {
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && (info.Mode()&0111) != 0 {
			return p
		}
	}
	return "pkg"
}

// stringMapToPackageMap converts name->version map to name->Package for package managers
// that don't provide descriptions (pacman, freebsd pkg).
func stringMapToPackageMap(m map[string]string) map[string]models.Package {
	out := make(map[string]models.Package, len(m))
	for name, version := range m {
		out[name] = models.Package{
			Name:           name,
			CurrentVersion: version,
			NeedsUpdate:    false,
		}
	}
	return out
}

// CombinePackageData combines and deduplicates installed and upgradable package lists.
// installedPackages must contain full package info (including Description from dpkg-query).
// Descriptions and SourceRepository are preserved from installed packages for both upgradable and non-upgradable.
func CombinePackageData(installedPackages map[string]models.Package, upgradablePackages []models.Package) []models.Package {
	packages := make([]models.Package, 0)
	upgradableMap := make(map[string]bool)

	// Deduplicated by name: a multilib host lists glibc.i686 and glibc.x86_64
	// separately and arch-stripping collapses both, which aborts the server's
	// bulk upsert. A security update outranks a plain one.
	upgradableIdx := make(map[string]int, len(upgradablePackages))
	for _, pkg := range upgradablePackages {
		if installed, ok := installedPackages[pkg.Name]; ok {
			if installed.Description != "" {
				pkg.Description = installed.Description
			}
			if pkg.SourceRepository == "" && installed.SourceRepository != "" {
				pkg.SourceRepository = installed.SourceRepository
			}
		}
		if i, seen := upgradableIdx[pkg.Name]; seen {
			if pkg.IsSecurityUpdate && !packages[i].IsSecurityUpdate {
				packages[i] = pkg
			}
			continue
		}
		packages = append(packages, pkg)
		upgradableIdx[pkg.Name] = len(packages) - 1
		upgradableMap[pkg.Name] = true
	}

	// Then add installed packages that are not upgradable (with full info including description)
	for packageName, installed := range installedPackages {
		if !upgradableMap[packageName] {
			packages = append(packages, models.Package{
				Name:             packageName,
				Description:      installed.Description,
				CurrentVersion:   installed.CurrentVersion,
				SourceRepository: installed.SourceRepository,
				NeedsUpdate:      false,
				IsSecurityUpdate: false,
			})
		}
	}

	return packages
}
