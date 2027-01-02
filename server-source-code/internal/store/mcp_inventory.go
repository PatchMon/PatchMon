package store

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
	"github.com/jackc/pgx/v5/pgtype"
)

// MCPInventoryStore provides the paginated inventory reads behind the MCP tools via sqlc.
type MCPInventoryStore struct {
	db database.DBProvider
}

// NewMCPInventoryStore creates a new MCP inventory store.
func NewMCPInventoryStore(db database.DBProvider) *MCPInventoryStore {
	return &MCPInventoryStore{db: db}
}

// MCPHostFilter narrows and sorts an MCP host listing; empty and nil fields do not filter.
type MCPHostFilter struct {
	Search             string
	OSType             string
	GroupID            string
	NeedsReboot        *bool
	Connected          *bool
	HasUpdates         *bool
	HasSecurityUpdates *bool
	ReportingState     string
	// ConnectedAPIIDs must come only from the requesting context's registry scope.
	ConnectedAPIIDs []string
	StaleBefore     time.Time
	OverdueBefore   time.Time
	// WithPackages fills the package fields of MCPHost.
	WithPackages bool
	Sort         string
	Limit        int
	Offset       int
}

// MCPHost is a host as the MCP tools list it.
type MCPHost struct {
	ID              string
	Name            string
	Hostname        *string
	OSType          string
	OSVersion       string
	LastUpdate      time.Time
	Status          string
	NeedsReboot     bool
	Connected       bool
	HasPackageData  bool
	Updates         int
	SecurityUpdates int
}

// MCPHostTotals counts hosts and how many of them have old or no data.
type MCPHostTotals struct {
	Total         int
	Stale         int
	NeverReported int
}

// MCPHostGroups are the first groups of a host by name, and how many it has.
type MCPHostGroups struct {
	Groups []MCPHostGroup
	Total  int
}

// MCPPackageFilter narrows a host's package listing.
type MCPPackageFilter struct {
	UpdatesOnly  bool
	SecurityOnly bool
	Search       string
	Limit        int
	Offset       int
}

// MCPPackageHostFilter narrows the hosts that have one of the packages.
type MCPPackageHostFilter struct {
	PackageIDs   []string
	NeedsUpdate  *bool
	SecurityOnly bool
	GroupID      string
	StaleBefore  time.Time
	Limit        int
	Offset       int
}

// MCPPackageHost is one package on one host.
type MCPPackageHost struct {
	Host    MCPHost
	Package MCPHostPackage
}

// MCPPackageHostTotals counts host-package pairs, the hosts in them and the stale ones of those.
type MCPPackageHostTotals struct {
	Total int
	Hosts int
	Stale int
}

// MCPRunFilter narrows an MCP patch run listing; Since and Until compare when a run started, else ended, else was created.
type MCPRunFilter struct {
	HostID   string
	GroupID  string
	Statuses []string
	DryRun   *bool
	Since    *time.Time
	Until    *time.Time
	Limit    int
	Offset   int
}

// MCPPatchRun is a patch run without its output or error message.
type MCPPatchRun struct {
	ID              string
	HostID          string
	HostName        string
	Hostname        *string
	PatchType       string
	Status          string
	DryRun          bool
	CreatedAt       time.Time
	ScheduledAt     *time.Time
	StartedAt       *time.Time
	CompletedAt     *time.Time
	RebootRequired  *bool
	FailureCause    *string
	FailureEvidence *string
	RequestedBy     string
	ApprovedBy      string
	// APICredential is the name of the API credential the run was started with, or empty.
	APICredential string
	// UsedWithoutApproval marks a dry run whose status is approved because a patch run used it.
	UsedWithoutApproval bool
}

// MCPUpdateSummary counts pending host-package updates.
type MCPUpdateSummary struct {
	Hosts    int64
	Updates  int64
	Security int64
	Newest   *time.Time
}

// MCPHostGroup is a host group with its member count.
type MCPHostGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Hosts int64  `json:"host_count"`
}

