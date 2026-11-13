package mcpserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func (f *fixture) callWithArgs(token, tool string, args map[string]any) *httptest.ResponseRecorder {
	f.t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
	if err != nil {
		f.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2025-11-25")
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}

func TestPackageInventoryFilteringAndPagination(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	primary := &models.Host{FriendlyName: "Inventory fixture", OSType: "Linux", ApiID: uuid.NewString(), ApiKey: "never-return-this-key"}
	other := &models.Host{FriendlyName: "Other host", OSType: "Linux", ApiID: uuid.NewString(), ApiKey: "other-secret"}
	for _, h := range []*models.Host{primary, other} {
		if err := store.NewHostsStore(f.db).Create(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	prefix := uuid.NewString()
	for _, item := range []struct {
		name, host       string
		available        any
		update, security bool
	}{
		{prefix + "-a-current", primary.ID, nil, false, false},
		{prefix + "-b-update", primary.ID, "2.0", true, false},
		{prefix + "-c-security", primary.ID, "3.0", true, true},
		{prefix + "-d-other-host", other.ID, "9.0", true, true},
	} {
		id := uuid.NewString()
		if _, err := f.db.Exec(ctx, `INSERT INTO packages(id,name,updated_at) VALUES($1,$2,now())`, id, item.name); err != nil {
			t.Fatal(err)
		}
		if _, err := f.db.Exec(ctx, `INSERT INTO host_packages(id,host_id,package_id,current_version,available_version,needs_update,is_security_update) VALUES($1,$2,$3,'1.0',$4,$5,$6)`, uuid.NewString(), item.host, id, item.available, item.update, item.security); err != nil {
			t.Fatal(err)
		}
	}
	token := f.token(f.authorizeQuery())
	for _, tc := range []struct {
		name, tool    string
		limit, offset int
		want          []string
	}{
		{"all packages", "list_host_packages", 0, 0, []string{"a-current", "b-update", "c-security"}},
		{"pending only", "list_host_updates", 0, 0, []string{"b-update", "c-security"}},
		{"inventory page", "list_host_packages", 1, 1, []string{"b-update"}},
		{"updates page", "list_host_updates", 1, 1, []string{"c-security"}},
		{"past last page", "list_host_updates", 1, 2, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := f.callWithArgs(token, tc.tool, map[string]any{"host_id": primary.ID, "limit": tc.limit, "offset": tc.offset})
			var response struct {
				Result struct {
					IsError bool `json:"isError"`
					Data    struct {
						Packages []struct {
							Untrusted struct {
								Name      string  `json:"name"`
								Installed string  `json:"installed_version"`
								Available *string `json:"available_version"`
							} `json:"untrusted"`
							Security    bool `json:"is_security_update"`
							NeedsUpdate bool `json:"needs_update"`
						} `json:"packages"`
						Offset int `json:"offset"`
						Limit  int `json:"limit"`
					} `json:"structuredContent"`
				} `json:"result"`
			}
			if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			data := response.Result.Data
			if out.Code != 200 || response.Result.IsError || len(data.Packages) != len(tc.want) {
				t.Fatalf("unexpected tool result: %s", out.Body.String())
			}
			for i, p := range data.Packages {
				if p.Untrusted.Name != prefix+"-"+tc.want[i] || p.Untrusted.Installed != "1.0" {
					t.Fatalf("wrong package: %+v", p)
				}
				if strings.HasSuffix(p.Untrusted.Name, "a-current") {
					if p.Untrusted.Available != nil || p.NeedsUpdate {
						t.Fatalf("current package changed: %+v", p)
					}
				} else if p.Untrusted.Available == nil || !p.NeedsUpdate {
					t.Fatalf("missing update: %+v", p)
				}
				if p.Security != strings.HasSuffix(p.Untrusted.Name, "c-security") {
					t.Fatalf("wrong security flag: %+v", p)
				}
			}
			limit := tc.limit
			if limit == 0 {
				limit = 50
			}
			if data.Offset != tc.offset || data.Limit != limit {
				t.Fatalf("wrong pagination: %+v", data)
			}
		})
	}
	for _, args := range []map[string]any{{"host_id": primary.ID, "limit": 101}, {"host_id": primary.ID, "offset": -1}, {"host_id": uuid.NewString()}} {
		out := f.callWithArgs(token, "list_host_packages", args)
		if !strings.Contains(out.Body.String(), `"isError":true`) {
			t.Fatalf("invalid arguments accepted: %s", out.Body.String())
		}
	}
	// A role downgrade must take effect without replacing the existing token.
	role := "mcp-inventory-" + uuid.NewString()
	if _, err := f.db.Exec(ctx, `INSERT INTO role_permissions(id,role,can_view_hosts,can_view_packages,updated_at) VALUES($1,$2,true,false,now())`, uuid.NewString(), role); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, f.user, role); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"list_host_packages", "list_host_updates"} {
		out := f.callWithArgs(token, tool, map[string]any{"host_id": primary.ID})
		if !strings.Contains(out.Body.String(), `"isError":true`) || !strings.Contains(out.Body.String(), "access denied") {
			t.Fatalf("role downgrade ignored: %s", out.Body.String())
		}
	}
	out := f.callWithArgs(token, "get_host", map[string]any{"host_id": primary.ID})
	if out.Code != 200 || strings.Contains(out.Body.String(), `"isError":true`) || !strings.Contains(out.Body.String(), primary.ID) {
		t.Fatalf("host permission lost: %s", out.Body.String())
	}
	if strings.Contains(out.Body.String(), "never-return-this-key") || strings.Contains(out.Body.String(), primary.ApiID) {
		t.Fatal("host credentials exposed")
	}
}
