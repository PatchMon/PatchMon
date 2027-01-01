package store

import (
	"context"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/jackc/pgx/v5"
)

// PackagesStore provides package access.
type PackagesStore struct {
	db database.DBProvider
}

// NewPackagesStore creates a new packages store.
func NewPackagesStore(db database.DBProvider) *PackagesStore {
	return &PackagesStore{db: db}
}

// ListParams holds query params for List.
type ListParams struct {
	Page             int
	Limit            int
	Search           string
	Category         string
	NeedsUpdate      string
	IsSecurityUpdate string
	Host             string
	Repository       string
	Sort             string
	Order            string
	Deprecated       bool
	RequestedOnly    bool
}

// PackageRepoRef is a source repository reference for a package.
type PackageRepoRef struct {
	RepoID   string `json:"repoId"`
	RepoName string `json:"repoName"`
	RepoURL  string `json:"repoUrl"`
	RepoType string `json:"repoType"`
}

// PackageWithStats is a package with host counts and stats.
type PackageWithStats struct {
	ID                  string           `json:"id"`
	Name                string           `json:"name"`
	Description         *string          `json:"description"`
	Category            *string          `json:"category"`
	LatestVersion       *string          `json:"latest_version"`
	CreatedAt           time.Time        `json:"created_at"`
	PackageHostsCount   int              `json:"packageHostsCount"`
	PackageHosts        []PackageHostRef `json:"packageHosts"`
	Stats               PackageStats     `json:"stats"`
	SourceRepos         []PackageRepoRef `json:"sourceRepos"`
	DeprecatedHostCount int              `json:"deprecated_host_count"`
	// Set only when the list is filtered to one host.
	Homepage           *string `json:"homepage,omitempty"`
	Deprecated         *bool   `json:"deprecated,omitempty"`
	Disabled           *bool   `json:"disabled,omitempty"`
	DeprecationReason  *string `json:"deprecation_reason,omitempty"`
	AutoUpdates        *bool   `json:"auto_updates,omitempty"`
	InstalledOnRequest *bool   `json:"installed_on_request,omitempty"`
}

// MacOSHostPackageFields are per-host fields only macOS rows carry: the package category,
// homepage (Homebrew and App Store), and Homebrew state (formula and cask only).
type MacOSHostPackageFields struct {
	Category           *string `json:"category"`
	Homepage           *string `json:"homepage"`
	Deprecated         bool    `json:"deprecated"`
	Disabled           bool    `json:"disabled"`
	DeprecationReason  *string `json:"deprecationReason"`
	AutoUpdates        bool    `json:"autoUpdates"`
	InstalledOnRequest *bool   `json:"installedOnRequest"`
}

// MacOSHostPackageFieldsSnake is MacOSHostPackageFields for endpoints that use snake_case keys.
type MacOSHostPackageFieldsSnake struct {
	Category           *string `json:"category"`
	Homepage           *string `json:"homepage"`
	Deprecated         bool    `json:"deprecated"`
	Disabled           bool    `json:"disabled"`
	DeprecationReason  *string `json:"deprecation_reason"`
	AutoUpdates        bool    `json:"auto_updates"`
	InstalledOnRequest *bool   `json:"installed_on_request"`
}

// orEmptyRepos returns an empty slice instead of nil so JSON serialises as [] not null.
func orEmptyRepos(r []PackageRepoRef) []PackageRepoRef {
	if r == nil {
		return []PackageRepoRef{}
	}
	return r
}

// PackageHostRef is a host reference in package list.
type PackageHostRef struct {
	HostID           string  `json:"hostId"`
	FriendlyName     string  `json:"friendlyName"`
	OSType           string  `json:"osType"`
	CurrentVersion   string  `json:"currentVersion"`
	AvailableVersion *string `json:"availableVersion"`
	NeedsUpdate      bool    `json:"needsUpdate"`
	IsSecurityUpdate bool    `json:"isSecurityUpdate"`
	MacOSHostPackageFields
	Patchability
}

