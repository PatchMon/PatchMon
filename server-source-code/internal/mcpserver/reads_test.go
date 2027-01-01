package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchfailure"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type fleet struct {
	*patchFixture
	group string
	ids   map[string]string
}

func newFleet(t *testing.T) *fleet {
	f := &fleet{patchFixture: newToolsFixture(t), group: uuid.NewString(), ids: map[string]string{}}
	f.exec(`INSERT INTO host_groups(id,name,updated_at) VALUES($1,$2,now())`, f.group, "fleet "+f.group)
	return f
}

func (f *fleet) host(name, status, age string, reboot bool) string {
	id := uuid.NewString()
	f.ids[name] = id
	f.exec(`INSERT INTO hosts(id,friendly_name,hostname,os_type,os_version,api_id,api_key,updated_at,last_update,status,needs_reboot,reboot_reason,package_manager)
		VALUES($1,$2,$2||'.internal','Debian GNU/Linux','12',$3,$1,now(),now()-$4::text::interval,$5,$6,'Kernel update','apt')`, id, name, "api-"+id, age, status, reboot)
	f.exec(`INSERT INTO host_group_memberships(id,host_id,host_group_id) VALUES($1,$2,$3)`, uuid.NewString(), id, f.group)
	return id
}

func (f *fleet) pkg(host, name string, update, security bool) {
	id := uuid.NewString()
	f.exec(`INSERT INTO packages(id,name,updated_at) VALUES($1,$2,now()) ON CONFLICT (name) DO NOTHING`, id, name)
	f.exec(`INSERT INTO host_packages(id,host_id,package_id,current_version,available_version,needs_update,is_security_update)
		SELECT $1,$2,id,'1.0',CASE WHEN $4 THEN '2.0' END,$4,$5 FROM packages WHERE name=$3`, uuid.NewString(), f.ids[host], name, update, security)
}

func (f *fleet) data(tool string, args map[string]any) map[string]any {
	f.t.Helper()
	return patchData(f.t, f.callWithArgs(f.token, tool, args))
}

func rows(d map[string]any, key string) []map[string]any {
	out := []map[string]any{}
	for _, v := range d[key].([]any) {
		out = append(out, v.(map[string]any))
	}
	return out
}

func untrusted(row map[string]any) map[string]any {
	u, _ := row["untrusted"].(map[string]any)
	return u
}

func names(list []map[string]any, key string) string {
	out := []string{}
	for _, r := range list {
		out = append(out, fmt.Sprint(untrusted(r)[key]))
	}
	return strings.Join(out, " ")
}

func TestListHostsFiltersAndTotals(t *testing.T) {
	f := newFleet(t)
	f.host("a-fresh", "active", "1 minute", false)
	f.host("b-late", "active", "90 minutes", true)
	f.host("c-stale", "active", "5 hours", false)
	f.host("d-new", "pending", "5 hours", false)
	f.pkg("a-fresh", "mcp-lib-a", true, false)
	f.pkg("a-fresh", "mcp-lib-b", true, false)
	f.pkg("b-late", "mcp-lib-a", true, true)
	f.pkg("c-stale", "mcp-lib-a", false, false)
	f.s.SetConnectedAgents(fixedAgents{"": {"api-" + f.ids["a-fresh"], "api-" + f.ids["c-stale"]}, "other.example": {"api-" + f.ids["b-late"]}})

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "a-fresh b-late c-stale d-new"},
		{map[string]any{"search": "LATE"}, "b-late"},
		{map[string]any{"search": "c-stale.internal"}, "c-stale"},
		{map[string]any{"os": "Debian GNU/Linux", "search": "fresh"}, "a-fresh"},
		{map[string]any{"os": "Debian"}, ""},
		{map[string]any{"needs_reboot": true}, "b-late"},
		{map[string]any{"needs_reboot": false}, "a-fresh c-stale d-new"},
		{map[string]any{"has_updates": true}, "a-fresh b-late"},
		{map[string]any{"has_updates": false}, "c-stale d-new"},
		{map[string]any{"has_security_updates": true}, "b-late"},
		{map[string]any{"has_security_updates": false}, "a-fresh c-stale d-new"},
		{map[string]any{"reporting_state": "reporting"}, "a-fresh"},
		{map[string]any{"reporting_state": "overdue"}, "b-late"},
		{map[string]any{"reporting_state": "stale"}, "c-stale"},
		{map[string]any{"reporting_state": "pending"}, "d-new"},
		{map[string]any{"connection": "connected"}, "a-fresh c-stale"},
		{map[string]any{"connection": "offline"}, "b-late d-new"},
		{map[string]any{"connection": "connected", "has_updates": true, "needs_reboot": false}, "a-fresh"},
		{map[string]any{"sort": "name"}, "a-fresh b-late c-stale d-new"},
		{map[string]any{"sort": "updates"}, "a-fresh b-late c-stale d-new"},
		{map[string]any{"sort": "security_updates"}, "b-late a-fresh c-stale d-new"},
		{map[string]any{"sort": "last_report", "reporting_state": "overdue"}, "b-late"},
	} {
		tc.args["group_id"] = f.group
		d := f.data("list_hosts", tc.args)
		got := rows(d, "hosts")
		if names(got, "name") != tc.want || d["total"] != float64(len(strings.Fields(tc.want))) || d["has_more"] != false {
			t.Errorf("%v: %q, total %v, want %q", tc.args, names(got, "name"), d["total"], tc.want)
		}
	}

	d := f.data("list_hosts", map[string]any{"group_id": f.group, "limit": 3})
	if d["total"] != 4.0 || d["has_more"] != true || d["next_offset"] != 3.0 || d["stale_hosts"] != 1.0 || d["never_reported_hosts"] != 1.0 {
		t.Errorf("first page: %v", d)
	}
	d = f.data("list_hosts", map[string]any{"group_id": f.group, "limit": 3, "offset": 3})
	if names(rows(d, "hosts"), "name") != "d-new" || d["has_more"] != false || d["next_offset"] != nil {
		t.Errorf("last page: %v", d)
	}
	if d = f.data("list_hosts", map[string]any{"group_id": f.group, "offset": 50}); d["total"] != 4.0 || d["has_more"] != false || len(rows(d, "hosts")) != 0 {
		t.Errorf("past the end: %v", d)
	}

	all := rows(f.data("list_hosts", map[string]any{"group_id": f.group}), "hosts")
	a, b, n := all[0], all[1], all[3]
	if a["updates"] != 2.0 || a["security_updates"] != 0.0 || a["has_package_data"] != true || a["connected"] != true || a["group_count"] != 1.0 {
		t.Errorf("a-fresh: %v", a)
	}
	if b["security_updates"] != 1.0 || b["connected"] != false || b["needs_reboot"] != true {
		t.Errorf("b-late: %v", b)
	}
	if n["reporting_state"] != "pending" || n["has_package_data"] != false || n["updates"] != 0.0 {
		t.Errorf("d-new: %v", n)
	}
	if g := untrusted(a)["groups"].([]any); len(g) != 1 || g[0].(map[string]any)["id"] != f.group {
		t.Errorf("groups: %v", g)
	}
	for _, args := range []map[string]any{{"reporting_state": "gone"}, {"connection": "online"}, {"sort": "ip"}, {"limit": 101}, {"limit": -1}, {"offset": -1}, {"search": strings.Repeat("x", 201)}} {
		toolError(t, f.callWithArgs(f.token, "list_hosts", args))
	}
}