// MCPHostRepository is a host's repository without URL or description.
type MCPHostRepository struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Distribution string    `json:"distribution"`
	Type         string    `json:"type"`
	Enabled      bool      `json:"enabled"`
	Secure       bool      `json:"secure"`
	LastChecked  time.Time `json:"last_checked"`
}

// MCPHostPackage is a host's reported package state.
type MCPHostPackage struct {
	Name        string    `json:"name"`
	Installed   string    `json:"installed_version"`
	Available   *string   `json:"available_version"`
	NeedsUpdate bool      `json:"needs_update"`
	Security    bool      `json:"is_security_update"`
	LastChecked time.Time `json:"last_checked"`
}

// Hosts lists hosts; Search matches name or hostname as literal text.
func (s *MCPInventoryStore) Hosts(ctx context.Context, f MCPHostFilter) ([]MCPHost, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHosts(ctx, db.ListMCPHostsParams{
		ConnectedApiIds: orEmpty(f.ConnectedAPIIDs), WithPackages: f.WithPackages, SortKey: f.Sort,
		Search: likeEscaper.Replace(f.Search), OsType: f.OSType, GroupID: f.GroupID,
		NeedsReboot: f.NeedsReboot, Connected: f.Connected, ReportingState: f.ReportingState,
		StaleBefore: pgtime.From(f.StaleBefore), OverdueBefore: pgtime.From(f.OverdueBefore),
		HasUpdates: f.HasUpdates, HasSecurityUpdates: f.HasSecurityUpdates,
		Lim: safeconv.ClampToInt32(f.Limit), Off: safeconv.ClampToInt32(f.Offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]MCPHost, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHost{ID: r.ID, Name: r.FriendlyName, Hostname: r.Hostname, OSType: r.OsType, OSVersion: r.OsVersion, LastUpdate: pgTime(r.LastUpdate), Status: r.Status,
			NeedsReboot: r.NeedsReboot, Connected: r.IsConnected, HasPackageData: r.HasPackageData, Updates: int(r.Updates), SecurityUpdates: int(r.SecurityUpdates)})
	}
	return out, nil
}

// HostTotals counts the hosts that Hosts pages through with the same filter.
func (s *MCPInventoryStore) HostTotals(ctx context.Context, f MCPHostFilter) (MCPHostTotals, error) {
	r, err := s.db.DB(ctx).Queries.CountMCPHosts(ctx, db.CountMCPHostsParams{
		Search: likeEscaper.Replace(f.Search), OsType: f.OSType, GroupID: f.GroupID,
		NeedsReboot: f.NeedsReboot, Connected: f.Connected, ConnectedApiIds: orEmpty(f.ConnectedAPIIDs), ReportingState: f.ReportingState,
		StaleBefore: pgtime.From(f.StaleBefore), OverdueBefore: pgtime.From(f.OverdueBefore),
		HasUpdates: f.HasUpdates, HasSecurityUpdates: f.HasSecurityUpdates,
	})
	return MCPHostTotals{Total: int(r.Total), Stale: int(r.Stale), NeverReported: int(r.NeverReported)}, err
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// GroupsOf returns the first perHost groups of each host, by host ID.
func (s *MCPInventoryStore) GroupsOf(ctx context.Context, hostIDs []string, perHost int) (map[string]MCPHostGroups, error) {
	out := make(map[string]MCPHostGroups, len(hostIDs))
	if len(hostIDs) == 0 {
		return out, nil
	}
	rows, err := s.db.DB(ctx).Queries.ListMCPGroupsOfHosts(ctx, db.ListMCPGroupsOfHostsParams{HostIds: hostIDs, PerHost: safeconv.ClampToInt32(perHost)})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		g := out[r.HostID]
		g.Total = int(r.Total)
		g.Groups = append(g.Groups, MCPHostGroup{ID: r.ID, Name: r.Name})
		out[r.HostID] = g
	}
	return out, nil
}