// Patchability says whether a host-package pair can be patched and, on Windows, by which channel.
type Patchability struct {
	Patchable          bool   `json:"patchable"`
	NotPatchableReason string `json:"notPatchableReason,omitempty"`
	PatchSource        string `json:"patchSource,omitempty"`
	WUABrowseOnly      bool   `json:"wuaBrowseOnly,omitempty"`
	WUAUpdateType      string `json:"wuaUpdateType,omitempty"`
	IsFeatureUpgrade   bool   `json:"isFeatureUpgrade,omitempty"`
	PendingRestart     bool   `json:"pendingRestart,omitempty"`
	PatchAllLeftOut    string `json:"patchAllLeftOut,omitempty"`
}

// PackageStats holds package statistics.
type PackageStats struct {
	TotalInstalls   int `json:"totalInstalls"`
	UpdatesNeeded   int `json:"updatesNeeded"`
	SecurityUpdates int `json:"securityUpdates"`
}

// List returns packages with stats, supporting filters. The third return
// value is the total installs across the whole filtered set, not just the
// returned page.
func (s *PackagesStore) List(ctx context.Context, p ListParams) ([]PackageWithStats, int, int64, error) {
	d := s.db.DB(ctx)
	if p.Limit <= 0 {
		p.Limit = 50
	}
	if p.Limit > 500 {
		p.Limit = 500
	}
	if p.Page <= 0 {
		p.Page = 1
	}
	sortKey := packageListSortKey(p.Sort)
	sortDir := "asc"
	if p.Order == "desc" {
		sortDir = "desc"
	}
	offset := (p.Page - 1) * p.Limit

	filters := packagesListFilters{}
	if p.Search != "" {
		filters.Search = &p.Search
	}
	if p.Category != "" {
		filters.Category = &p.Category
	}
	if p.Host != "" {
		filters.HostID = &p.Host
	}
	if p.NeedsUpdate == "true" {
		filters.NeedsUpdate = &p.NeedsUpdate
	}
	if p.IsSecurityUpdate != "" {
		filters.IsSecurityUpdate = &p.IsSecurityUpdate
	}
	if p.Repository != "" {
		filters.RepositoryID = &p.Repository
	}
	filters.Deprecated = p.Deprecated
	filters.RequestedOnly = p.RequestedOnly

	// CountPackages + ListPackages run in one transaction. Both queries
	// are now built dynamically (see packages_list_sql.go) so the WHERE
	// predicate reflects only the active filters and the ORDER BY column
	// is whitelisted into the SQL — no more CASE-WHEN sort that defeats
	// LIMIT pushdown. The work_mem bump is retained because CountPackages
	// still has to touch host_packages directly for the EXISTS / NOT
	// EXISTS branches when those filters are active.
	var total int32
	var totalInstalls int64
	var pkgs []listPackagesRow
	if werr := withWorkMemTxRaw(ctx, s.db, func(_ *db.Queries, tx pgx.Tx) error {
		var err error
		total, totalInstalls, err = runCountPackages(ctx, tx, filters)
		if err != nil {
			return err
		}
		pkgs, err = runListPackages(ctx, tx, filters, sortKey, sortDir, safeconv.ClampToInt32(p.Limit), safeconv.ClampToInt32(offset))
		return err
	}); werr != nil {
		return nil, 0, 0, werr
	}

	if len(pkgs) == 0 {
		return []PackageWithStats{}, int(total), totalInstalls, nil
	}

	ids := make([]string, len(pkgs))
	for i, p := range pkgs {
		ids[i] = p.ID
	}

	// Per-row enrichment that the matview can't supply: the list of hosts
	// the package is installed on (with version + needsUpdate flags) and
	// the source repositories. These are bounded by the page size (≤500
	// package IDs) and use the existing idx_host_packages_package_id
	// covering index, so they stay sub-millisecond.
	hostRefsArg := db.GetHostRefsForPackageIDsParams{Column1: ids}
	if p.Host != "" {
		hostRefsArg.HostID = &p.Host
	}
	hostRefs, err := d.Queries.GetHostRefsForPackageIDs(ctx, hostRefsArg)
	if err != nil {
		return nil, 0, 0, err
	}

	sourceRepoArg := db.GetSourceReposByPackageIDsParams{Column1: ids}
	if p.Host != "" {
		sourceRepoArg.HostID = &p.Host
	}
	sourceRepoRows, err := d.Queries.GetSourceReposByPackageIDs(ctx, sourceRepoArg)
	if err != nil {
		return nil, 0, 0, err
	}
	reposByPkg := make(map[string][]PackageRepoRef)
	for _, r := range sourceRepoRows {
		ref := PackageRepoRef{
			RepoID:   r.RepoID,
			RepoName: r.RepoName,
			RepoURL:  r.RepoUrl,
			RepoType: r.RepoType,
		}
		reposByPkg[r.PackageID] = append(reposByPkg[r.PackageID], ref)
	}

	deprecatedHosts := make(map[string]int32)
	if !hostScoped(filters) {
		counts, err := d.Queries.CountDeprecatedHostsByPackageIDs(ctx, ids)
		if err != nil {
			return nil, 0, 0, err
		}
		for _, c := range counts {
			deprecatedHosts[c.PackageID] = c.HostCount
		}
	}

	hostsByPkg := make(map[string][]PackageHostRef)
	for _, r := range hostRefs {
		ref := PackageHostRef{
			HostID:           r.HostID,
			FriendlyName:     r.FriendlyName,
			OSType:           r.OsType,
			CurrentVersion:   r.CurrentVersion,
			AvailableVersion: r.AvailableVersion,
			NeedsUpdate:      r.NeedsUpdate,
			IsSecurityUpdate: r.IsSecurityUpdate,
			MacOSHostPackageFields: MacOSHostPackageFields{
				Category:           r.HostCategory,
				Homepage:           r.Homepage,
				Deprecated:         r.Deprecated,
				Disabled:           r.Disabled,
				DeprecationReason:  r.DeprecationReason,
				AutoUpdates:        r.AutoUpdates,
				InstalledOnRequest: r.InstalledOnRequest,
			},
			Patchability: Patchability{
				Patchable:          r.Patchable,
				NotPatchableReason: r.NotPatchableReason,
				PatchSource:        r.PatchSource,
				WUABrowseOnly:      r.WuaBrowseOnly,
				WUAUpdateType:      r.WuaUpdateType,
				IsFeatureUpgrade:   r.IsFeatureUpgrade,
				PendingRestart:     r.PendingRestart,
			},
		}
		ref.applyStoreAppGate(r.AgentVersion)
		hostsByPkg[r.PackageID] = append(hostsByPkg[r.PackageID], ref)
	}

	out := make([]PackageWithStats, len(pkgs))
	for i, p := range pkgs {
		totalInstalls := int(p.TotalInstalls)
		updatesNeeded := int(p.UpdatesNeeded)
		securityUpdates := int(p.SecurityUpdates)
		out[i] = PackageWithStats{
			ID:                p.ID,
			Name:              p.Name,
			Description:       p.Description,
			Category:          p.Category,
			LatestVersion:     p.LatestVersion,
			CreatedAt:         pgTime(p.CreatedAt),
			PackageHostsCount: totalInstalls,
			PackageHosts:      hostsByPkg[p.ID],
			Stats: PackageStats{
				TotalInstalls:   totalInstalls,
				UpdatesNeeded:   updatesNeeded,
				SecurityUpdates: securityUpdates,
			},
			SourceRepos:         orEmptyRepos(reposByPkg[p.ID]),
			DeprecatedHostCount: int(p.DeprecatedHostCount),
		}
		if !hostScoped(filters) {
			out[i].DeprecatedHostCount = int(deprecatedHosts[p.ID])
		} else {
			out[i].Homepage = p.Homepage
			out[i].Deprecated = &p.Deprecated
			out[i].Disabled = &p.Disabled
			out[i].DeprecationReason = p.DeprecationReason
			out[i].AutoUpdates = &p.AutoUpdates
			out[i].InstalledOnRequest = p.InstalledOnRequest
		}
	}
	return out, int(total), totalInstalls, nil
}

