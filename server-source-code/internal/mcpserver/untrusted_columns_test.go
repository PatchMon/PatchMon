package mcpserver

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var markPattern = regexp.MustCompile(`MARK_[a-z_]+\.[a-z_]+`)

// Columns whose text a tool may return, and then only under untrusted. Any other marked column must never appear.
var returnedColumns = []string{
	"hosts.friendly_name", "hosts.hostname", "hosts.os_type", "hosts.os_version", "hosts.architecture", "hosts.kernel_version", "hosts.agent_version",
	"hosts.package_manager", "hosts.reboot_reason", "host_groups.name", "packages.name", "host_packages.current_version", "host_packages.available_version",
	"repositories.name", "repositories.distribution", "repositories.repo_type", "patch_runs.failure_evidence", "patch_runs.requested_by_username_snapshot", "patch_runs.api_credential_name",
	"patch_run_items.title", "patch_run_items.hresult", "users.username", "policies.name",
}

// Columns PatchMon itself writes from a fixed set of values.
var fixedColumns = []string{"patch_runs.status", "patch_runs.patch_type", "patch_runs.failure_cause", "hosts.status", "alerts.severity", "alerts.type", "users.role"}

func outsideUntrusted(v any, visit func(string)) {
	switch x := v.(type) {
	case string:
		visit(x)
	case []any:
		for _, e := range x {
			outsideUntrusted(e, visit)
		}
	case map[string]any:
		for k, e := range x {
			visit(k)
			if k != "untrusted" {
				outsideUntrusted(e, visit)
			}
		}
	}
}

