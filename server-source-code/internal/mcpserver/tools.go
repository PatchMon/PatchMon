package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ory/fosite"
)

type pageInput struct {
	Search  string `json:"search,omitempty" jsonschema:"Case-insensitive text in host name or hostname"`
	OS      string `json:"os,omitempty" jsonschema:"Exact OS type filter, such as Debian GNU/Linux. Proxmox hosts have their own types: Proxmox VE, Proxmox Backup Server and Proxmox Mail Gateway"`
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
type hostReported struct {
	Name      string  `json:"name"`
	Hostname  *string `json:"hostname"`
	OS        string  `json:"os"`
	OSVersion string  `json:"os_version"`
}
type hostView struct {
	ID             string       `json:"id"`
	LastReport     time.Time    `json:"last_report"`
	Status         string       `json:"status"`
	ReportingState string       `json:"reporting_state"`
	Untrusted      hostReported `json:"untrusted"`
}
type packageReported struct {
	Name      string  `json:"name"`
	Installed string  `json:"installed_version"`
	Available *string `json:"available_version"`
}
type packageView struct {
	NeedsUpdate bool            `json:"needs_update"`
	Security    bool            `json:"is_security_update"`
	LastChecked time.Time       `json:"last_checked"`
	Untrusted   packageReported `json:"untrusted"`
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
	return hostView{ID: h.ID, LastReport: h.LastUpdate, Status: h.Status, ReportingState: state, Untrusted: hostReported{Name: clean(h.FriendlyName, capName), Hostname: cleanPtr(h.Hostname, capName), OS: clean(h.OSType, capOS), OSVersion: clean(h.OSVersion, capOS)}}
}
func packageDTO(p store.MCPHostPackage) packageView {
	return packageView{NeedsUpdate: p.NeedsUpdate, Security: p.Security, LastChecked: p.LastChecked, Untrusted: packageReported{Name: clean(p.Name, capName), Installed: clean(p.Installed, capVersion), Available: cleanPtr(p.Available, capVersion)}}
}
func withNotice(out map[string]any) map[string]any {
	out["untrusted_notice"] = untrustedNotice
	return out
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

type rpcCall struct {
	Method string `json:"method"`
	Params struct {
		Name string `json:"name"`
	} `json:"params"`
}

func toolCalls(body []byte) []string {
	body = bytes.TrimSpace(body)
	var calls []rpcCall
	if len(body) > 0 && body[0] == '[' {
		if json.Unmarshal(body, &calls) != nil {
			return nil
		}
	} else {
		var one rpcCall
		if json.Unmarshal(body, &one) != nil {
			return nil
		}
		calls = []rpcCall{one}
	}
	var names []string
	for _, c := range calls {
		if c.Method == "tools/call" {
			names = append(names, c.Params.Name)
		}
	}
	return names
}

func stepUpScopes(tools, granted []string, perms db.RolePermission, settings ContextSettings) []string {
	var needed []string
	for _, tool := range tools {
		required, ok := toolScopes[tool]
		if !ok {
			continue
		}
		missing := missingScopes(granted, required)
		if len(missing) == 0 {
			continue
		}
		if allowed, _ := grantableScopes(perms, settings, missing); len(allowed) != len(missing) {
			continue
		}
		needed = append(needed, required...)
	}
	if len(needed) == 0 {
		return nil
	}
	var out []string
	for _, scope := range scopes {
		if slices.Contains(needed, scope) || slices.Contains(granted, scope) {
			out = append(out, scope)
		}
	}
	return out
}

func (s *Server) MCP(w http.ResponseWriter, r *http.Request) {
	scheme, raw, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || raw == "" {
		s.challenge(w, r, false)
		return
	}
	if len(raw) > maxCredentialLength {
		s.challenge(w, r, true)
		return
	}
	st := s.storage(r)
	p := s.provider(st)
	// IntrospectToken also resolves refresh tokens; the returned use is what restricts this to access tokens.
	use, ar, err := p.IntrospectToken(r.Context(), raw, fosite.AccessToken, &fosite.DefaultSession{})
	if ue := (unavailableError{}); errors.As(err, &ue) {
		unavailable(w, ue)
		return
	}
	if err != nil || use != fosite.AccessToken || !ar.GetGrantedAudience().Has(st.resource) {
		s.challenge(w, r, true)
		return
	}
	userID := ar.GetSession().GetSubject()
	granted := []string(ar.GetGrantedScopes())
	_, perms, err := userPermissions(r.Context(), st.q(r.Context()), userID)
	if ue := (unavailableError{}); errors.As(err, &ue) {
		unavailable(w, ue)
		return
	}
	if err != nil {
		s.challenge(w, r, true)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.issuer(r.Context()) {
		fail(w, 403, "invalid_origin")
		return
	}
	settings, err := s.contextSettings(r.Context())
	if err != nil {
		fail(w, 500, "server_error")
		return
	}
	body, ok := readCall(w, r)
	if !ok {
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if needed := stepUpScopes(toolCalls(body), granted, perms, settings); len(needed) > 0 {
		s.insufficientScope(w, r, needed)
		return
	}
	s.purge(r.Context())
	server := mcp.NewServer(&mcp.Implementation{Name: "patchmon", Version: "0.1.0"}, nil)
	server.AddReceivingMiddleware(s.containPanics(caller{userID: userID, clientID: ar.GetClient().GetID()}))
	check := func(ctx context.Context, tool string) error {
		required, ok := toolScopes[tool]
		err := errDenied
		if ok {
			_, err = authorize(ctx, s.db, userID, granted, required...)
			if err == nil && slices.Contains(required, PatchingWrite) && !settings.PatchingWrite {
				err = errDenied
			}
		}
		oauth := store.NewMCPOAuthStore(s.db).Conn(ctx)
		if auditErr := oauth.RecordActivity(ctx, userID, ar.GetClient().GetID(), tool, err == nil); auditErr != nil {
			return errors.New("unable to record MCP access")
		}
		if usedErr := oauth.TouchGrant(ctx, ar.GetID()); usedErr != nil {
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
	mcp.AddTool(server, &mcp.Tool{Name: "list_hosts", Description: "List reported host inventory and reporting status. Data reflects the last agent report, not a live probe." + hostDataNote, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in pageInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "list_hosts"); err != nil {
			return nil, nil, err
		}
		limit, err := page(in.Limit, in.Offset)
		if err != nil {
			return nil, nil, err
		}
		list, err := s.filteredHosts(ctx, in, limit)
		if errors.Is(err, errNoHostGroup) {
			return nil, nil, err
		}
		if err != nil {
			return nil, nil, errors.New("unable to retrieve hosts")
		}
		out := []hostView{}
		for _, h := range list {
			out = append(out, hostDTO(h, interval))
		}
		return nil, withNotice(map[string]any{"hosts": out, "offset": in.Offset, "limit": limit}), nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_host", Description: "Read a host's recorded details and reporting status." + hostDataNote, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in hostInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "get_host"); err != nil {
			return nil, nil, err
		}
		h, err := hosts.GetByID(ctx, in.HostID)
		if err != nil || h == nil {
			return nil, nil, errors.New("host not found")
		}
		return nil, withNotice(map[string]any{"host": hostDTO(*h, interval)}), nil
	})
	for _, name := range []string{"list_host_packages", "list_host_updates"} {
		mcp.AddTool(server, &mcp.Tool{Name: name, Description: "Read paginated package inventory from the last agent report. Update and security flags are agent-reported; no scan or installation is triggered." + hostDataNote, Annotations: annotations}, func(ctx context.Context, _ *mcp.CallToolRequest, in packagesInput) (*mcp.CallToolResult, any, error) {
			if err := check(ctx, name); err != nil {
				return nil, nil, err
			}
			limit, err := page(in.Limit, in.Offset)
			if err != nil {
				return nil, nil, err
			}
			if h, err := hosts.GetByID(ctx, in.HostID); err != nil || h == nil {
				return nil, nil, errors.New("host not found")
			}
			list, err := store.NewMCPInventoryStore(s.db).HostPackages(ctx, in.HostID, name == "list_host_updates", limit, in.Offset)
			if err != nil {
				return nil, nil, errors.New("unable to retrieve packages")
			}
			out := []packageView{}
			for _, p := range list {
				out = append(out, packageDTO(p))
			}
			return nil, withNotice(map[string]any{"packages": out, "offset": in.Offset, "limit": limit}), nil
		})
	}
	s.addInventoryTools(server, check, annotations)
	s.addPatchTools(server, check, userID, ar.GetClient().GetID(), ar.GetID(), settings.PatchingWrite)
	mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}).ServeHTTP(w, r)
}
func boolPtr(v bool) *bool { return &v }