func packageListSortKey(sort string) string {
	switch sort {
	case "name", "latestVersion", "packageHosts", "status", "category":
		return sort
	default:
		return "name"
	}
}

// GetByID returns a package by ID with host_packages, stats, and distributions.
// Supports lookup by package ID (UUID) or by package name for links from patch runs.
func (s *PackagesStore) GetByID(ctx context.Context, id string) (*PackageDetail, error) {
	d := s.db.DB(ctx)
	pkg, err := d.Queries.GetPackageByID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// Fallback: try lookup by name (e.g. /packages/bindutils from patch run links)
			pkgByName, errByName := d.Queries.GetPackageByName(ctx, id)
			if errByName != nil {
				return nil, nil
			}
			pkg = pkgByName
			id = pkg.ID
		} else {
			return nil, err
		}
	} else {
		id = pkg.ID
	}

	rows, err := d.Queries.GetHostPackagesWithHostsByPackageID(ctx, id)
	if err != nil {
		return nil, err
	}

	hostPackages := make([]HostPackageWithHost, len(rows))
	seenRepos := make(map[string]struct{})
	var sourceRepos []PackageRepoRef
	for i, r := range rows {
		hostPackages[i] = HostPackageWithHost{
			ID:                 r.ID,
			HostID:             r.HostID,
			PackageID:          id,
			CurrentVersion:     r.CurrentVersion,
			AvailableVersion:   r.AvailableVersion,
			NeedsUpdate:        r.NeedsUpdate,
			IsSecurityUpdate:   r.IsSecurityUpdate,
			LastChecked:        pgTime(r.LastChecked),
			SourceRepoID:       r.SourceRepositoryID,
			SourceRepoName:     r.SourceRepoName,
			Patchable:          r.Patchable,
			NotPatchableReason: r.NotPatchableReason,
			PatchSource:        r.PatchSource,
			WUABrowseOnly:      r.WuaBrowseOnly,
			WUAUpdateType:      r.WuaUpdateType,
			IsFeatureUpgrade:   r.IsFeatureUpgrade,
			PendingRestart:     r.PendingRestart,
			MacOSHostPackageFieldsSnake: MacOSHostPackageFieldsSnake{
				Category:           r.HostCategory,
				Homepage:           r.Homepage,
				Deprecated:         r.Deprecated,
				Disabled:           r.Disabled,
				DeprecationReason:  r.DeprecationReason,
				AutoUpdates:        r.AutoUpdates,
				InstalledOnRequest: r.InstalledOnRequest,
			},
			Hosts: HostPackageHostRef{
				ID:           r.HostID,
				FriendlyName: r.HostFriendlyName,
				Hostname:     r.HostHostname,
				IP:           r.HostIp,
				OSType:       r.HostOsType,
				OSVersion:    r.HostOsVersion,
				LastUpdate:   pgTime(r.HostLastUpdate),
				NeedsReboot:  r.HostNeedsReboot,
			},
		}
		hostPackages[i].Patchable, hostPackages[i].NotPatchableReason = StoreAppPatchability(r.Patchable, r.NotPatchableReason, r.PatchSource, r.HostAgentVersion)
		// Deduplicate source repos across host_packages rows
		if r.SourceRepositoryID != nil {
			if _, seen := seenRepos[*r.SourceRepositoryID]; !seen {
				seenRepos[*r.SourceRepositoryID] = struct{}{}
				name := ""
				if r.SourceRepoName != nil {
					name = *r.SourceRepoName
				}
				url := ""
				if r.SourceRepoUrl != nil {
					url = *r.SourceRepoUrl
				}
				sourceRepos = append(sourceRepos, PackageRepoRef{
					RepoID:   *r.SourceRepositoryID,
					RepoName: name,
					RepoURL:  url,
				})
			}
		}
	}

	totalInstalls := len(rows)
	updatesNeeded, securityUpdates, upToDate := 0, 0, 0
	versionDist := make(map[string]int)
	osDist := make(map[string]int)
	for _, r := range rows {
		if r.NeedsUpdate {
			updatesNeeded++
			if r.IsSecurityUpdate {
				securityUpdates++
			}
		} else {
			upToDate++
		}
		versionDist[r.CurrentVersion]++
		osDist[r.HostOsType]++
	}

	versions := make([]VersionCount, 0, len(versionDist))
	for v, c := range versionDist {
		versions = append(versions, VersionCount{Version: v, Count: c})
	}
	osTypes := make([]OSTypeCount, 0, len(osDist))
	for os, c := range osDist {
		osTypes = append(osTypes, OSTypeCount{OSType: os, Count: c})
	}

	return &PackageDetail{
		Package:      dbPackageToModel(pkg),
		HostPackages: hostPackages,
		Stats: PackageDetailStats{
			TotalInstalls:   totalInstalls,
			UpdatesNeeded:   updatesNeeded,
			SecurityUpdates: securityUpdates,
			UpToDate:        upToDate,
		},
		Distributions: PackageDistributions{
			Versions: versions,
			OSTypes:  osTypes,
		},
		SourceRepos: orEmptyRepos(sourceRepos),
	}, nil
}

