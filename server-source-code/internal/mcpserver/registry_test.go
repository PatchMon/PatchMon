package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) rpc(token, method, params string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	return out
}

func (f *fixture) listed(token string) []string {
	f.t.Helper()
	var out struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	r := f.rpc(token, "tools/list", "{}")
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 {
		f.t.Fatalf("tools/list: %d %s", r.Code, r.Body.String())
	}
	names := []string{}
	for _, t := range out.Result.Tools {
		names = append(names, t.Name)
	}
	return names
}

func (f *fixture) tokenFor(scopes ...string) string {
	f.t.Helper()
	q := f.authorizeQuery()
	q.Set("scope", strings.Join(scopes, " "))
	return f.token(q)
}

func (f *fixture) setRole(permissions ...string) {
	f.t.Helper()
	role := "mcp-" + uuid.NewString()
	columns, values := "", ""
	for _, p := range permissions {
		columns += "," + p
		values += ",true"
	}
	ctx := context.Background()
	all := []string{"can_view_dashboard", "can_view_hosts", "can_view_packages", "can_view_reports", "can_manage_patching"}
	for _, p := range all {
		if !slices.Contains(permissions, p) {
			columns += "," + p
			values += ",false"
		}
	}
	if _, err := f.db.Exec(ctx, `INSERT INTO role_permissions(id,role,updated_at`+columns+`) VALUES($1,$1,now()`+values+`)`, role); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.db.Exec(ctx, `UPDATE users SET role=$2 WHERE id=$1`, f.user, role); err != nil {
		f.t.Fatal(err)
	}
}

func newToolsFixture(t *testing.T) *patchFixture {
	f := newPatchFixture(t)
	resolver := policy.NewResolver(store.NewPoliciesStore(f.db))
	f.patching.WithReadiness(handler.NewGuestReadiness(f.db, agentregistry.New()))
	f.s.SetPatchExplainer(handler.NewPatchExplainer(f.db, f.patching))
	f.s.SetPolicies(resolver)
	f.s.SetConnectedAgents(fixedAgents{})
	f.token = f.tokenFor(HostsRead, PackagesRead, RepositoriesRead, PatchingRead, PatchingWrite)
	return f
}

type fixedAgents map[string][]string

func (a fixedAgents) GetConnectedApiIDs(scope string) []string { return a[scope] }

func (f *patchFixture) args(tool string) map[string]any {
	switch tool {
	case "get_host", "list_host_packages", "list_host_updates", "list_host_repositories", "explain_host_patching":
		return map[string]any{"host_id": f.host}
	case "find_package":
		return map[string]any{"name": f.names}
	case "preview_selected_updates":
		return map[string]any{"host_id": f.host, "package_names": []string{f.names}}
	case "submit_selected_updates":
		return map[string]any{"preview_id": uuid.NewString()}
	case "get_patch_run":
		return map[string]any{"run_id": uuid.NewString()}
	}
	return map[string]any{}
}

var wantAccess = map[string]struct {
	scopes, permissions []string
}{
	"list_hosts":               {[]string{HostsRead}, []string{"can_view_hosts"}},
	"get_host":                 {[]string{HostsRead}, []string{"can_view_hosts"}},
	"list_host_groups":         {[]string{HostsRead}, []string{"can_view_hosts"}},
	"get_fleet_attention":      {[]string{HostsRead}, []string{"can_view_dashboard", "can_view_hosts"}},
	"list_host_packages":       {[]string{HostsRead, PackagesRead}, []string{"can_view_hosts", "can_view_packages"}},
	"list_host_updates":        {[]string{HostsRead, PackagesRead}, []string{"can_view_hosts", "can_view_packages"}},
	"summarize_updates":        {[]string{HostsRead, PackagesRead}, []string{"can_view_hosts", "can_view_packages"}},
	"find_package":             {[]string{HostsRead, PackagesRead}, []string{"can_view_hosts", "can_view_packages"}},
	"list_host_repositories":   {[]string{HostsRead, RepositoriesRead}, []string{"can_view_hosts", "can_view_packages"}},
	"preview_selected_updates": {[]string{HostsRead, PackagesRead, PatchingRead}, []string{"can_view_hosts", "can_view_packages"}},
	"submit_selected_updates":  {[]string{HostsRead, PackagesRead, PatchingRead, PatchingWrite}, []string{"can_manage_patching", "can_view_hosts", "can_view_packages"}},
	"get_patch_run":            {[]string{HostsRead, PatchingRead}, []string{"can_view_hosts"}},
	"list_patch_runs":          {[]string{HostsRead, PatchingRead}, []string{"can_view_hosts"}},
	"explain_host_patching":    {[]string{HostsRead, PatchingRead}, []string{"can_view_hosts"}},
}