func TestConnectionComesFromTheRequestsContext(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	f.s.SetConnectedAgents(fixedAgents{"": {"api-" + f.ids["a"]}})
	ctx := hostctx.WithEntry(context.Background(), &hostctx.Entry{Host: "other.example"})
	if ids, live := f.s.connectedIDs(ctx); len(ids) != 0 || !live {
		t.Errorf("agents of another context: %v", ids)
	}
	if ids, _ := f.s.connectedIDs(context.Background()); len(ids) != 1 {
		t.Errorf("own agents: %v", ids)
	}
	f.s.sources.agents = nil
	if got := toolError(t, f.callWithArgs(f.token, "list_hosts", map[string]any{"connection": "offline"})); got != errNoConnection.Error() {
		t.Errorf("without a registry: %q", got)
	}
	if h := rows(f.data("list_hosts", map[string]any{"group_id": f.group}), "hosts")[0]; h["connected"] != nil {
		t.Errorf("connected is guessed: %v", h)
	}
}

func TestPackageDataNeedsItsScopeAndPermission(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	f.pkg("a", "mcp-hidden", true, true)
	run := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at) VALUES($1,$2,$1,'patch_all','running',now(),now())`, run, f.ids["a"])
	check := func(token string, packages, runs bool) {
		t.Helper()
		h := rows(patchData(t, f.callWithArgs(token, "list_hosts", map[string]any{"group_id": f.group})), "hosts")[0]
		if _, found := h["updates"]; found != packages {
			t.Errorf("list_hosts: %v", h)
		}
		one := patchData(t, f.callWithArgs(token, "get_host", map[string]any{"host_id": f.ids["a"]}))["host"].(map[string]any)
		if _, found := one["security_updates"]; found != packages {
			t.Errorf("get_host: %v", one)
		}
		if _, found := one["active_run"]; found != runs {
			t.Errorf("get_host active run: %v", one)
		}
		for _, args := range []map[string]any{{"has_updates": true}, {"has_security_updates": false}, {"sort": "updates"}, {"sort": "security_updates"}} {
			r := f.callWithArgs(token, "list_hosts", args)
			if refused := strings.Contains(r.Body.String(), "packages:read"); refused == packages {
				t.Errorf("%v: %s", args, r.Body.String())
			}
		}
		att := patchData(t, f.callWithArgs(token, "get_fleet_attention", map[string]any{"group_id": f.group}))
		if _, found := att["summary"].(map[string]any)["security_updates"]; found != packages {
			t.Errorf("attention summary: %v", att["summary"])
		}
		if raw, _ := json.Marshal(att["items"]); strings.Contains(string(raw), "security_updates") != packages {
			t.Errorf("attention items: %s", raw)
		}
	}
	check(f.token, true, true)
	check(f.tokenFor(HostsRead), false, false)
	check(f.tokenFor(HostsRead, PatchingRead), false, true)
	f.setRole("can_view_dashboard", "can_view_hosts")
	check(f.token, false, true)
}

func TestUnknownIDsAreErrorsInEveryTool(t *testing.T) {
	f := newToolsFixture(t)
	inputs := goldenInputs(t)
	for _, tl := range registry {
		base := f.args(tl.name)
		for field, want := range map[string]string{"host_id": "list_hosts", "group_id": "list_host_groups", "run_id": "list_patch_runs"} {
			if !slices.Contains(inputs[tl.name], field) {
				continue
			}
			for _, id := range []string{uuid.NewString(), "no-such-id"} {
				args := map[string]any{field: id}
				for k, v := range base {
					if k != field {
						args[k] = v
					}
				}
				got := toolError(t, f.callWithArgs(f.token, tl.name, args))
				if strings.Contains(got, id) {
					t.Errorf("%s %s: the value is echoed: %q", tl.name, field, got)
				}
				if tl.name == "preview_selected_updates" || field == "run_id" && id == "no-such-id" {
					continue
				}
				if !strings.Contains(got, want) {
					t.Errorf("%s %s: %q does not name %s", tl.name, field, got, want)
				}
			}
		}
	}
}

func goldenInputs(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile("testdata/tools_list.golden")
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name        string
			InputSchema struct{ Properties map[string]any }
		}
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, tl := range list.Tools {
		for field := range tl.InputSchema.Properties {
			out[tl.Name] = append(out[tl.Name], field)
		}
	}
	return out
}

func TestFindPackage(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	f.host("b", "active", "9 hours", false)
	tag := "mcpfind" + strings.ReplaceAll(uuid.NewString(), "-", "")
	f.pkg("a", tag, true, true)
	f.pkg("b", tag, false, false)
	f.pkg("b", tag+"-dev", true, false)
	for _, tc := range []struct {
		args  map[string]any
		want  string
		hosts float64
	}{
		{map[string]any{"name": tag}, tag + " " + tag, 2},
		{map[string]any{"name": tag, "match": "exact", "needs_update": true}, tag, 1},
		{map[string]any{"name": tag, "needs_update": false}, tag, 1},
		{map[string]any{"name": strings.ToUpper(tag), "match": "contains"}, tag + " " + tag + " " + tag + "-dev", 2},
		{map[string]any{"name": tag, "match": "contains", "security_only": true}, tag, 1},
		{map[string]any{"name": tag, "group_id": f.group}, tag + " " + tag, 2},
	} {
		d := f.data("find_package", tc.args)
		if got := names(rows(d, "installed"), "name"); got != tc.want || d["total"] != float64(len(strings.Fields(tc.want))) || d["total_hosts"] != tc.hosts {
			t.Errorf("%v: %q %v", tc.args, got, d)
		}
	}
	d := f.data("find_package", map[string]any{"name": tag})
	first := rows(d, "installed")[0]
	if u := untrusted(first); u["host_name"] != "a" || u["installed_version"] != "1.0" || u["available_version"] != "2.0" || first["is_security_update"] != true || d["stale_hosts"] != 1.0 {
		t.Errorf("%v", d)
	}
	d = f.data("find_package", map[string]any{"name": tag + "nowhere"})
	if d["matching_packages"] != 0.0 || d["total"] != 0.0 || !strings.Contains(d["note"].(string), "does not prove") {
		t.Errorf("unknown package: %v", d)
	}
	for range 2 {
		f.exec(`INSERT INTO packages(id,name,updated_at) SELECT gen_random_uuid()::text, $1||'-many-'||i, now() FROM generate_series(1,120) i ON CONFLICT DO NOTHING`, tag)
	}
	for _, args := range []map[string]any{{"name": " "}, {"name": "ab", "match": "contains"}, {"name": tag, "match": "contains"}, {"name": tag, "match": "regex"}, {}} {
		toolError(t, f.callWithArgs(f.token, "find_package", args))
	}
}

func TestListHostUpdatesSecurityFirstAndSearch(t *testing.T) {
	f := newFleet(t)
	id := f.host("a", "active", "9 hours", false)
	f.pkg("a", "mcpu-alpha", true, false)
	f.pkg("a", "mcpu-beta", true, true)
	f.pkg("a", "mcpu-gamma", false, false)
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "mcpu-beta mcpu-alpha"},
		{map[string]any{"security_only": true}, "mcpu-beta"},
		{map[string]any{"search": "ALPHA"}, "mcpu-alpha"},
		{map[string]any{"search": "%"}, ""},
		{map[string]any{"limit": 1}, "mcpu-beta"},
	} {
		tc.args["host_id"] = id
		d := f.data("list_host_updates", tc.args)
		if got := names(rows(d, "packages"), "name"); got != tc.want || d["reporting_state"] != "stale" {
			t.Errorf("%v: %q %v", tc.args, got, d)
		}
		if tc.args["limit"] == 1 && (d["total"] != 2.0 || d["has_more"] != true || d["next_offset"] != 1.0 || d["security_updates"] != 1.0) {
			t.Errorf("page: %v", d)
		}
	}
	d := f.data("summarize_updates", map[string]any{"group_id": f.group})
	if d["pending_updates"] != 2.0 || d["security_updates"] != 1.0 || d["total_hosts"] != 1.0 || d["stale_hosts"] != 1.0 || d["never_reported_hosts"] != 0.0 {
		t.Errorf("summary: %v", d)
	}
}

func (f *fleet) run(host, status, started string, more string, args ...any) string {
	id := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,shell_output,error_message,created_at,updated_at,started_at)
		VALUES($1,$2,$1,'patch_all',$3,'raw-output-marker','error-message-marker','2026-01-10 08:00','2026-01-10 08:00',$4::text::timestamp)`, id, f.ids[host], status, started)
	if more != "" {
		f.exec(`UPDATE patch_runs SET `+more+` WHERE id=$1`, append([]any{id}, args...)...)
	}
	return id
}