// UpdateSummary counts pending updates, optionally within a host group.
func (s *MCPInventoryStore) UpdateSummary(ctx context.Context, groupID string) (MCPUpdateSummary, error) {
	r, err := s.db.DB(ctx).Queries.GetMCPUpdateSummary(ctx, groupID)
	if err != nil {
		return MCPUpdateSummary{}, err
	}
	return MCPUpdateSummary{Hosts: r.Hosts, Updates: r.Updates, Security: r.Security, Newest: pgTimePtr(r.Newest)}, nil
}

// HostGroups lists host groups by name with member counts.
func (s *MCPInventoryStore) HostGroups(ctx context.Context, limit, offset int) ([]MCPHostGroup, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHostGroups(ctx, db.ListMCPHostGroupsParams{Lim: safeconv.ClampToInt32(limit), Off: safeconv.ClampToInt32(offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPHostGroup, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHostGroup{ID: r.ID, Name: r.Name, Hosts: r.Hosts})
	}
	return out, nil
}

// HostGroupCount counts all host groups.
func (s *MCPInventoryStore) HostGroupCount(ctx context.Context) (int, error) {
	n, err := s.db.DB(ctx).Queries.CountMCPHostGroups(ctx)
	return int(n), err
}

// HostRepositoryCount counts a host's repositories.
func (s *MCPInventoryStore) HostRepositoryCount(ctx context.Context, hostID string) (int, error) {
	n, err := s.db.DB(ctx).Queries.CountMCPHostRepositories(ctx, hostID)
	return int(n), err
}

// HostExists reports whether a host exists.
func (s *MCPInventoryStore) HostExists(ctx context.Context, id string) (bool, error) {
	return s.db.DB(ctx).Queries.MCPHostExists(ctx, id)
}

// HostRepositories lists a host's repositories by name.
func (s *MCPInventoryStore) HostRepositories(ctx context.Context, hostID string, limit, offset int) ([]MCPHostRepository, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHostRepositories(ctx, db.ListMCPHostRepositoriesParams{HostID: hostID, Lim: safeconv.ClampToInt32(limit), Off: safeconv.ClampToInt32(offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPHostRepository, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHostRepository{ID: r.ID, Name: r.Name, Distribution: r.Distribution, Type: r.RepoType, Enabled: r.IsEnabled, Secure: r.IsSecure, LastChecked: pgTime(r.LastChecked)})
	}
	return out, nil
}

// HostPackages lists a host's packages by name; with UpdatesOnly, security updates come first.
func (s *MCPInventoryStore) HostPackages(ctx context.Context, hostID string, f MCPPackageFilter) ([]MCPHostPackage, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHostPackages(ctx, db.ListMCPHostPackagesParams{HostID: hostID, UpdatesOnly: f.UpdatesOnly, SecurityOnly: f.SecurityOnly, Search: likeEscaper.Replace(f.Search), Lim: safeconv.ClampToInt32(f.Limit), Off: safeconv.ClampToInt32(f.Offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPHostPackage, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHostPackage{Name: r.Name, Installed: r.CurrentVersion, Available: r.AvailableVersion, NeedsUpdate: r.NeedsUpdate, Security: r.IsSecurityUpdate, LastChecked: pgTime(r.LastChecked)})
	}
	return out, nil
}

// HostPackageCounts counts the packages HostPackages pages through with the same filter, and the security updates among them.
func (s *MCPInventoryStore) HostPackageCounts(ctx context.Context, hostID string, f MCPPackageFilter) (total, security int, err error) {
	r, err := s.db.DB(ctx).Queries.CountMCPHostPackages(ctx, db.CountMCPHostPackagesParams{HostID: hostID, UpdatesOnly: f.UpdatesOnly, SecurityOnly: f.SecurityOnly, Search: likeEscaper.Replace(f.Search)})
	return int(r.Total), int(r.Security), err
}

// FindPackages returns the IDs of the packages with this exact name or, with contains, of up to limit packages whose name contains it.
func (s *MCPInventoryStore) FindPackages(ctx context.Context, name string, contains bool, limit int) ([]string, error) {
	if !contains {
		return s.db.DB(ctx).Queries.FindMCPPackage(ctx, name)
	}
	return s.db.DB(ctx).Queries.FindMCPPackages(ctx, db.FindMCPPackagesParams{Search: likeEscaper.Replace(name), Lim: safeconv.ClampToInt32(limit)})
}

// PackageHosts lists the packages on hosts by host name.
func (s *MCPInventoryStore) PackageHosts(ctx context.Context, f MCPPackageHostFilter) ([]MCPPackageHost, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPPackageHosts(ctx, db.ListMCPPackageHostsParams{PackageIds: orEmpty(f.PackageIDs), NeedsUpdate: f.NeedsUpdate, SecurityOnly: f.SecurityOnly, GroupID: f.GroupID, Lim: safeconv.ClampToInt32(f.Limit), Off: safeconv.ClampToInt32(f.Offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPPackageHost, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPPackageHost{
			Host:    MCPHost{ID: r.ID, Name: r.FriendlyName, Hostname: r.Hostname, OSType: r.OsType, OSVersion: r.OsVersion, LastUpdate: pgTime(r.LastUpdate), Status: r.Status},
			Package: MCPHostPackage{Name: r.Name, Installed: r.CurrentVersion, Available: r.AvailableVersion, NeedsUpdate: r.NeedsUpdate, Security: r.IsSecurityUpdate},
		})
	}
	return out, nil
}

// PackageHostTotals counts what PackageHosts pages through with the same filter.
func (s *MCPInventoryStore) PackageHostTotals(ctx context.Context, f MCPPackageHostFilter) (MCPPackageHostTotals, error) {
	r, err := s.db.DB(ctx).Queries.CountMCPPackageHosts(ctx, db.CountMCPPackageHostsParams{PackageIds: orEmpty(f.PackageIDs), NeedsUpdate: f.NeedsUpdate, SecurityOnly: f.SecurityOnly, GroupID: f.GroupID, StaleBefore: pgtime.From(f.StaleBefore)})
	return MCPPackageHostTotals{Total: int(r.Total), Hosts: int(r.Hosts), Stale: int(r.Stale)}, err
}

func optionalTime(t *time.Time) pgtype.Timestamp {
	if t == nil {
		return pgtype.Timestamp{}
	}
	return pgtime.From(*t)
}

// PatchRuns lists patch runs, newest first.
func (s *MCPInventoryStore) PatchRuns(ctx context.Context, f MCPRunFilter) ([]MCPPatchRun, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPPatchRuns(ctx, db.ListMCPPatchRunsParams{HostID: f.HostID, GroupID: f.GroupID, Statuses: orEmpty(f.Statuses), DryRun: f.DryRun,
		Since: optionalTime(f.Since), Until: optionalTime(f.Until), Lim: safeconv.ClampToInt32(f.Limit), Off: safeconv.ClampToInt32(f.Offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPPatchRun, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPPatchRun{ID: r.ID, HostID: r.HostID, HostName: r.FriendlyName, Hostname: r.Hostname, PatchType: r.PatchType, Status: r.Status, DryRun: r.DryRun,
			CreatedAt: pgTime(r.CreatedAt), ScheduledAt: pgTimePtr(r.ScheduledAt), StartedAt: pgTimePtr(r.StartedAt), CompletedAt: pgTimePtr(r.CompletedAt),
			RebootRequired: r.RebootRequired, FailureCause: r.FailureCause, FailureEvidence: r.FailureEvidence, RequestedBy: r.RequestedBy, ApprovedBy: r.ApprovedBy,
			APICredential: r.ApiCredential, UsedWithoutApproval: r.UsedWithoutApproval})
	}
	return out, nil
}

// PatchRunCount counts the runs PatchRuns pages through with the same filter.
func (s *MCPInventoryStore) PatchRunCount(ctx context.Context, f MCPRunFilter) (int, error) {
	n, err := s.db.DB(ctx).Queries.CountMCPPatchRuns(ctx, db.CountMCPPatchRunsParams{HostID: f.HostID, GroupID: f.GroupID, Statuses: orEmpty(f.Statuses), DryRun: f.DryRun, Since: optionalTime(f.Since), Until: optionalTime(f.Until)})
	return int(n), err
}
