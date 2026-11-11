package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) filteredHosts(ctx context.Context, in pageInput, limit int) ([]models.Host, error) {
	if len(in.Search) > 200 || len(in.OS) > 100 || len(in.GroupID) > 100 {
		return nil, errors.New("invalid host filter")
	}
	// Treat wildcard characters as literal text, not SQL LIKE syntax.
	search := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(in.Search)
	rows, err := s.db.DB(ctx).Raw(ctx, `SELECT h.id,h.friendly_name,h.hostname,h.os_type,h.os_version,h.last_update,h.status FROM hosts h WHERE ($1='' OR h.friendly_name ILIKE '%'||$1||'%' OR h.hostname ILIKE '%'||$1||'%') AND ($2='' OR h.os_type=$2) AND ($3='' OR EXISTS(SELECT 1 FROM host_group_memberships g WHERE g.host_id=h.id AND g.host_group_id=$3)) ORDER BY h.friendly_name,h.id LIMIT $4 OFFSET $5`, search, in.OS, in.GroupID, limit, in.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Host{}
	for rows.Next() {
		var h models.Host
		if err := rows.Scan(&h.ID, &h.FriendlyName, &h.Hostname, &h.OSType, &h.OSVersion, &h.LastUpdate, &h.Status); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
func (s *Server) addInventoryTools(server *mcp.Server, check func(context.Context, string, ...string) error, annotations *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "summarize_updates", Description: "Count agent-reported pending package updates across the fleet, optionally within a host group. Counts are host-package pairs, not unique packages. No scan is started.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		GroupID string `json:"group_id,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "summarize_updates", HostsRead, PackagesRead); err != nil {
			return nil, nil, err
		}
		if len(in.GroupID) > 100 {
			return nil, nil, errors.New("invalid group filter")
		}
		var hosts, updates, security int64
		var last *time.Time
		err := s.db.DB(ctx).RawQueryRow(ctx, `SELECT count(DISTINCT hp.host_id),count(*),count(*) FILTER(WHERE hp.is_security_update),max(hp.last_checked) FROM host_packages hp WHERE hp.needs_update AND ($1='' OR EXISTS(SELECT 1 FROM host_group_memberships g WHERE g.host_id=hp.host_id AND g.host_group_id=$1))`, in.GroupID).Scan(&hosts, &updates, &security, &last)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve update summary")
		}
		return nil, map[string]any{"hosts_with_updates": hosts, "pending_updates": updates, "security_updates": security, "newest_package_check": last, "group_id": in.GroupID}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "list_host_groups", Description: "List host group names and member counts with pagination.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Limit  int `json:"limit,omitempty"`
		Offset int `json:"offset,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_host_groups", HostsRead); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		rows, err := s.db.DB(ctx).Raw(ctx, `SELECT g.id,g.name,count(m.host_id) FROM host_groups g LEFT JOIN host_group_memberships m ON m.host_group_id=g.id GROUP BY g.id,g.name ORDER BY g.name,g.id LIMIT $1 OFFSET $2`, limit, in.Offset)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve groups")
		}
		defer rows.Close()
		type group struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Hosts int64  `json:"host_count"`
		}
		out := []group{}
		for rows.Next() {
			var g group
			if err := rows.Scan(&g.ID, &g.Name, &g.Hosts); err != nil {
				return nil, nil, errors.New("unable to retrieve groups")
			}
			out = append(out, g)
		}
		if rows.Err() != nil {
			return nil, nil, errors.New("unable to retrieve groups")
		}
		return nil, map[string]any{"groups": out, "limit": limit, "offset": in.Offset}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "list_host_repositories", Description: "List reported repository names, distribution, type, enabled and security status for a host. URLs and free-text descriptions are omitted because they can contain credentials.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in packagesInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_host_repositories", HostsRead, RepositoriesRead); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		var exists bool
		if err := s.db.DB(ctx).RawQueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM hosts WHERE id=$1)`, in.HostID).Scan(&exists); err != nil || !exists {
			return nil, nil, errors.New("host not found")
		}
		rows, err := s.db.DB(ctx).Raw(ctx, `SELECT r.id,r.name,r.distribution,r.repo_type,hr.is_enabled,r.is_secure,hr.last_checked FROM host_repositories hr JOIN repositories r ON r.id=hr.repository_id WHERE hr.host_id=$1 ORDER BY r.name,r.id LIMIT $2 OFFSET $3`, in.HostID, limit, in.Offset)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve repositories")
		}
		defer rows.Close()
		type repo struct {
			ID           string    `json:"id"`
			Name         string    `json:"name"`
			Distribution string    `json:"distribution"`
			Type         string    `json:"type"`
			Enabled      bool      `json:"enabled"`
			Secure       bool      `json:"secure"`
			LastChecked  time.Time `json:"last_checked"`
		}
		out := []repo{}
		for rows.Next() {
			var v repo
			if err := rows.Scan(&v.ID, &v.Name, &v.Distribution, &v.Type, &v.Enabled, &v.Secure, &v.LastChecked); err != nil {
				return nil, nil, errors.New("unable to retrieve repositories")
			}
			out = append(out, v)
		}
		if rows.Err() != nil {
			return nil, nil, errors.New("unable to retrieve repositories")
		}
		return nil, map[string]any{"repositories": out, "limit": limit, "offset": in.Offset}, nil
	})
}
