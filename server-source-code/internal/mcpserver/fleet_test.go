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

func TestFleetQueriesAndScope(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	name := "fleet-" + uuid.NewString()
	h := &models.Host{FriendlyName: name, OSType: "Linux", ApiID: uuid.NewString(), ApiKey: "sensitive-agent-key"}
	if err := store.NewHostsStore(f.db).Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	group, pkg, repo := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO host_groups(id,name,updated_at) VALUES($1,$2,now())`, []any{group, name}},
		{`INSERT INTO host_group_memberships(id,host_id,host_group_id) VALUES($1,$2,$3)`, []any{uuid.NewString(), h.ID, group}},
		{`INSERT INTO packages(id,name,updated_at) VALUES($1,$2,now())`, []any{pkg, name}},
		{`INSERT INTO host_packages(id,host_id,package_id,current_version,available_version,needs_update,is_security_update) VALUES($1,$2,$3,'1','2',true,true)`, []any{uuid.NewString(), h.ID, pkg}},
		{`INSERT INTO repositories(id,name,url,distribution,components,repo_type,updated_at) VALUES($1,$2,'https://user:secret@repo.example','stable','main','apt',now())`, []any{repo, name}},
		{`INSERT INTO host_repositories(id,host_id,repository_id) VALUES($1,$2,$3)`, []any{uuid.NewString(), h.ID, repo}},
	} {
		if _, err := f.db.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	q := f.authorizeQuery()
	q.Set("scope", HostsRead+" "+PackagesRead+" "+RepositoriesRead)
	token := f.token(q)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"list_hosts", map[string]any{"search": name, "group_id": group, "os": "Linux"}, name},
		{"summarize_updates", map[string]any{"group_id": group}, `"pending_updates":1`},
		{"list_host_groups", map[string]any{}, name},
		{"list_host_repositories", map[string]any{"host_id": h.ID}, name},
	} {
		out := f.callWithArgs(token, tc.tool, tc.args)
		var response struct {
			Result struct {
				Data  json.RawMessage `json:"structuredContent"`
				Error bool            `json:"isError"`
			}
		}
		if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if out.Code != 200 || response.Result.Error || !strings.Contains(string(response.Result.Data), tc.want) {
			t.Fatalf("%s: %s", tc.tool, out.Body.String())
		}
		if strings.Contains(out.Body.String(), "secret") || strings.Contains(out.Body.String(), "sensitive-agent-key") {
			t.Fatal("sensitive data exposed")
		}
	}
	out := f.callWithArgs(token, "list_hosts", map[string]any{"search": "%"})
	if strings.Contains(out.Body.String(), name) {
		t.Fatal("search wildcard was not literal")
	}
	restricted := f.token(f.authorizeQuery())
	out = f.callWithArgs(restricted, "list_host_repositories", map[string]any{"host_id": h.ID})
	if out.Code != 403 || !strings.Contains(out.Header().Get("WWW-Authenticate"), `scope="hosts:read packages:read repositories:read"`) {
		t.Fatalf("repository scope not enforced: %d %s", out.Code, out.Header().Get("WWW-Authenticate"))
	}
	for _, tool := range []string{"list_host_groups", "list_host_repositories"} {
		out = f.callWithArgs(token, tool, map[string]any{"host_id": h.ID, "limit": 101})
		if !strings.Contains(out.Body.String(), `"isError":true`) {
			t.Fatal("page limit not enforced")
		}
	}
}

func toolError(t *testing.T, r *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 || !out.Result.IsError || len(out.Result.Content) != 1 {
		t.Fatalf("want a tool error: %d %s", r.Code, r.Body.String())
	}
	return out.Result.Content[0].Text
}

func TestGroupFilterNeedsAKnownGroup(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	group, name := uuid.NewString(), "empty-"+uuid.NewString()
	if _, err := f.db.Exec(ctx, `INSERT INTO host_groups(id,name,updated_at) VALUES($1,$2,now())`, group, name); err != nil {
		t.Fatal(err)
	}
	token := f.token(f.authorizeQuery())
	const unknown = "no host group has this ID; call list_host_groups to get host group IDs"
	for _, tool := range []string{"summarize_updates", "list_hosts"} {
		for what, id := range map[string]string{"unknown ID": uuid.NewString(), "group name": name} {
			t.Run(tool+" "+what, func(t *testing.T) {
				out := f.callWithArgs(token, tool, map[string]any{"group_id": id})
				if got := toolError(t, out); got != unknown {
					t.Errorf("error = %q", got)
				}
				if strings.Contains(out.Body.String(), id) {
					t.Errorf("the supplied value is echoed: %s", out.Body.String())
				}
			})
		}
	}
	if d := patchData(t, f.callWithArgs(token, "summarize_updates", map[string]any{"group_id": group})); d["pending_updates"] != 0.0 || d["hosts_with_updates"] != 0.0 || d["security_updates"] != 0.0 {
		t.Errorf("empty group: %v", d)
	}
	if d := patchData(t, f.callWithArgs(token, "list_hosts", map[string]any{"group_id": group})); len(d["hosts"].([]any)) != 0 {
		t.Errorf("empty group: %v", d)
	}

	rename := func(from, to string) {
		if _, err := f.db.Exec(ctx, "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("host_groups", "host_groups_away")
	defer rename("host_groups_away", "host_groups")
	for tool, want := range map[string]string{"summarize_updates": "unable to retrieve update summary", "list_hosts": "unable to retrieve hosts"} {
		if got := toolError(t, f.callWithArgs(token, tool, map[string]any{"group_id": group})); got != want {
			t.Errorf("%s with a failing database: %q", tool, got)
		}
	}
}
