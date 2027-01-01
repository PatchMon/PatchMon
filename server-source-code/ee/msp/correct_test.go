package msp_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
)

// onlyAlpha is a server where every host belongs to one client, so staff and that client should see the same things.
func onlyAlpha(t *testing.T) (*rig, *world) {
	r := newRig(t, rigOptions{modules: allModules})
	w := newWorld(r)
	r.alpha = w.client(r, "alphamark")
	w.host(r, r.alpha, r.alpha.groupID)
	w.host(r, r.alpha, r.alpha.groupID)
	r.exec(`UPDATE hosts SET compliance_enabled = TRUE, docker_enabled = TRUE, read_only_at = now(), host_down_alerts_enabled = TRUE, credentials_reissued_at = now(), last_full_report_at = now(), notes = 'privatemark'`)
	r.exec("REFRESH MATERIALIZED VIEW mv_package_stats")
	return r, w
}

// fillEmpty gives every empty column of the client's tables a value, so a column that wrongly comes back blank shows.
func fillEmpty(t *testing.T, r *rig) {
	t.Helper()
	r.exec(`INSERT INTO patch_policies (id, name, patch_delay_type, updated_at) VALUES ('filled', 'filled', 'immediate', now())`)
	r.exec(`INSERT INTO patch_batches (id, max_concurrent) VALUES ('filled', 1)`)
	r.insert("auto_enrollment_tokens", map[string]any{"id": "filled", "token_name": "filled", "token_key": "filled", "token_secret": "filled", "allowed_ip_ranges": []string{}, "updated_at": "2026-01-01"})
	samples := map[string]string{
		"text": "md5(random()::text) || md5(random()::text)", "int2": "7", "int4": "7", "int8": "7", "float4": "7.5", "float8": "7.5", "jsonb": `'{"filled": true}'`, "timestamp": "now()", "timestamptz": "now()",
		"date": "current_date", "bytea": `'\x01'`, "_text": "'{filled}'",
	}
	rows, err := r.d.Raw(t.Context(), `SELECT c.table_name, c.column_name, c.udt_name FROM information_schema.columns c JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = 'public' AND t.table_type = 'BASE TABLE' ORDER BY 1, c.ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	viewed := map[string]bool{}
	for _, v := range msp.Views() {
		viewed[v.Name] = v.Where != msp.HiddenRows
	}
	var updates []string
	for rows.Next() {
		var table, column, typ string
		if err := rows.Scan(&table, &column, &typ); err != nil {
			t.Fatal(err)
		}
		if !viewed[table] {
			continue
		}
		set := `"` + column + `" = ` + samples[typ] + ` WHERE "` + column + `" IS NULL`
		if typ == "bool" {
			set = `"` + column + `" = TRUE`
		} else if slices.Contains([]string{"int2", "int4", "int8", "float4", "float8"}, typ) {
			set += ` OR "` + column + `" = 0`
		}
		updates = append(updates, `UPDATE "`+table+`" SET `+set)
	}
	for _, sql := range updates {
		if _, err := r.d.Exec(t.Context(), sql); err == nil {
			continue
		}
		// The rest are references; the comparison names whatever stays empty.
		for _, ref := range []string{"'filled'", "'patch'", "(SELECT min(id) FROM patch_runs)"} {
			if _, err := r.d.Exec(t.Context(), strings.Replace(sql, samples["text"], ref, 1)); err == nil {
				break
			}
		}
	}
}

// changedColumns is every column a client sees differently from the table. A column missing here must hold its real value.
// "all but" lists the real ones instead, for tables where a new column must stay hidden.
var changedColumns = map[string]string{
	"hosts": `api_key machine_id notes install_warning license_refused_platform host_down_alerts_enabled vuln_scan_enabled_at integrations_reapply_at read_only_released_at
		patch_reboot_pending_boot_time enrolment_token_id enrolment_machine_id credentials_reissued_at reported_host_id identity_conflict_at identity_fingerprint
		identity_fingerprint_changed_at identity_prev_fingerprint report_rejected_message report_rejected_reason
		docker_enabled compliance_enabled compliance_on_demand_only compliance_interval_sent compliance_interval_sent_at compliance_interval_recheck_at compliance_interval_sending_at compliance_interval_resent compliance_openscap_enabled compliance_docker_bench_enabled compliance_scanner_status
		compliance_scanner_updated_at compliance_default_profile_id packages_hash repos_hash interfaces_hash hostname_hash docker_hash compliance_hash`,
	"host_groups":  "description",
	"packages":     "description category latest_version created_at updated_at",
	"repositories": "all but id",
	"patch_runs": `shell_output error_message failure_evidence run_options batch_id policy_id policy_name policy_snapshot decline_reason
		triggered_by_user_id approved_by_user_id declined_by_user_id requested_by_user_id_snapshot requested_by_username_snapshot
		actions phase api_credential_id api_credential_name`,
	"patch_run_items":        "message",
	"update_history":         "error_message",
	"users":                  "all but id username first_name last_name is_active created_at updated_at",
	"role_permissions":       "all but id role can_view_dashboard can_view_hosts can_view_packages can_manage_patching can_reboot_hosts created_at updated_at",
	"settings":               "all but id update_interval reboots_enabled created_at updated_at",
	"host_security_findings": "data",
	"vuln_host_state":        "findings",
	"vuln_cves":              "rejected exploit_sources fixed_in_count windows_fixes_count fetched_at full_fetched_at",
	"vuln_inventories":       "inventory",
	"msp_clients":            "act_outside_window",
}

func TestEveryOtherColumnHoldsItsRealValue(t *testing.T) {
	r, _ := onlyAlpha(t)
	fillEmpty(t, r)
	r.exec("REFRESH MATERIALIZED VIEW mv_package_stats")
	client := viewRows(t, r, r.alpha)
	decode := func(rows []string) []map[string]any {
		out := make([]map[string]any, len(rows))
		for i, row := range rows {
			if err := json.Unmarshal([]byte(row), &out[i]); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	empty := map[string]bool{}
	for _, v := range msp.Views() {
		if v.Where == msp.HiddenRows {
			if len(client[v.Name]) != 0 {
				t.Errorf("%s has rows", v.Name)
			}
			continue
		}
		var keys []string
		if err := r.d.RawQueryRow(t.Context(), `SELECT array_agg(a.attname::text) FROM pg_index i JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
			WHERE i.indexrelid = (SELECT indexrelid FROM pg_index WHERE indrelid = ('public.' || $1)::regclass AND indisunique ORDER BY indisprimary DESC LIMIT 1)`, v.Name).Scan(&keys); err != nil {
			t.Fatal(err)
		}
		key := func(row map[string]any) string {
			var k []string
			for _, c := range keys {
				k = append(k, fmt.Sprint(row[c]))
			}
			return strings.Join(k, "|")
		}
		rows, err := r.d.Raw(t.Context(), `SELECT to_jsonb(t)::text FROM public.`+v.Name+` t`)
		if err != nil {
			t.Fatal(err)
		}
		var raw []string
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			raw = append(raw, row)
		}
		real := map[string]map[string]any{}
		for _, row := range decode(raw) {
			real[key(row)] = row
		}
		changed := map[string]bool{}
		for _, row := range decode(client[v.Name]) {
			table := real[key(row)]
			if table == nil {
				t.Errorf("%s: a row that is not in the table", v.Name)
				continue
			}
			for c, want := range table {
				if want == nil {
					empty[v.Name+"."+c] = true
				}
				if got, ok := row[c]; !ok || fmt.Sprint(got) != fmt.Sprint(want) {
					changed[c] = true
				}
			}
		}
		if len(client[v.Name]) == 0 {
			t.Errorf("%s has no rows, so nothing was compared", v.Name)
		}
		got := sortedKeys(changed)
		want := strings.Fields(changedColumns[v.Name])
		if len(want) > 1 && want[0] == "all" {
			real := want[2:]
			want = nil
			for _, c := range columnsOf(t, r, v.Name) {
				if !slices.Contains(real, c) {
					want = append(want, c)
				}
			}
		}
		if !slices.Equal(got, slices.Sorted(slices.Values(want))) {
			t.Errorf("%s: columns that differ from the table:\n got %s\nwant %s", v.Name, strings.Join(got, " "), strings.Join(want, " "))
		}
	}
	if got := sortedKeys(empty); len(got) > 0 {
		t.Errorf("not compared, because the test could not fill them: %v", got)
	}
}

func columnsOf(t *testing.T, r *rig, table string) (out []string) {
	t.Helper()
	if err := r.d.RawQueryRow(t.Context(), `SELECT array_agg(column_name::text) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1`, table).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// allowedDifferences are the fields that a client gets differently from staff on the same data, on any page.
var allowedDifferences = strings.Fields(`
	notes machine_id install_warning host_down_alerts_enabled credentials_reissued_at reported_host_id host_id_mismatch identity_conflict_at
	report_rejected_reason report_rejected_message docker_enabled compliance_enabled compliance_on_demand_only
	reboot_available reboot_schedulable reboot_unavailable_reason reboot_unavailable_message reboot_unavailable_fix
	shell_output error_message evidence message decline_reason policy_name policy_snapshot
	triggered_by_username approved_by_username declined_by_username can_approve second_person_required
	latest_version description category repoUrl repoName repoType sourceRepoName source_repo_name`)

// allowedOnOnePage are differences that would hide a mistake if they were allowed everywhere.
var allowedOnOnePage = []string{
	"patching/runs .runs[].approval.reason",
	"patching/runs/{id} .approval.reason",
	"patching/dashboard .recent_runs[].own",
	"patching/dashboard .active_runs[].own",
	"patching/runs .runs[].own",
	"patching/runs/{id} .own",
	"host-groups ",
	"packages/categories/list ",
	"dashboard/stats .cards.totalUsers",
	"dashboard/stats .cards.totalHostGroups",
	"dashboard/hosts/facets .values",
	"dashboard/hosts/facets .distinct",
	"vulnerabilities/hosts .items[].findings",
	"vulnerabilities/hosts/{id} .host.findings",
	"vulnerabilities/hosts/{id} .host.scan_block",
	"vulnerabilities/hosts/{id} .host.scan_progress",
	"vulnerabilities/hosts/{id} .host.no_coverage",
	"vulnerabilities/hosts/{id} .findings",
	"vulnerabilities/hosts/{id} .users",
	"vulnerabilities/hosts/{id} .unmanaged",
	"vulnerabilities/hosts/{id} .collector_errors[].collector",
	"vulnerabilities/hosts/{id} .collector_errors[].error",
	"vulnerabilities/hosts/{id} .firewall.rules",
	"vulnerabilities/findings .items",
	"vulnerabilities/findings .total",
}

func compareAnswers(path string, staff, client any, out map[string]string) {
	switch x := staff.(type) {
	case map[string]any:
		y, ok := client.(map[string]any)
		if !ok {
			out[path] = fmt.Sprintf("staff object, client %.60v", client)
			return
		}
		for k := range y {
			if _, ok := x[k]; !ok {
				out[path+"."+k] = fmt.Sprintf("only the client gets it: %.60v", y[k])
			}
		}
		for k, v := range x {
			if w, ok := y[k]; ok {
				compareAnswers(path+"."+k, v, w, out)
			} else {
				out[path+"."+k] = fmt.Sprintf("only staff get it: %.60v", v)
			}
		}
	case []any:
		y, ok := client.([]any)
		if !ok || len(x) != len(y) {
			out[path] = fmt.Sprintf("staff %d items, client %.60v", len(x), client)
			return
		}
		order := func(l []any) {
			sort.SliceStable(l, func(i, j int) bool { return itemKey(l[i]) < itemKey(l[j]) })
		}
		order(x)
		order(y)
		for i := range x {
			compareAnswers(path+"[]", x[i], y[i], out)
		}
	default:
		if fmt.Sprint(staff) != fmt.Sprint(client) {
			out[path] = fmt.Sprintf("staff %.60v, client %.60v", staff, client)
		}
	}
}

func itemKey(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return fmt.Sprint(v)
	}
	for _, k := range []string{"id", "host_id", "hostId", "cve_id", "name"} {
		if s, ok := m[k].(string); ok {
			return s + fmt.Sprint(m["ref"], m["kind"])
		}
	}
	return ""
}

func TestClientPagesMatchStaffExceptWhereListed(t *testing.T) {
	r, _ := onlyAlpha(t)
	staffToken := r.login(staff + "-admin")
	seen := map[string]bool{}
	for _, p := range pageRequests(r.alpha) {
		if p == "msp/me" || p == "permissions/user-permissions" {
			continue
		}
		a, b := r.do(staffToken, http.MethodGet, "/api/v1/"+p, ""), r.do(r.alpha.token, http.MethodGet, "/api/v1/"+p, "")
		if a.Code != http.StatusOK || b.Code != http.StatusOK {
			t.Errorf("%s: staff %d, client %d", p, a.Code, b.Code)
			continue
		}
		var x, y any
		if json.Unmarshal([]byte(timestamps.ReplaceAllString(a.Body.String(), "T")), &x) != nil || json.Unmarshal([]byte(timestamps.ReplaceAllString(b.Body.String(), "T")), &y) != nil {
			t.Fatalf("%s: not JSON", p)
		}
		found := map[string]string{}
		compareAnswers("", x, y, found)
		for path, how := range found {
			field := path[strings.LastIndexAny(path, ".]")+1:]
			route, _, _ := strings.Cut(p, "?")
			for _, id := range r.alpha.ids() {
				route = strings.ReplaceAll(route, id, "{id}")
			}
			switch where := route + " " + path; {
			case field == "disconnected_seconds_ago":
			case slices.Contains(allowedDifferences, field):
				seen[field] = true
			case slices.Contains(allowedOnOnePage, where):
				seen[where] = true
			default:
				t.Errorf("%s: %s", where, how)
			}
		}
	}
	for _, d := range slices.Concat(allowedDifferences, allowedOnOnePage) {
		if !seen[d] {
			t.Errorf("%s is on the list of differences but came back the same", d)
		}
	}
}

func TestRegisterInstallsTheHook(t *testing.T) {
	newRig(t, rigOptions{modules: allModules})
	if registeredHook == nil {
		t.Fatal("ee.Register left client users without a hook")
	}
	if a := registeredHook.Access(http.MethodGet, "/api/v1/hosts/options"); a != clientscope.ClientPool {
		t.Errorf("the registered hook answers %d for the hosts list", a)
	}
}

func TestAFilterCannotRunOnHiddenRows(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	d := clientDB(t, r, r.alpha)
	ctx := r.alpha.scoped(t.Context())
	var n int
	if err := d.RawQueryRow(ctx, `SELECT count(*) FROM hosts WHERE 1 / (CASE WHEN friendly_name = 'alphamark-host' THEN 1 ELSE 0 END) = 1`).Scan(&n); err != nil || n != 2 {
		t.Errorf("a filter saw rows the client may not see: %d %v", n, err)
	}
	var open []string
	if err := d.RawQueryRow(ctx, `SELECT array_agg(relname::text) FROM pg_class WHERE relnamespace = pg_my_temp_schema() AND relkind = 'v'
		AND NOT 'security_barrier=true' = ANY(COALESCE(reloptions, '{}'))`).Scan(&open); err != nil || len(open) > 0 {
		t.Errorf("views without security_barrier: %v %v", open, err)
	}
}

func TestClientPoolStaysSmall(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	if n := clientDB(t, r, r.alpha).MaxConns(); n != 5 {
		t.Errorf("a client pool may open %d connections, want 5", n)
	}
}

// TestSharedStateReadsTheNormalDatabase reads the source: the licence and the settings cache outlive the request that fills
// them, and only an expiry in the middle of a client's request would show a wrong connection.
func TestSharedStateReadsTheNormalDatabase(t *testing.T) {
	for file, lines := range map[string][]string{
		"../../internal/server/router.go": {"hostctx.NewConfigResolver(cfg, resolved, store.NewSettingsStore(normalDB).GetFirst)", "store.NewLicenseStore(normalDB)", "normalDB = db"},
		"../../cmd/server/main.go":        {"var licDB database.DBProvider = db", "store.NewLicenseStore(licDB)"},
	} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range lines {
			if !strings.Contains(string(src), line) {
				t.Errorf("%s no longer has %q", file, line)
			}
		}
	}
}