func TestListPatchRuns(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	f.host("b", "active", "1 minute", false)
	ok := f.run("a", "completed", "2026-01-11 01:00", `triggered_by_user_id=$2, approved_by_user_id=$2`, f.user)
	bad := f.run("a", "failed", "2026-01-11 02:00", `failure_cause='repo_auth', failure_evidence=$2`, "E: Failed to fetch https://user:hunter2@repo.internal/x 401 Unauthorized [IP: 10.20.30.40 443]")
	lost := f.run("b", "timed_out", "2026-01-12 02:00", `failure_cause='timed_out', dry_run=true`)
	odd := f.run("b", "completed", "2026-01-12 03:00", `failure_cause='disk_full', failure_evidence='old'`)
	waiting := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at) VALUES($1,$2,$1,'patch_all','pending_approval','2026-01-09 08:00',now())`, waiting, f.ids["a"])
	label := map[string]string{ok: "ok", bad: "bad", lost: "lost", odd: "odd", waiting: "waiting"}
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "odd lost bad ok waiting"},
		{map[string]any{"host_id": f.ids["a"]}, "bad ok waiting"},
		{map[string]any{"status": "unsuccessful"}, "lost bad"},
		{map[string]any{"status": "failed"}, "bad"},
		{map[string]any{"status": "active"}, ""},
		{map[string]any{"status": "pending_approval"}, "waiting"},
		{map[string]any{"dry_run": true}, "lost"},
		{map[string]any{"dry_run": false, "status": "unsuccessful"}, "bad"},
		{map[string]any{"since": "2026-01-11T02:30:00+01:00"}, "odd lost bad"},
		{map[string]any{"since": "2026-01-11", "until": "2026-01-12"}, "bad ok"},
		{map[string]any{"until": "2026-01-10T00:00:00Z"}, "waiting"},
		{map[string]any{"limit": 2}, "odd lost"},
	} {
		tc.args["group_id"] = f.group
		d := f.data("list_patch_runs", tc.args)
		got := []string{}
		for _, r := range rows(d, "runs") {
			got = append(got, label[r["run_id"].(string)])
		}
		if strings.Join(got, " ") != tc.want || tc.args["limit"] == nil && d["total"] != float64(len(got)) || tc.args["limit"] != nil && (d["total"] != 5.0 || d["next_offset"] != 2.0) {
			t.Errorf("%v: %v %v", tc.args, got, d["total"])
		}
	}
	for _, args := range []map[string]any{{"status": "broken"}, {"since": "yesterday"}, {"until": "2026-01-10T00:00:00"}, {"since": "2026-01-12", "until": "2026-01-11"}} {
		toolError(t, f.callWithArgs(f.token, "list_patch_runs", args))
	}

	r := f.callWithArgs(f.token, "list_patch_runs", map[string]any{"group_id": f.group})
	one := f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": bad})
	for _, body := range []string{r.Body.String(), one.Body.String()} {
		for _, secret := range []string{"hunter2", "repo.internal", "10.20.30.40", "raw-output-marker", "error-message-marker"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s is returned: %s", secret, body)
			}
		}
	}
	byLabel := map[string]map[string]any{}
	for _, row := range rows(patchData(t, r), "runs") {
		byLabel[label[row["run_id"].(string)]] = row
	}
	if b := byLabel["bad"]; b["failure_cause"] != "repo_auth" || !strings.Contains(untrusted(b)["failure_evidence"].(string), "401 Unauthorized") || untrusted(b)["host_name"] != "a" {
		t.Errorf("failed run: %v", b)
	}
	if o := byLabel["odd"]; o["failure_cause"] != nil || untrusted(o)["failure_evidence"] != nil {
		t.Errorf("a completed run shows a cause: %v", o)
	}
	if u := untrusted(byLabel["ok"]); u["requested_by"] != f.user || u["approved_by"] != f.user {
		t.Errorf("people: %v", u)
	}
	d := patchData(t, one)
	if d["failure_cause"] != "repo_auth" || d["dry_run"] != false || d["started_at"] != "2026-01-11T02:00:00Z" || !strings.Contains(d["next_step"].(string), "explain_host_patching") || untrusted(d)["failure_evidence"] == nil {
		t.Errorf("get_patch_run: %v", d)
	}
	for _, s := range runStatuses {
		if _, group := runStatusGroups[s]; !group && nextStep(s, false) == "" {
			t.Errorf("no next step for %s", s)
		}
	}
}

func TestFleetAttention(t *testing.T) {
	f := newFleet(t)
	f.exec(`UPDATE settings SET alerts_enabled=true`)
	f.host("offline", "active", "9 hours", false)
	f.host("secure", "active", "1 minute", true)
	f.host("outside", "active", "9 hours", true)
	f.exec(`DELETE FROM host_group_memberships WHERE host_id=$1`, f.ids["outside"])
	f.pkg("secure", "mcpa-one", true, true)
	failed := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at,completed_at) VALUES($1,$2,$1,'patch_all','failed',now(),now(),now())`, failed, f.ids["secure"])
	pending := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at,triggered_by_user_id) VALUES($1,$2,$1,'patch_all','pending_approval',now(),now(),$3)`, pending, f.ids["offline"], f.user)
	alert := uuid.NewString()
	f.exec(`INSERT INTO alerts(id,type,severity,title,message,metadata,updated_at) VALUES(gen_random_uuid()::text,'host_down','critical','alert-title-marker','x',jsonb_build_object('host_id',$1::text),now())`, f.ids["offline"])
	f.exec(`INSERT INTO alerts(id,type,severity,title,message,metadata,updated_at) VALUES($1,'server_update','critical','alert-title-marker','alert-message-marker',jsonb_build_object('host_id',$2::text),now())`, alert, f.ids["secure"])

	r := f.callWithArgs(f.token, "get_fleet_attention", map[string]any{"group_id": f.group})
	d := patchData(t, r)
	sum := d["summary"].(map[string]any)
	if b := strings.ToLower(r.Body.String()); strings.Contains(b, "unacknowledged") || strings.Contains(b, "critical_alert") || strings.Contains(b, "host_down_alert") || strings.Contains(b, alert) {
		t.Errorf("alert data is returned: %s", b)
	}
	for k, want := range map[string]float64{"total_hosts": 2, "offline_hosts": 1, "hosts_with_security_updates": 1, "security_updates": 1, "hosts_needing_reboot": 1, "failed_runs": 1, "awaiting_approval": 1} {
		if sum[k] != want {
			t.Errorf("%s = %v, want %v", k, sum[k], want)
		}
	}
	if sum["hosts_not_connected"] != 2.0 {
		t.Errorf("hosts_not_connected = %v: %v", sum["hosts_not_connected"], sum)
	}
	f.s.SetConnectedAgents(fixedAgents{"": {"api-" + f.ids["offline"]}})
	again := f.data("get_fleet_attention", map[string]any{"group_id": f.group})["summary"].(map[string]any)
	listed := f.data("list_hosts", map[string]any{"group_id": f.group, "connection": "offline"})
	if again["hosts_not_connected"] != 1.0 || listed["total"] != 1.0 || names(rows(listed, "hosts"), "name") != "secure" || again["offline_hosts"] != 0.0 {
		t.Errorf("one recently reported host without a connection: %v, listed %v", again, listed["total"])
	}
	f.s.sources.agents = nil
	if blind := f.data("get_fleet_attention", map[string]any{"group_id": f.group}); blind["summary"].(map[string]any)["hosts_not_connected"] != nil || !strings.Contains(fmt.Sprint(blind["not_included"]), "connections") {
		t.Errorf("without connection data: %v", blind)
	}
	f.s.SetConnectedAgents(fixedAgents{})
	if d["stale_hosts"] != 1.0 || d["total"] != 2.0 || d["has_more"] != false || len(d["not_included"].([]any)) != 1 || !strings.Contains(fmt.Sprint(d["not_included"]), "alerts") {
		t.Errorf("%v", d)
	}
	reasons := map[string]string{}
	for _, it := range rows(d, "items") {
		key := fmt.Sprint(untrusted(it)["name"])
		for _, r := range it["reasons"].([]any) {
			reasons[key] += r.(map[string]any)["code"].(string) + " "
		}
	}
	if reasons["offline"] != "offline approval_yours " || reasons["secure"] != "failed_run security_updates reboot_needed " || len(reasons) != 2 {
		t.Errorf("reasons: %v", reasons)
	}
	if strings.Contains(r.Body.String(), "alert-title-marker") || strings.Contains(r.Body.String(), "alert-message-marker") || strings.Contains(r.Body.String(), f.ids["outside"]) {
		t.Errorf("text or hosts that do not belong here: %s", r.Body.String())
	}
	if d := f.data("get_fleet_attention", map[string]any{"group_id": f.group, "limit": 1}); len(rows(d, "items")) != 1 || d["has_more"] != true || d["total"] != 2.0 {
		t.Errorf("limit: %v", d)
	}
}

func TestExplainHostPatching(t *testing.T) {
	f := newToolsFixture(t)
	explain := func() map[string]any {
		t.Helper()
		return patchData(t, f.callWithArgs(f.token, "explain_host_patching", map[string]any{"host_id": f.host}))
	}
	codes := func(d map[string]any, key string) string {
		out := []string{}
		for _, r := range rows(d, key) {
			if r["message"] == "" {
				t.Errorf("%v has no message", r)
			}
			out = append(out, r["code"].(string))
		}
		return strings.Join(out, " ")
	}
	d := explain()
	if d["can_submit_now"] != true || codes(d, "blockers") != "" || d["second_person_must_approve"] != false || d["policy"].(map[string]any)["via"] != "default" {
		t.Errorf("default policy: %v", d)
	}

	now := time.Now().UTC().Truncate(time.Minute)
	window := func(start time.Time, extra string) string {
		return fmt.Sprintf(`{"trigger":"recurring","recurrence":"daily","window_start":"%s","window_minutes":60,"timezone":"UTC"%s}`, start.Format("15:04"), extra)
	}
	f.hostPolicy("Night shift 10.20.30.40", window(now.Add(3*time.Hour), ""))
	d = explain()
	next, _ := d["window_next"].(map[string]any)
	if d["trigger"] != "recurring" || codes(d, "blockers") != "outside_maintenance_window" || d["can_submit_now"] != false || d["window_now"] != nil || next["start"] != now.Add(3*time.Hour).Format(time.RFC3339) || next["end"] != now.Add(4*time.Hour).Format(time.RFC3339) {
		t.Errorf("closed window: %v", d)
	}
	if d["policy"].(map[string]any)["via"] != "host" || untrusted(d)["policy_name"] != "Night shift 10.20.30.40" {
		t.Errorf("policy: %v", d)
	}
	r := f.callWithArgs(f.token, "preview_selected_updates", f.args("preview_selected_updates"))
	refused := toolError(t, f.submit(patchData(t, r)["preview_id"].(string)))
	if !strings.Contains(refused, next["start"].(string)) {
		t.Errorf("submit names another window: %s", refused)
	}

	f.exec(`UPDATE policies SET settings=jsonb_build_object('version',1,'schedule',$2::jsonb,'approval','{"approver_must_differ":true}'::jsonb) WHERE id=(SELECT policy_id FROM policy_assignments WHERE target_id=$1)`, f.host, window(now.Add(-10*time.Minute), `,"patch_delay_type":"delayed","delay_minutes":120`))
	d = explain()
	open, _ := d["window_now"].(map[string]any)
	if codes(d, "blockers") != "starts_after_window" || open["end"] != now.Add(50*time.Minute).Format(time.RFC3339) || d["window_next"].(map[string]any)["start"] != now.Add(24*time.Hour-10*time.Minute).Format(time.RFC3339) || d["second_person_must_approve"] != true {
		t.Errorf("open window with a long delay: %v", d)
	}
	f.exec(`DELETE FROM policy_assignments WHERE target_id=$1`, f.host)

	run := uuid.NewString()
	f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at) VALUES($1,$2,$1,'patch_all','running',now(),now())`, run, f.host)
	d = explain()
	if b := rows(d, "blockers"); len(b) != 1 || b[0]["code"] != "active_run" || b[0]["run_id"] != run {
		t.Errorf("active run: %v", d)
	}
	f.exec(`DELETE FROM patch_runs WHERE id=$1`, run)

	for _, tc := range []struct{ set, undo, want string }{
		{`read_only_at=now()`, `read_only_at=NULL`, "read_only_host"},
		{`license_refused_platform='linux'`, `license_refused_platform=NULL`, "licence_refused"},
		{`package_manager='pacman'`, `package_manager='apt'`, "unsupported_package_manager"},
		{`os_type='Windows Server 2025', agent_version='1.0.0'`, `os_type='Ubuntu', agent_version=NULL`, "agent_too_old"},
	} {
		f.exec(`UPDATE hosts SET `+tc.set+` WHERE id=$1`, f.host)
		if got := codes(explain(), "blockers"); got != tc.want {
			t.Errorf("%s: %q", tc.want, got)
		}
		toolError(t, f.callWithArgs(f.token, "preview_selected_updates", f.args("preview_selected_updates")))
		f.exec(`UPDATE hosts SET `+tc.undo+` WHERE id=$1`, f.host)
	}

	const rule = `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, jsonb_build_object('version',1,'actions',jsonb_build_array(jsonb_build_object('phase','pre','kind','guest_snapshot','on_failure',$2::text,'keep_days',3)))) ON CONFLICT (host_id) DO UPDATE SET settings=EXCLUDED.settings`
	f.exec(rule, f.host, "continue")
	if d = explain(); codes(d, "warnings") != "snapshot_may_be_missing" || codes(d, "blockers") != "" || untrusted(rows(d, "warnings")[0])["detail"] == "" {
		t.Errorf("snapshot not ready, may patch: %v", d)
	}
	f.exec(rule, f.host, "stop")
	if d = explain(); codes(d, "blockers") != "snapshot_not_ready" {
		t.Errorf("snapshot not ready, must not patch: %v", d)
	}
	var runs int
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&runs); err != nil || runs != 0 {
		t.Errorf("explaining created a run: %d %v", runs, err)
	}
}

