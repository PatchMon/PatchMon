package store

import (
	"context"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/safeconv"
)

// MCPInventoryStore provides the paginated inventory reads behind the MCP tools via sqlc.
type MCPInventoryStore struct {
	db database.DBProvider
}

// NewMCPInventoryStore creates a new MCP inventory store.
func NewMCPInventoryStore(db database.DBProvider) *MCPInventoryStore {
	return &MCPInventoryStore{db: db}
}

// MCPHostFilter narrows an MCP host listing; empty fields do not filter.
type MCPHostFilter struct {
	Search  string
	OSType  string
	GroupID string
	Limit   int
	Offset  int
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

// Hosts lists hosts by name; Search matches name or hostname as literal text.
func (s *MCPInventoryStore) Hosts(ctx context.Context, f MCPHostFilter) ([]models.Host, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHosts(ctx, db.ListMCPHostsParams{
		Search: likeEscaper.Replace(f.Search), OsType: f.OSType, GroupID: f.GroupID,
		Lim: safeconv.ClampToInt32(f.Limit), Off: safeconv.ClampToInt32(f.Offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]models.Host, 0, len(rows))
	for _, r := range rows {
		out = append(out, models.Host{ID: r.ID, FriendlyName: r.FriendlyName, Hostname: r.Hostname, OSType: r.OsType, OSVersion: r.OsVersion, LastUpdate: pgTime(r.LastUpdate), Status: r.Status})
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

// HostPackages lists a host's packages by name, or only those needing an update.
func (s *MCPInventoryStore) HostPackages(ctx context.Context, hostID string, updatesOnly bool, limit, offset int) ([]MCPHostPackage, error) {
	rows, err := s.db.DB(ctx).Queries.ListMCPHostPackages(ctx, db.ListMCPHostPackagesParams{HostID: hostID, UpdatesOnly: updatesOnly, Lim: safeconv.ClampToInt32(limit), Off: safeconv.ClampToInt32(offset)})
	if err != nil {
		return nil, err
	}
	out := make([]MCPHostPackage, 0, len(rows))
	for _, r := range rows {
		out = append(out, MCPHostPackage{Name: r.Name, Installed: r.CurrentVersion, Available: r.AvailableVersion, NeedsUpdate: r.NeedsUpdate, Security: r.IsSecurityUpdate, LastChecked: pgTime(r.LastChecked)})
	}
	return out, nil
}
