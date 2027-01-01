package mcpserver

import (
	"context"
	"errors"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var errNoHostGroup = errors.New("no host group has this ID; call list_host_groups to get host group IDs")

func (s *Server) knownGroup(ctx context.Context, id string) error {
	if id == "" {
		return nil
	}
	_, err := store.NewHostGroupsStore(s.db).GetByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNoHostGroup
	}
	return err
}

func (s *Server) filteredHosts(ctx context.Context, in pageInput, limit int) ([]models.Host, error) {
	if len(in.Search) > 200 || len(in.OS) > 100 || len(in.GroupID) > 100 {
		return nil, errors.New("invalid host filter")
	}
	if err := s.knownGroup(ctx, in.GroupID); err != nil {
		return nil, err
	}
	return store.NewMCPInventoryStore(s.db).Hosts(ctx, store.MCPHostFilter{Search: in.Search, OSType: in.OS, GroupID: in.GroupID, Limit: limit, Offset: in.Offset})
}
func (s *Server) addInventoryTools(server *mcp.Server, check func(context.Context, string) error, annotations *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "summarize_updates", Description: "Count agent-reported pending package updates across the fleet, optionally within a host group. Counts are host-package pairs, not unique packages. No scan is started.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		GroupID string `json:"group_id,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "summarize_updates"); err != nil {
			return nil, nil, err
		}
		if len(in.GroupID) > 100 {
			return nil, nil, errors.New("invalid group filter")
		}
		if err := s.knownGroup(ctx, in.GroupID); errors.Is(err, errNoHostGroup) {
			return nil, nil, err
		} else if err != nil {
			return nil, nil, errors.New("unable to retrieve update summary")
		}
		sum, err := store.NewMCPInventoryStore(s.db).UpdateSummary(ctx, in.GroupID)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve update summary")
		}
		return nil, map[string]any{"hosts_with_updates": sum.Hosts, "pending_updates": sum.Updates, "security_updates": sum.Security, "newest_package_check": sum.Newest, "group_id": in.GroupID}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "list_host_groups", Description: "List host group IDs, names and member counts with pagination." + hostDataNote, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in struct {
		Limit  int `json:"limit,omitempty"`
		Offset int `json:"offset,omitempty"`
	}) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_host_groups"); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		out, err := store.NewMCPInventoryStore(s.db).HostGroups(ctx, limit, in.Offset)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve groups")
		}
		groups := []map[string]any{}
		for _, g := range out {
			groups = append(groups, map[string]any{"id": g.ID, "host_count": g.Hosts, "untrusted": map[string]any{"name": clean(g.Name, capName)}})
		}
		return nil, withNotice(map[string]any{"groups": groups, "limit": limit, "offset": in.Offset}), nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "list_host_repositories", Description: "List reported repository names, distribution, type, enabled and security status for a host. URLs and free-text descriptions are omitted because they can contain credentials." + hostDataNote, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in packagesInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_host_repositories"); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		inventory := store.NewMCPInventoryStore(s.db)
		if exists, err := inventory.HostExists(ctx, in.HostID); err != nil || !exists {
			return nil, nil, errors.New("host not found")
		}
		out, err := inventory.HostRepositories(ctx, in.HostID, limit, in.Offset)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve repositories")
		}
		repos := []map[string]any{}
		for _, repo := range out {
			repos = append(repos, map[string]any{"id": repo.ID, "enabled": repo.Enabled, "secure": repo.Secure, "last_checked": repo.LastChecked, "untrusted": map[string]any{"name": clean(repo.Name, capName), "distribution": clean(repo.Distribution, capName), "type": clean(repo.Type, capOS)}})
		}
		return nil, withNotice(map[string]any{"repositories": repos, "limit": limit, "offset": in.Offset}), nil
	})
}