func TestRefusalsNameTheirCauseAsUntrusted(t *testing.T) {
	f := newToolsFixture(t)
	f.exec(`UPDATE hosts SET os_type='Windows Server 2025',package_manager='winget',agent_version='2.1.8' WHERE id=$1`, f.host)
	got := toolError(t, f.callWithArgs(f.token, "preview_selected_updates", f.args("preview_selected_updates")))
	before, after, found := strings.Cut(got, `{"untrusted":`)
	if !found || strings.Contains(before, f.names) || !strings.Contains(after, f.names) || !strings.Contains(after, `"reason":"no_winget_id"`) || !strings.Contains(before, untrustedNotice) {
		t.Errorf("preview: %s", got)
	}
	f.exec(`UPDATE host_packages SET winget_id='Fixture.App' WHERE host_id=$1`, f.host)
	id := f.preview()
	f.exec(`UPDATE host_packages SET winget_id=NULL WHERE host_id=$1`, f.host)
	first := toolError(t, f.submit(id))
	if !strings.Contains(first, f.names) || !strings.Contains(first, "no_winget_id") || !strings.Contains(first, "no job was created") {
		t.Errorf("submit: %s", first)
	}
	if again := toolError(t, f.submit(id)); again != first {
		t.Errorf("replay: %s\nfirst: %s", again, first)
	}
}