// PackageDetail is package with host_packages, stats, distributions.
type PackageDetail struct {
	models.Package
	HostPackages  []HostPackageWithHost `json:"host_packages"`
	Stats         PackageDetailStats    `json:"stats"`
	Distributions PackageDistributions  `json:"distributions"`
	SourceRepos   []PackageRepoRef      `json:"sourceRepos"`
}

// HostPackageWithHost is host_package with nested host.
type HostPackageWithHost struct {
	ID                 string             `json:"id"`
	HostID             string             `json:"host_id"`
	PackageID          string             `json:"package_id"`
	CurrentVersion     string             `json:"current_version"`
	AvailableVersion   *string            `json:"available_version"`
	NeedsUpdate        bool               `json:"needs_update"`
	IsSecurityUpdate   bool               `json:"is_security_update"`
	LastChecked        time.Time          `json:"last_checked"`
	SourceRepoID       *string            `json:"source_repo_id"`
	SourceRepoName     *string            `json:"source_repo_name"`
	Hosts              HostPackageHostRef `json:"hosts"`
	Patchable          bool               `json:"patchable"`
	NotPatchableReason string             `json:"not_patchable_reason,omitempty"`
	PatchSource        string             `json:"patch_source,omitempty"`
	WUABrowseOnly      bool               `json:"wua_browse_only,omitempty"`
	WUAUpdateType      string             `json:"wua_update_type,omitempty"`
	IsFeatureUpgrade   bool               `json:"is_feature_upgrade,omitempty"`
	PendingRestart     bool               `json:"pending_restart,omitempty"`
	MacOSHostPackageFieldsSnake
}

