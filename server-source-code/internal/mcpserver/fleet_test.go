package mcpserver

import (
	"context"
	"encoding/json"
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