func TestHostAndUserTextStaysUnderUntrusted(t *testing.T) {
	f := newFleet(t)
	f.exec(`UPDATE settings SET alerts_enabled=true`)
	ctx := context.Background()
	f.exec(`INSERT INTO host_group_memberships(id,host_id,host_group_id) VALUES($1,$2,$3)`, uuid.NewString(), f.patchFixture.host, f.group)
	f.exec(`UPDATE hosts SET needs_reboot=true, last_update=now()-interval '9 hours' WHERE id=$1`, f.patchFixture.host)
	f.exec(`UPDATE host_packages SET is_security_update=true WHERE host_id=$1`, f.patchFixture.host)
	f.hostPolicy("policy", `{"trigger":"manual","patch_delay_type":"delayed"}`)
	repo, run, item, alert := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	f.exec(`INSERT INTO repositories(id,name,url,distribution,components,repo_type,updated_at) VALUES($1,$1,$1,'stable','main','apt',now())`, repo)
	f.exec(`INSERT INTO host_repositories(id,host_id,repository_id) VALUES($1,$2,$1)`, repo, f.patchFixture.host)
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,failure_cause,created_at,updated_at,completed_at) VALUES($1,$2,$1,'patch_all','failed','unknown',now(),now(),now())`, run, f.patchFixture.host)
	f.exec(`INSERT INTO patch_run_items(id,patch_run_id,host_id,kind,identifier,title,status) VALUES($1,$2,$3,'wua','x','x','failed')`, item, run, f.patchFixture.host)
	f.exec(`INSERT INTO alerts(id,type,severity,title,message,metadata,updated_at) VALUES($1,'server_update','critical','x','x',jsonb_build_object('host_id',$2::text),now())`, alert, f.patchFixture.host)
	pending := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at,triggered_by_user_id) VALUES($1,$2,$1,'patch_all','pending_approval',now(),now(),$3)`, pending, f.patchFixture.host, f.user)

	where := map[string][2]string{
		"hosts": {"id=$1", f.patchFixture.host}, "host_groups": {"id=$1", f.group}, "packages": {"name=$1", f.names}, "host_packages": {"host_id=$1", f.patchFixture.host},
		"repositories": {"id=$1", repo}, "patch_runs": {"host_id=$1", f.patchFixture.host}, "patch_run_items": {"id=$1", item}, "alerts": {"id=$1", alert},
		"users": {"id=$1", f.user}, "policies": {"id=(SELECT policy_id FROM policy_assignments WHERE target_id=$1)", f.patchFixture.host},
	}
	marked := 0
	for table, w := range where {
		cols, err := f.db.Raw(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name=$1 AND data_type='text' ORDER BY column_name='name'`, table)
		if err != nil {
			t.Fatal(err)
		}
		list := []string{}
		for cols.Next() {
			var c string
			if err := cols.Scan(&c); err != nil {
				t.Fatal(err)
			}
			list = append(list, c)
		}
		cols.Close()
		for _, c := range list {
			column := table + "." + c
			if c == "id" || strings.HasSuffix(c, "_id") && c != "api_id" || slices.Contains(fixedColumns, column) {
				continue
			}
			_, err := f.db.Exec(ctx, `UPDATE `+table+` SET "`+c+`"=$2 WHERE `+w[0], w[1], "MARK_"+column+" https://secret.example 10.9.8.7")
			if err != nil {
				if slices.Contains(returnedColumns, column) {
					t.Fatalf("%s: %v", column, err)
				}
				continue
			}
			marked++
		}
	}
	if marked < 60 {
		t.Fatalf("only %d columns marked", marked)
	}

	var packageName string
	if err := f.db.RawQueryRow(ctx, `SELECT p.name FROM packages p JOIN host_packages hp ON hp.package_id=p.id WHERE hp.host_id=$1`, f.patchFixture.host).Scan(&packageName); err != nil {
		t.Fatal(err)
	}
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"list_hosts", map[string]any{"group_id": f.group}}, {"get_host", map[string]any{"host_id": f.patchFixture.host}}, {"list_host_groups", map[string]any{"limit": 100}},
		{"get_fleet_attention", map[string]any{"group_id": f.group}}, {"list_host_packages", map[string]any{"host_id": f.patchFixture.host}},
		{"list_host_updates", map[string]any{"host_id": f.patchFixture.host}}, {"summarize_updates", map[string]any{"group_id": f.group}},
		{"find_package", map[string]any{"name": packageName}}, {"list_host_repositories", map[string]any{"host_id": f.patchFixture.host}},
		{"preview_selected_updates", map[string]any{"host_id": f.patchFixture.host, "package_names": []string{packageName}}},
		{"get_patch_run", map[string]any{"run_id": run}}, {"list_patch_runs", map[string]any{"group_id": f.group}}, {"explain_host_patching", map[string]any{"host_id": f.patchFixture.host}},
	}
	returned, called := map[string]bool{}, map[string]bool{"submit_selected_updates": true}
	for _, call := range calls {
		called[call.tool] = true
		r := f.callWithArgs(f.token, call.tool, call.args)
		for _, m := range markPattern.FindAllString(r.Body.String(), -1) {
			column := strings.TrimPrefix(m, "MARK_")
			returned[column] = true
			if !slices.Contains(returnedColumns, column) {
				t.Errorf("%s returns %s", call.tool, column)
			}
		}
		var out struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
				Data    any `json:"structuredContent"`
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Result.IsError {
			before, _, _ := strings.Cut(out.Result.Content[0].Text, `{"untrusted":`)
			if call.tool != "preview_selected_updates" || strings.Contains(before, "MARK_") {
				t.Errorf("%s: %s", call.tool, out.Result.Content[0].Text)
			}
			continue
		}
		outsideUntrusted(out.Result.Data, func(s string) {
			if strings.Contains(s, "MARK_") {
				t.Errorf("%s: outside untrusted: %q", call.tool, s)
			}
		})
	}
	for _, tl := range registry {
		if !called[tl.name] {
			t.Errorf("%s is not covered", tl.name)
		}
	}
	for _, column := range returnedColumns {
		if !returned[column] {
			t.Errorf("%s was expected in a result", column)
		}
	}
	for _, call := range calls {
		if call.tool != "list_patch_runs" && call.tool != "get_patch_run" {
			continue
		}
		u := ""
		d := patchData(t, f.callWithArgs(f.token, call.tool, call.args))
		if raw, err := json.Marshal(d); err == nil {
			u = string(raw)
		}
		if !strings.Contains(u, "MARK_patch_runs.failure_evidence [URL removed] [IP address removed]") {
			t.Errorf("%s: evidence is not cleaned: %s", call.tool, u)
		}
	}
}