// HostPackageHostRef has host fields for package detail.
type HostPackageHostRef struct {
	ID           string    `json:"id"`
	FriendlyName string    `json:"friendly_name"`
	Hostname     *string   `json:"hostname"`
	IP           *string   `json:"ip"`
	OSType       string    `json:"os_type"`
	OSVersion    string    `json:"os_version"`
	LastUpdate   time.Time `json:"last_update"`
	NeedsReboot  *bool     `json:"needs_reboot"`
}

// PackageDetailStats for package detail.
type PackageDetailStats struct {
	TotalInstalls   int `json:"totalInstalls"`
	UpdatesNeeded   int `json:"updatesNeeded"`
	SecurityUpdates int `json:"securityUpdates"`
	UpToDate        int `json:"upToDate"`
}

// PackageDistributions for package detail.
type PackageDistributions struct {
	Versions []VersionCount `json:"versions"`
	OSTypes  []OSTypeCount  `json:"osTypes"`
}

// VersionCount is version with count.
type VersionCount struct {
	Version string `json:"version"`
	Count   int    `json:"count"`
}

// OSTypeCount is os type with count.
type OSTypeCount struct {
	OSType string `json:"osType"`
	Count  int    `json:"count"`
}

// GetHostsParams for GetHosts.
type GetHostsParams struct {
	Page        int
	Limit       int
	Search      string
	NeedsUpdate *bool
}

// PackageHostEntry is a host where package is installed.
type PackageHostEntry struct {
	HostID           string    `json:"hostId"`
	FriendlyName     string    `json:"friendlyName"`
	Hostname         *string   `json:"hostname"`
	OSType           string    `json:"osType"`
	OSVersion        string    `json:"osVersion"`
	PackageManager   *string   `json:"packageManager"`
	LastUpdate       time.Time `json:"lastUpdate"`
	CurrentVersion   string    `json:"currentVersion"`
	AvailableVersion *string   `json:"availableVersion"`
	NeedsUpdate      bool      `json:"needsUpdate"`
	IsSecurityUpdate bool      `json:"isSecurityUpdate"`
	LastChecked      time.Time `json:"lastChecked"`
	NeedsReboot      *bool     `json:"needsReboot"`
	RebootReason     *string   `json:"rebootReason"`
	SourceRepoName   *string   `json:"sourceRepoName"`
	MacOSHostPackageFields
	Patchability
}