func (t tool) allPermissions() []string {
	out := slices.Clone(t.permissions)
	for _, scope := range t.scopes {
		out = append(out, scopePermissions[scope]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestToolPermissionMatrix(t *testing.T) {
	f := newToolsFixture(t)
	if len(registry) != len(wantAccess) {
		t.Errorf("%d tools, %d expected", len(registry), len(wantAccess))
	}
	all := []string{"can_view_dashboard", "can_view_hosts", "can_view_packages", "can_view_reports", "can_manage_patching"}
	activity := func(tool string) (allowed bool) {
		if err := f.db.RawQueryRow(context.Background(), `SELECT allowed FROM mcp_oauth_activity WHERE user_id=$1 AND tool=$2 ORDER BY created_at DESC, id DESC LIMIT 1`, f.user, tool).Scan(&allowed); err != nil {
			t.Fatalf("%s: no activity: %v", tool, err)
		}
		return allowed
	}
	tokens := map[string]string{}
	for _, tl := range registry {
		for _, missing := range tl.scopes {
			key := strings.Join(slices.DeleteFunc(slices.Clone(tl.scopes), func(s string) bool { return s == missing }), " ")
			if key != "" && tokens[key] == "" {
				tokens[key] = f.tokenFor(strings.Fields(key)...)
			}
		}
	}
	denied := func(body string) bool { return strings.Contains(body, "access denied") }
	f.setRole(all...)
	for _, tl := range registry {
		want := wantAccess[tl.name]
		if !slices.Equal(tl.scopes, want.scopes) || !slices.Equal(tl.allPermissions(), want.permissions) {
			t.Errorf("%s: scopes %v, permissions %v", tl.name, tl.scopes, tl.allPermissions())
		}
		if r := f.callWithArgs(f.token, tl.name, f.args(tl.name)); r.Code != 200 || denied(r.Body.String()) || !activity(tl.name) {
			t.Errorf("%s with every permission: %d %s", tl.name, r.Code, r.Body.String())
		}
		for _, missing := range tl.scopes {
			key := strings.Join(slices.DeleteFunc(slices.Clone(tl.scopes), func(s string) bool { return s == missing }), " ")
			if key == "" {
				continue
			}
			if r := f.callWithArgs(tokens[key], tl.name, f.args(tl.name)); r.Code != 403 || !strings.Contains(r.Header().Get("WWW-Authenticate"), missing) {
				t.Errorf("%s without scope %s: %d %s", tl.name, missing, r.Code, r.Body.String())
			}
		}
	}
	for _, missing := range all {
		f.setRole(slices.DeleteFunc(slices.Clone(all), func(p string) bool { return p == missing })...)
		names := f.listed(f.token)
		for _, tl := range registry {
			needed := slices.Contains(wantAccess[tl.name].permissions, missing)
			if slices.Contains(names, tl.name) == needed {
				t.Errorf("%s without %s: listed = %v", tl.name, missing, !needed)
			}
			r := f.callWithArgs(f.token, tl.name, f.args(tl.name))
			if r.Code != 200 || denied(r.Body.String()) != needed || activity(tl.name) == needed {
				t.Errorf("%s without %s: %d %s", tl.name, missing, r.Code, r.Body.String())
			}
		}
	}
}

func TestToolListFollowsTheConnection(t *testing.T) {
	f := newToolsFixture(t)
	hostsOnly := f.tokenFor(HostsRead)
	if names := f.listed(hostsOnly); len(names) != len(registry) {
		t.Errorf("tools that a step-up can unlock are hidden: %v", names)
	}
	setSettings(t, f.db, true, false)
	t.Cleanup(func() { setSettings(t, f.db, true, true) })
	if names := f.listed(f.token); slices.Contains(names, "submit_selected_updates") || len(names) != len(registry)-1 {
		t.Errorf("patching switched off: %v", names)
	}
}

func TestClientUsersHaveNoTools(t *testing.T) {
	f := newToolsFixture(t)
	f.exec(`UPDATE users SET role=$2 WHERE id=$1`, f.user, models.RoleMSPClient)
	if r := f.rpc(f.token, "tools/list", "{}"); r.Code != 401 {
		t.Errorf("tools/list: %d %s", r.Code, r.Body.String())
	}
	for _, tl := range registry {
		if r := f.callWithArgs(f.token, tl.name, f.args(tl.name)); r.Code != 401 {
			t.Errorf("%s: %d %s", tl.name, r.Code, r.Body.String())
		}
	}
}

func TestToolListGolden(t *testing.T) {
	f := newToolsFixture(t)
	r := f.rpc(f.token, "tools/list", "{}")
	var out struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := json.Indent(&got, out.Result, "", "  "); err != nil {
		t.Fatal(err)
	}
	got.WriteByte('\n')
	const file = "testdata/tools_list.golden"
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(file, got.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Errorf("tools/list changed. Assistants read these texts: check the change, then run this test with UPDATE_GOLDEN=1\n%s", got.String())
	}
	var list struct {
		Tools []struct {
			Name, Title, Description string
			InputSchema              struct {
				Properties map[string]struct{ Description string }
			}
			OutputSchema map[string]any
			Annotations  map[string]any
		}
	}
	if err := json.Unmarshal(out.Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Title == "" || tl.Description == "" || tl.OutputSchema["type"] != "object" {
			t.Errorf("%s: no title, description or output schema", tl.Name)
		}
		for field, p := range tl.InputSchema.Properties {
			if p.Description == "" {
				t.Errorf("%s: input %s has no description", tl.Name, field)
			}
		}
		if writes := tl.Name == "preview_selected_updates" || tl.Name == "submit_selected_updates"; tl.Annotations["readOnlyHint"] == writes {
			t.Errorf("%s: annotations %v", tl.Name, tl.Annotations)
		}
	}
}

func TestServerIntroducesItself(t *testing.T) {
	f := newFixture(t)
	r := f.rpc(f.token(f.authorizeQuery()), "initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"t","version":"1"}}`)
	var out struct {
		Result struct {
			Capabilities map[string]map[string]any      `json:"capabilities"`
			Info         struct{ Name, Version string } `json:"serverInfo"`
			Instructions string                         `json:"instructions"`
		} `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err, r.Body.String())
	}
	if c := out.Result.Capabilities; len(c) != 1 || c["tools"] == nil || c["tools"]["listChanged"] != nil {
		t.Errorf("capabilities: %v", c)
	}
	if out.Result.Info.Name != "patchmon" || out.Result.Info.Version != serverVersion() {
		t.Errorf("server: %+v", out.Result.Info)
	}
	if got := out.Result.Instructions; got != instructions || len(got) > 4096 {
		t.Errorf("instructions: %d characters", len(got))
	}
	if !strings.Contains(instructions, "The Hosts page in PatchMon also looks at the connection") {
		t.Error("the instructions do not say that the Hosts page can show other labels")
	}
	for _, tl := range registry {
		if tl.name == "get_host" || tl.name == "list_host_packages" || tl.name == "list_host_repositories" || tl.name == "summarize_updates" {
			continue
		}
		if !strings.Contains(instructions, tl.name) && tl.name != "submit_selected_updates" {
			t.Errorf("the instructions do not mention %s", tl.name)
		}
	}
}

func TestToolListIsPrivateToTheUser(t *testing.T) {
	f := newFixture(t)
	token := f.token(f.authorizeQuery())
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"t","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	req := httptest.NewRequest("POST", "/mcp", strings.NewReader(body))
	for k, v := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2026-07-28", "Mcp-Method": "tools/list"} {
		req.Header.Set(k, v)
	}
	out := httptest.NewRecorder()
	f.s.MCP(out, req)
	if b := out.Body.String(); out.Code != 200 || !strings.Contains(b, `"cacheScope":"private"`) || strings.Contains(b, `"public"`) {
		t.Errorf("%d %s", out.Code, b)
	}
}

func TestGuideListsEveryTool(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/patchmon-api-integrations-guide.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		for _, tl := range registry {
			if strings.HasPrefix(line, "| `"+tl.name+"` |") {
				rows[tl.name] = line
			}
		}
	}
	for _, tl := range registry {
		row := rows[tl.name]
		if !strings.HasSuffix(strings.TrimSpace(row), "| `"+strings.Join(tl.scopes, "`, `")+"` |") {
			t.Errorf("%s: row %q does not end with its scopes %v", tl.name, row, tl.scopes)
		}
		for _, p := range tl.permissions {
			if !strings.Contains(row, "`"+p+"`") {
				t.Errorf("%s: row does not name %s", tl.name, p)
			}
		}
	}
}

func TestParallelRequestsShareTheRegistrySafely(t *testing.T) {
	f := newToolsFixture(t)
	reader := f.tokenFor(HostsRead)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			token := f.token
			if i%2 == 0 {
				token = reader
			}
			if r := f.rpc(token, "tools/list", "{}"); r.Code != 200 {
				t.Errorf("tools/list: %d", r.Code)
			}
			r := f.callWithArgs(token, "list_hosts", map[string]any{"limit": 1})
			if hasCounts := strings.Contains(r.Body.String(), "has_package_data"); r.Code != 200 || hasCounts != (i%2 == 1) {
				t.Errorf("connection %d: %d %s", i, r.Code, r.Body.String())
			}
		})
	}
	wg.Wait()
}

func TestRegistryFailsClosed(t *testing.T) {
	mustPanic := func(name string, bad tool) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Errorf("%s was accepted", name)
			}
		}()
		define(bad, nil, func(context.Context, *caller, access, hostInput) (hostOutput, error) { return hostOutput{}, nil })
	}
	mustPanic("no scopes", tool{name: "x", class: classRead})
	mustPanic("no class", tool{name: "x", scopes: []string{HostsRead}})
	mustPanic("unknown scope", tool{name: "x", class: classRead, scopes: []string{"hosts:all"}})
	mustPanic("unknown permission", tool{name: "x", class: classRead, scopes: []string{HostsRead}, permissions: []string{"can_view_everything"}})
	if (tool{}).permits(db.RolePermission{CanViewHosts: true, CanViewPackages: true, CanManagePatching: true, CanViewDashboard: true}) {
		t.Error("a tool without scopes is permitted")
	}
	writer := tool{name: "x", class: classDestructive, scopes: []string{HostsRead, PatchingWrite}}
	if writer.available(&Server{}, ContextSettings{Enabled: true}) || !writer.available(&Server{}, ContextSettings{Enabled: true, PatchingWrite: true}) {
		t.Error("the patching switch does not decide whether a patching:write tool is available")
	}

	f := newToolsFixture(t)
	c := &caller{s: f.s, userID: f.user, clientID: "test", granted: scopes}
	if err := f.db.RawQueryRow(context.Background(), `SELECT id FROM mcp_oauth_grants WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, f.user).Scan(&c.grantID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.check(context.Background(), writer); err != nil {
		t.Errorf("check with the patching switch on: %v", err)
	}
	setSettings(t, f.db, true, false)
	t.Cleanup(func() { setSettings(t, f.db, true, true) })
	if _, err := c.check(context.Background(), writer); !errors.Is(err, errDenied) {
		t.Errorf("check with the patching switch off: %v", err)
	}
}

func TestGuideListsEveryToolScopeAsTheApprovalPageShowsIt(t *testing.T) {
	const patching = "Preview selected updates, and read all patch runs, who requested and approved them, and the rules for patching each host"
	if got := scopeLabel(PatchingRead); got != patching {
		t.Errorf("patching:read: %q", got)
	}
	f := newFixture(t)
	q := f.authorizeQuery()
	q.Set("scope", HostsRead+" "+PatchingRead)
	if page := f.browser("GET", "/oauth/authorize?"+q.Encode(), nil); page.Code != 200 || !strings.Contains(page.Body.String(), patching) {
		t.Errorf("approval page: %d %s", page.Code, page.Body.String())
	}
	for _, file := range []string{"../../../docs/patchmon-api-integrations-guide.md", "../../../docs/patchmon-admin-guide.md"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "| "+patching+" |") {
			t.Errorf("%s does not have the label", file)
		}
	}
}
