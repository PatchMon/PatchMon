package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ory/fosite"
)

type pageInput struct {
	Search  string `json:"search,omitempty" jsonschema:"Case-insensitive text in host name or hostname"`
	OS      string `json:"os,omitempty" jsonschema:"Exact OS type filter"`
	GroupID string `json:"group_id,omitempty" jsonschema:"Host group UUID filter"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset  int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}
type hostInput struct {
	HostID string `json:"host_id" jsonschema:"PatchMon host UUID"`
}
type packagesInput struct {
	HostID string `json:"host_id"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}
type hostView struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Hostname       *string   `json:"hostname"`
	OS             string    `json:"os"`
	OSVersion      string    `json:"os_version"`
	LastReport     time.Time `json:"last_report"`
	Status         string    `json:"status"`
	ReportingState string    `json:"reporting_state"`
}

func hostDTO(h models.Host, interval int) hostView {
	now := time.Now()
	state := "reporting"
	if h.LastUpdate.Before(now.Add(-time.Duration(interval) * time.Minute)) {
		state = "overdue"
	}
	if h.LastUpdate.Before(store.StaleCutoff(now, interval)) {
		state = "stale"
	}
	return hostView{h.ID, h.FriendlyName, h.Hostname, h.OSType, h.OSVersion, h.LastUpdate, h.Status, state}
}
func page(limit, offset int) (int, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 || offset < 0 || offset > 1000000 {
		return 0, errors.New("invalid pagination")
	}
	return limit, nil
}
func (s *Server) MCP(w http.ResponseWriter, r *http.Request) {
	// Browser cookies cannot authenticate MCP requests. Tokens are bound to the
	// resolved tenant's exact resource URL and to a currently enabled account.
	raw := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if raw == "" || raw == r.Header.Get("Authorization") {
		s.challenge(w, r)
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	_, ar, err := p.IntrospectToken(r.Context(), raw, fosite.AccessToken, &fosite.DefaultSession{})
	if err != nil || !ar.GetGrantedAudience().Has(st.resource) {
		s.challenge(w, r)
		return
	}
	userID := ar.GetSession().GetSubject()
	granted := []string(ar.GetGrantedScopes())
	if _, err = authorize(r.Context(), s.db, userID, granted); err != nil {
		s.challenge(w, r)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.issuer(r.Context()) {
		fail(w, 403, "invalid_origin")
		return
	}
	if _, err := st.exec(r.Context(), `DELETE FROM mcp_oauth_activity WHERE created_at<now()-interval '30 days'`); err != nil {
		fail(w, 500, "server_error")
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "patchmon", Version: "0.1.0"}, nil)
	check := func(ctx context.Context, tool string, required ...string) error {
		_, err := authorize(ctx, s.db, userID, granted, required...)
		if _, auditErr := s.db.DB(ctx).Exec(ctx, `INSERT INTO mcp_oauth_activity(user_id,client_id,tool,allowed) VALUES($1,$2,$3,$4)`, userID, ar.GetClient().GetID(), tool, err == nil); auditErr != nil {
			return errors.New("unable to record MCP access")
		}
		if _, usedErr := s.db.DB(ctx).Exec(ctx, `UPDATE mcp_oauth_grants SET last_used_at=now() WHERE id=$1`, ar.GetID()); usedErr != nil {
			return errors.New("unable to record MCP access")
		}
		s.log.Info("MCP tool call", "user_id", userID, "client_id", ar.GetClient().GetID(), "tool", tool, "allowed", err == nil, "resource", st.resource)
		return err
	}
	hosts := store.NewHostsStore(s.db)
	interval := store.NewDashboardStore(s.db).UpdateIntervalMinutesOrDefault(r.Context())
	if interval <= 0 {
		interval = store.DefaultUpdateIntervalMinutes
	}
	annotations := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)}
	// Tools are advertised consistently; calls always enforce both scope and role.
	mcp.AddTool(server, &mcp.Tool{Name: "list_hosts", Description: "List reported host inventory and reporting status. Data reflects the last agent report, not a live probe.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in pageInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_hosts", HostsRead); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		list, err := s.filteredHosts(ctx, in, limit)
		if err != nil {
			return nil, nil, errors.New("unable to retrieve hosts")
		}
		out := []hostView{}
		for _, h := range list {
			out = append(out, hostDTO(h, interval))
		}
		return nil, map[string]any{"hosts": out, "offset": in.Offset, "limit": limit}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_host", Description: "Read a host's recorded details and reporting status.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in hostInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "get_host", HostsRead); err != nil {
			return nil, nil, err
		}
		h, err := hosts.GetByID(ctx, in.HostID)
		if err != nil || h == nil {
			return nil, nil, errors.New("host not found")
		}
		return nil, hostDTO(*h, interval), nil
	})
	for _, name := range []string{"list_host_packages", "list_host_updates"} {
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: "Read paginated package inventory from the last agent report. Update and security flags are agent-reported; no scan or installation is triggered.", Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in packagesInput) (*mcp.CallToolResult, any, error) {
			if err := check(ctx, name, HostsRead, PackagesRead); err != nil {
				return nil, nil, err
			}
			limit, err := page(in.Limit, in.Offset)
			if err != nil {
				return nil, nil, err
			}
			if h, err := hosts.GetByID(ctx, in.HostID); err != nil || h == nil {
				return nil, nil, errors.New("host not found")
			}
			rows, err := s.db.DB(ctx).Raw(ctx, `SELECT p.name,hp.current_version,hp.available_version,hp.needs_update,hp.is_security_update,hp.last_checked FROM host_packages hp JOIN packages p ON p.id=hp.package_id WHERE hp.host_id=$1 AND (NOT $2 OR hp.needs_update) ORDER BY p.name,hp.id LIMIT $3 OFFSET $4`, in.HostID, name == "list_host_updates", limit, in.Offset)
			if err != nil {
				return nil, nil, errors.New("unable to retrieve packages")
			}
			defer rows.Close()
			type pkg struct {
				Name        string    `json:"name"`
				Installed   string    `json:"installed_version"`
				Available   *string   `json:"available_version"`
				NeedsUpdate bool      `json:"needs_update"`
				Security    bool      `json:"is_security_update"`
				LastChecked time.Time `json:"last_checked"`
			}
			out := []pkg{}
			for rows.Next() {
				var v pkg
				if err := rows.Scan(&v.Name, &v.Installed, &v.Available, &v.NeedsUpdate, &v.Security, &v.LastChecked); err != nil {
					return nil, nil, errors.New("unable to retrieve packages")
				}
				out = append(out, v)
			}
			if rows.Err() != nil {
				return nil, nil, errors.New("unable to retrieve packages")
			}
			return nil, map[string]any{"packages": out, "offset": in.Offset, "limit": limit}, nil
		})
	}
	s.addInventoryTools(server, check, annotations)
	s.addPatchTools(server, check, userID, ar.GetClient().GetID(), ar.GetID())
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
}
func boolPtr(v bool) *bool { return &v }