// GetHosts returns hosts where a package is installed.
// packageIDOrName can be either the package UUID (id) or the package name (e.g. "cpp-13").
func (s *PackagesStore) GetHosts(ctx context.Context, packageIDOrName string, p GetHostsParams) ([]PackageHostEntry, int, error) {
	d := s.db.DB(ctx)
	// Resolve package ID: backend stores UUID in host_packages.package_id, but callers may pass package name
	resolvedID := packageIDOrName
	if pkg, err := d.Queries.GetPackageByID(ctx, packageIDOrName); err == nil {
		resolvedID = pkg.ID
	} else if pkg, err := d.Queries.GetPackageByName(ctx, packageIDOrName); err == nil {
		resolvedID = pkg.ID
	}

	if p.Limit <= 0 {
		p.Limit = 25
	}
	if p.Page <= 0 {
		p.Page = 1
	}
	offset := (p.Page - 1) * p.Limit

	countArg := db.CountHostsForPackageParams{PackageID: resolvedID}
	if p.Search != "" {
		countArg.Search = &p.Search
	}
	if p.NeedsUpdate != nil {
		countArg.NeedsUpdate = p.NeedsUpdate
	}
	total, err := d.Queries.CountHostsForPackage(ctx, countArg)
	if err != nil {
		return nil, 0, err
	}

	listArg := db.ListHostsForPackageParams{
		PackageID: resolvedID,
		Limit:     safeconv.ClampToInt32(p.Limit),
		Offset:    safeconv.ClampToInt32(offset),
	}
	if p.Search != "" {
		listArg.Search = &p.Search
	}
	if p.NeedsUpdate != nil {
		listArg.NeedsUpdate = p.NeedsUpdate
	}

	rows, err := d.Queries.ListHostsForPackage(ctx, listArg)
	if err != nil {
		return nil, 0, err
	}

	out := make([]PackageHostEntry, len(rows))
	for i, r := range rows {
		out[i] = PackageHostEntry{
			HostID:           r.ID,
			FriendlyName:     r.FriendlyName,
			Hostname:         r.Hostname,
			OSType:           r.OsType,
			OSVersion:        r.OsVersion,
			PackageManager:   r.PackageManager,
			LastUpdate:       pgTime(r.LastUpdate),
			CurrentVersion:   r.CurrentVersion,
			AvailableVersion: r.AvailableVersion,
			NeedsUpdate:      r.NeedsUpdate,
			IsSecurityUpdate: r.IsSecurityUpdate,
			LastChecked:      pgTime(r.LastChecked),
			NeedsReboot:      r.NeedsReboot,
			RebootReason:     r.RebootReason,
			SourceRepoName:   r.SourceRepoName,
			MacOSHostPackageFields: MacOSHostPackageFields{
				Category:           r.HostCategory,
				Homepage:           r.Homepage,
				Deprecated:         r.Deprecated,
				Disabled:           r.Disabled,
				DeprecationReason:  r.DeprecationReason,
				AutoUpdates:        r.AutoUpdates,
				InstalledOnRequest: r.InstalledOnRequest,
			},
			Patchability: Patchability{
				Patchable:          r.Patchable,
				NotPatchableReason: r.NotPatchableReason,
				PatchSource:        r.PatchSource,
				WUABrowseOnly:      r.WuaBrowseOnly,
				WUAUpdateType:      r.WuaUpdateType,
				IsFeatureUpgrade:   r.IsFeatureUpgrade,
				PendingRestart:     r.PendingRestart,
			},
		}
		out[i].applyStoreAppGate(r.AgentVersion)
	}
	return out, int(total), nil
}

// PackageActivityEntry is a completed patch run where the package was upgraded.
type PackageActivityEntry struct {
	RunID            string    `json:"run_id"`
	HostID           string    `json:"host_id"`
	HostFriendlyName string    `json:"host_friendly_name"`
	CompletedAt      time.Time `json:"completed_at"`
}