func TestFullPageStaysReadable(t *testing.T) {
	f := newFleet(t)
	f.exec(`INSERT INTO hosts(id,friendly_name,hostname,os_type,os_version,api_id,api_key,updated_at,last_update,status)
		SELECT $1||i, repeat('h',230)||i, repeat('n',230)||i, 'Debian GNU/Linux', '12', $1||i, $1||i, now(), now(), 'active' FROM generate_series(1,120) i`, f.group)
	f.exec(`INSERT INTO host_group_memberships(id,host_id,host_group_id) SELECT $1||'m'||i, $1||i, $1 FROM generate_series(1,120) i`, f.group)
	seen := map[string]bool{}
	offset := 0.0
	for range 10 {
		r := f.callWithArgs(f.token, "list_hosts", map[string]any{"group_id": f.group, "limit": 100, "offset": offset})
		var out struct {
			Result struct {
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || len(out.Result.Content) != 1 {
			t.Fatal(err, r.Body.String())
		}
		if n := len(out.Result.Content[0].Text); n >= 50000 {
			t.Errorf("a page has %d characters", n)
		}
		d := patchData(t, r)
		for _, h := range rows(d, "hosts") {
			if seen[h["id"].(string)] {
				t.Errorf("%v is listed twice", h["id"])
			}
			seen[h["id"].(string)] = true
		}
		if d["has_more"] != true {
			break
		}
		offset = d["next_offset"].(float64)
	}
	if len(seen) != 120 {
		t.Errorf("%d of 120 hosts", len(seen))
	}
}

func TestExplainAgreesWithSubmitWhenAnotherRunIsActive(t *testing.T) {
	for _, tc := range []struct {
		name, settings string
		accepted       bool
		startShown     bool
	}{
		{"queued at once", `{"version":1}`, false, true},
		{"second approver", `{"version":1,"approval":{"approver_must_differ":true}}`, true, false},
		{"manual delay", `{"version":1,"schedule":{"patch_delay_type":"delayed","delay_minutes":30}}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newToolsFixture(t)
			policyID, run := uuid.NewString(), uuid.NewString()
			f.exec(`INSERT INTO policies (id, name, settings) VALUES ($1, 'active run test', $2::jsonb)`, policyID, tc.settings)
			f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, policyID, f.host)
			f.exec(`INSERT INTO patch_runs(id,host_id,job_id,patch_type,status,created_at,updated_at) VALUES($1,$2,$1,'patch_all','running',now(),now())`, run, f.host)
			d := patchData(t, f.callWithArgs(f.token, "explain_host_patching", map[string]any{"host_id": f.host}))
			r := f.submit(f.preview())
			if accepted := strings.Contains(r.Body.String(), `"submission_state"`); accepted != tc.accepted || d["can_submit_now"] != accepted {
				t.Errorf("explain says %v, submit accepted = %v: %s", d["can_submit_now"], accepted, r.Body.String())
			}
			key := "blockers"
			if tc.accepted {
				key = "warnings"
			}
			list := rows(d, key)
			if len(list) != 1 || list[0]["run_id"] != run || list[0]["message"] == "" {
				t.Errorf("%s: %v", key, d)
			}
			if _, shown := d["assistant_run_would_start"]; shown != tc.startShown {
				t.Errorf("assistant_run_would_start: %v", d["assistant_run_would_start"])
			}
		})
	}
}

func TestCleanLine(t *testing.T) {
	const url, ip, secret = "[URL removed]", "[IP address removed]", "[secret removed]"
	for in, want := range map[string]string{
		"E: Failed to fetch https://u:p@repo.example/a?t=1 404":   "E: Failed to fetch " + url + " 404",
		"ht\x07tp://repo.example/a":                               url,
		`get http:\/\/repo.example\/a b`:                          "get " + url + " b",
		"connect to 10.0.0.1:3142 (10.0.0.1)":                     "connect to " + ip + " (" + ip + ")",
		"route to fe80::1%eth0 and [2001:db8::1]:443.":            "route to " + ip + " and " + ip + ".",
		"node-10.20.30.40.internal is down":                       "node-" + ip + ".internal is down",
		"host_10.0.0.5 eth10.0.0.5x":                              "host_" + ip + " eth" + ip + "x",
		"range 10.0.0.1-10.0.0.9 and 10.1.0.0/16":                 "range " + ip + "-" + ip + " and " + ip + "/16",
		"range fe80::1-fe80::9 via_fe80::7x":                      "range " + ip + "-" + ip + " via_" + ip + "x",
		"full 2001:db8:0:0:0:0:0:1 end":                           "full " + ip + " end",
		"mapped ::ffff:10.0.0.1 end":                              "mapped " + ip + " end",
		"wide １０．０．０．５ end":                                       "wide " + ip + " end",
		"name ip-10-0-0-5.ec2.internal":                           "name ip-" + ip + ".ec2.internal",
		"hex 0x0a000005 end":                                      "hex " + ip + " end",
		"password=hunter2 token: 'a b' apikey=\"x\"":              "password=" + secret + " token: " + secret + " apikey=" + secret,
		"password:\thunter2":                                      "password: " + secret,
		"password\t=\thunter2 x":                                  "password = " + secret + " x",
		"pwd=a pass: b db_pass=c credential=d credentials: e":     "pwd=" + secret + " pass: " + secret + " db_pass=" + secret + " credential=" + secret + " credentials: " + secret,
		"private_key=a secret_id=b AWS_SECRET_ACCESS_KEY=c":       "private_key=" + secret + " secret_id=" + secret + " AWS_SECRET_ACCESS_KEY=" + secret,
		"run --password x --api-key 'a b' -pass y now":            "run --password " + secret + " --api-key " + secret + " -pass " + secret + " now",
		"curl -u me:pw file":                                      "curl -u " + secret + " file",
		"clone deploy:p@ss@repo.example/x failed":                 "clone " + secret + "@repo.example/x failed",
		`{\"password\":\"hunter 2\",\"a\":1}`:                     `{"password":` + secret + `,"a":1}`,
		`{"password":"hunter 2","a":1}`:                           `{"password":` + secret + `,"a":1}`,
		`{\\\"token\\\":\\\"two words\\\"}`:                       `{"token":` + secret + `}`,
		"password=\"never closed":                                 "password=" + secret,
		"Authorization: Bearer abcdefgh1234":                      "Authorization: " + secret,
		"Authorization: Digest username=\"a\", response=\"b\"":    "Authorization: " + secret,
		"authorization=ApiKey abc def":                            "authorization=" + secret,
		"sent Bearer abcdefgh1234 twice":                          "sent Bearer " + secret + " twice",
		"found ghp_abcdefghij1234567890 and glpat-abcdefghij12":   "found " + secret + " and " + secret,
		"key AKIAIOSFODNN7EXAMPLE xoxb-1234-abcdef end":           "key " + secret + " " + secret + " end",
		"jwt eyJhbGciOi.eyJzdWIi.c2lnbmF0 end":                    "jwt " + secret + " end",
		"zero\u200bwidth pass\u200bword=x":                        "zerowidth password=" + secret,
		"half-width 10｡0｡0｡5 and 10。0。0。6":                        "half-width " + ip + " and " + ip,
		"Cookie: a=b; c=d":                                        "Cookie: " + secret,
		"set-cookie=sid=1; Path=/":                                "set-cookie=" + secret,
		"session=abc session_id=def PHPSESSID=ghi":                "session=" + secret + " session_id=" + secret + " PHPSESSID=" + secret,
		"auth=abc sig=def signature: ghi --cookie jkl":            "auth=" + secret + " sig=" + secret + " signature: " + secret + " --cookie " + secret,
		"author: Bob, design: new, obsession: none":               "author: Bob, design: new, obsession: none",
		"std::string at 12:34:56 in Perl::Module":                 "std::string at 12:34:56 in Perl::Module",
		"openssl 3.0.2-0ubuntu1.18 needs 24 MB":                   "openssl 3.0.2-0ubuntu1.18 needs 24 MB",
		"error 0x80070005 and 0x80240017":                         "error 0x80070005 and 0x80240017",
		"kernel 6.8.0-31 of 2026-01-11 passed: 3 of 3":            "kernel 6.8.0-31 of 2026-01-11 passed: 3 of 3",
		"basic authentication failed, NO_PUBKEY 871920D1991BC93C": "basic authentication failed, NO_PUBKEY 871920D1991BC93C",
	} {
		if got := cleanLine(in, 500); got != want {
			t.Errorf("%q:\n got %q\nwant %q", in, got, want)
		}
	}
	if got := cleanLine(strings.Repeat("x", 50), 10); got != strings.Repeat("x", 10)+"…[truncated]" {
		t.Errorf("limit: %q", got)
	}
}

func TestCleanLineIsQuickOnLongLines(t *testing.T) {
	for _, part := range []string{"a", "1.", "a:", "::", "1-", "pass", "password=", "\\", `"`, "a:b@", "http:/", "0x0a", "Authorization ", "--a-", "fe80:"} {
		line := strings.Repeat(part, 400000/len(part))
		start := time.Now()
		cleanLine(line, 400)
		if took := time.Since(start); took > 4*time.Second {
			t.Errorf("400 KB of %q took %v", part, took)
		}
	}
}

func TestCleanLineCutsLongInputBetweenValues(t *testing.T) {
	const cut = "…[truncated]"
	pad := strings.Repeat("https://h/x ", maxLineInput/12)
	for name, in := range map[string]string{
		"credentials before a host": pad[:len(pad)-10] + " deploy:hunter2hunter2@repo.example end",
		"address":                   pad[:len(pad)-5] + " 10.20.30.40 end",
		"one long value":            "deploy:hunter2" + strings.Repeat("x", 2*maxLineInput) + "@repo.example",
	} {
		for shift := range 40 {
			got := cleanLine(strings.Repeat("z", shift)+" "+in, 1<<20)
			if strings.Contains(got, "hunter") || strings.Contains(got, "deploy") || strings.Contains(got, "10.2") || !strings.HasSuffix(got, cut) {
				t.Fatalf("%s, shifted by %d: …%s", name, shift, got[max(0, len(got)-80):])
			}
		}
	}
	if got := cleanLine("token=\""+strings.Repeat("word ", maxLineInput)+"\"", 400); got != "token=[secret removed]"+cut {
		t.Errorf("a cut quoted value: %q", got)
	}
}

func TestTextCutBeforeCleaningLosesItsLastWord(t *testing.T) {
	for name, tc := range map[string]struct{ value, piece string }{
		"password":      {"deploy:hunter2hunter2@repo.example", "hunter"},
		"password pair": {"password=hunter2hunter2", "hunter"},
		"IPv4":          {"10.20.30.40", "10."},
		"IPv6":          {"2001:db8:0:0:0:0:0:17", "2001"},
	} {
		for visible := 1; visible <= len(tc.value); visible++ {
			line := func(limit int) string {
				text := strings.Repeat("é", limit-visible-1) + " " + tc.value + " tail"
				return string([]rune(text)[:limit])
			}
			evidence := line(patchfailure.MaxEvidenceRunes)
			cause := "unknown"
			_, got := runFailure("failed", &cause, &evidence)
			if got == nil || strings.Contains(*got, tc.piece) || !strings.HasPrefix(*got, "é") {
				t.Fatalf("evidence with %d characters of the %s: %v", visible, name, got)
			}
			detail := line(store.AttentionDetailRunes)
			item := attentionView(store.AttentionItem{Kind: store.AttentionKindHost, Reasons: []store.AttentionReason{{Code: store.ReasonRebootNeeded, Detail: detail}}})
			if d := item.Reasons[0].Untrusted.Detail; strings.Contains(d, tc.piece) || !strings.HasPrefix(d, "é") {
				t.Fatalf("reboot reason with %d characters of the %s: %q", visible, name, d)
			}
		}
	}
	short, cause := "No space left on device", "disk_full"
	if _, got := runFailure("failed", &cause, &short); got == nil || *got != short {
		t.Errorf("a short line changed: %v", got)
	}
	endless := strings.Repeat("x", patchfailure.MaxEvidenceRunes)
	if _, got := runFailure("failed", &cause, &endless); got != nil {
		t.Errorf("one cut word is shown: %q", *got)
	}
}

func TestExplainNamesAPlannedRestart(t *testing.T) {
	if raw, err := os.ReadFile("testdata/tools_list.golden"); err != nil || !strings.Contains(string(raw), "reboot: a planned restart comes first; no start means it is due now; see window_next for patching") {
		t.Errorf("the description does not explain the kind reboot: %v", err)
	}
	f := newToolsFixture(t)
	now := time.Now().UTC().Truncate(time.Minute)
	f.hostPolicy("window", fmt.Sprintf(`{"trigger":"recurring","recurrence":"daily","window_start":"%s","window_minutes":60,"timezone":"UTC"}`, now.Add(5*time.Hour).Format("15:04")))
	f.exec(`INSERT INTO host_reboots(id,host_id,status,source,scheduled_at) VALUES($1,$2,'queued','manual',$3)`, uuid.NewString(), f.host, now.Add(2*time.Hour))
	explain := func() (next, window map[string]any) {
		t.Helper()
		d := patchData(t, f.callWithArgs(f.token, "explain_host_patching", map[string]any{"host_id": f.host}))
		next, _ = d["next"].(map[string]any)
		window, _ = d["window_next"].(map[string]any)
		return next, window
	}
	next, window := explain()
	if next["kind"] != "reboot" || next["start"] != now.Add(2*time.Hour).Format(time.RFC3339) || window["start"] != now.Add(5*time.Hour).Format(time.RFC3339) {
		t.Errorf("planned restart: %v, window %v", next, window)
	}
	f.exec(`UPDATE host_reboots SET scheduled_at=now() - interval '1 minute' WHERE host_id=$1`, f.host)
	if next, window = explain(); next["kind"] != "reboot" || next["start"] != nil || window["start"] == nil {
		t.Errorf("restart that is due: %v, window %v", next, window)
	}
}

func TestRunsNameTheAPICredential(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	with := f.run("a", "completed", "2026-01-11 01:00", `triggered_by_user_id=$2, api_credential_id='credential-id-marker', api_credential_name=$3`, f.user, "Ansible\u202e nightly")
	without := f.run("a", "completed", "2026-01-11 02:00", `triggered_by_user_id=$2`, f.user)
	list := f.callWithArgs(f.token, "list_patch_runs", map[string]any{"group_id": f.group})
	seen := map[string]map[string]any{}
	for _, r := range rows(patchData(t, list), "runs") {
		seen[r["run_id"].(string)] = untrusted(r)
	}
	for id, want := range map[string]any{with: "Ansible nightly", without: nil} {
		one := f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": id})
		for tool, u := range map[string]map[string]any{"list_patch_runs": seen[id], "get_patch_run": untrusted(patchData(t, one))} {
			if u["api_credential"] != want || u["requested_by"] != f.user {
				t.Errorf("%s: %v, want credential %v", tool, u, want)
			}
		}
		if strings.Contains(one.Body.String()+list.Body.String(), "credential-id-marker") {
			t.Error("the credential's ID is returned")
		}
	}
}

func TestAValidationUsedWithoutApprovalIsNotCalledApproved(t *testing.T) {
	f := newFleet(t)
	f.host("a", "active", "1 minute", false)
	used := f.run("a", "approved", "2026-01-11 01:00", `dry_run=true, policy_snapshot='{"used_without_approval": true}'`)
	approved := f.run("a", "approved", "2026-01-11 01:30", `dry_run=true, approved_by_user_id=$2`, f.user)
	get := func(id string) map[string]any {
		t.Helper()
		return patchData(t, f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": id}))
	}
	if d := get(used); d["used_without_approval"] != true || !strings.Contains(d["next_step"].(string), "used for a patch run") || strings.Contains(strings.ToLower(d["next_step"].(string)), "approved.") {
		t.Errorf("used, no run yet: %v", d)
	}
	if d := get(approved); d["used_without_approval"] != nil || !strings.HasPrefix(d["next_step"].(string), "Approved.") {
		t.Errorf("approved, no run yet: %v", d)
	}
	for _, id := range []string{used, approved} {
		f.run("a", "completed", "2026-01-11 03:00", `validation_run_id=$2`, id)
	}
	if d := get(used); d["approved_run_id"] != nil || d["used_validation_run_id"] != used || d["run_id"] == used || d["status"] != "completed" {
		t.Errorf("used for a run: %v", d)
	}
	if d := get(approved); d["approved_run_id"] != approved || d["used_validation_run_id"] != nil {
		t.Errorf("approved run: %v", d)
	}
	for _, r := range rows(f.data("list_patch_runs", map[string]any{"group_id": f.group, "status": "approved"}), "runs") {
		if want := any(true); (r["run_id"] == used) != (r["used_without_approval"] == want) {
			t.Errorf("list: %v", r)
		}
	}
}