// GetActivity returns completed patch runs where the package was upgraded.
// packageIDOrName can be a package ID (UUID) or package name.
// If the package is not in the packages table (e.g. it is only ever a dependency),
// the string is used directly as the package name so that entries in
// packages_affected are still found.
func (s *PackagesStore) GetActivity(ctx context.Context, packageIDOrName string, limit, offset int) ([]PackageActivityEntry, error) {
	d := s.db.DB(ctx)
	// Resolve to a canonical name from the packages table if possible.
	// Fall back to using the raw string - this covers packages that only ever
	// appear as dependencies (in packages_affected) and are not tracked as
	// top-level installed packages.
	pkgName := packageIDOrName
	if pkg, err := d.Queries.GetPackageByID(ctx, packageIDOrName); err == nil {
		pkgName = pkg.Name
	} else if pkg, err := d.Queries.GetPackageByName(ctx, packageIDOrName); err == nil {
		pkgName = pkg.Name
	}

	rows, err := d.Queries.ListPatchRunsByPackage(ctx, db.ListPatchRunsByPackageParams{
		PackageName: &pkgName,
		LimitArg:    safeconv.ClampToInt32(limit),
		OffsetArg:   safeconv.ClampToInt32(offset),
	})
	if err != nil {
		return nil, err
	}

	out := make([]PackageActivityEntry, len(rows))
	for i, r := range rows {
		hostName := ""
		if r.HostFriendlyName != nil {
			hostName = *r.HostFriendlyName
		}
		if hostName == "" && r.HostHostname != nil {
			hostName = *r.HostHostname
		}
		out[i] = PackageActivityEntry{
			RunID:            r.ID,
			HostID:           r.HostID,
			HostFriendlyName: hostName,
			CompletedAt:      pgTime(r.CompletedAt),
		}
	}
	return out, nil
}

// GetCategories returns distinct package categories.
func (s *PackagesStore) GetCategories(ctx context.Context) ([]string, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.GetCategories(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		if r != nil && *r != "" {
			out = append(out, *r)
		}
	}
	return out, nil
}

// CountNeedingUpdates returns how many rows ListNeedingUpdates reads.
func (s *PackagesStore) CountNeedingUpdates(ctx context.Context) (int64, error) {
	return s.db.DB(ctx).Queries.CountNeedingUpdates(ctx)
}

// TopSecurity returns the packages with security updates that are pending on the most hosts, of hostIDs only when it is not nil.
func (s *PackagesStore) TopSecurity(ctx context.Context, hostIDs []string, limit int) ([]db.TopSecurityPackagesRow, error) {
	return s.db.DB(ctx).Queries.TopSecurityPackages(ctx, db.TopSecurityPackagesParams{HostIds: hostIDs, RowLimit: safeconv.ClampToInt32(limit)})
}

// ListNeedingUpdates returns packages that need updates with affected hosts (for dashboard).
func (s *PackagesStore) ListNeedingUpdates(ctx context.Context) ([]map[string]interface{}, error) {
	d := s.db.DB(ctx)
	rows, err := d.Queries.ListNeedingUpdates(ctx)
	if err != nil {
		return nil, err
	}

	pkgMap := make(map[string]map[string]interface{})
	for _, r := range rows {
		if pkgMap[r.PkgID] == nil {
			pkgMap[r.PkgID] = map[string]interface{}{
				"id": r.PkgID, "name": r.PkgName, "category": r.Category,
				"latestVersion": r.LatestVersion, "affectedHostsCount": 0, "isSecurityUpdate": r.IsSecurityUpdate,
				"affectedHosts": []map[string]interface{}{},
			}
		}
		p := pkgMap[r.PkgID]
		p["affectedHostsCount"] = p["affectedHostsCount"].(int) + 1
		if r.IsSecurityUpdate {
			p["isSecurityUpdate"] = true
		}
		hosts := p["affectedHosts"].([]map[string]interface{})
		avail := ""
		if r.AvailableVersion != nil {
			avail = *r.AvailableVersion
		}
		hosts = append(hosts, map[string]interface{}{
			"hostId": r.HostID, "friendlyName": r.FriendlyName, "osType": r.OsType,
			"currentVersion": r.CurrentVersion, "availableVersion": avail, "isSecurityUpdate": r.IsSecurityUpdate,
		})
		p["affectedHosts"] = hosts
	}
	result := make([]map[string]interface{}, 0, len(pkgMap))
	for _, p := range pkgMap {
		result = append(result, p)
	}
	return result, nil
}
