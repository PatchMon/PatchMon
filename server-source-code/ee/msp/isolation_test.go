package msp_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/ee/msp"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
)

var (
	routeParam = regexp.MustCompile(`\{[^}]+\}`)
	timestamps = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?`)
	allModules = []string{"msp", "pmvas"}
)

// contractRoutes are the routes a client user may call, written out again so that opening a route by accident fails here.
var contractRoutes = strings.Fields(`
GET:auth/profile PUT:auth/profile GET:me/context PUT:auth/change-password POST:auth/heartbeat GET:auth/sessions DELETE:auth/sessions
DELETE:auth/sessions/{sessionId} GET:auth/trusted-devices DELETE:auth/trusted-devices DELETE:auth/trusted-devices/{id} GET:tfa/setup
POST:tfa/verify-setup POST:tfa/disable GET:tfa/status POST:tfa/regenerate-backup-codes GET:user/preferences PATCH:user/preferences
GET:dashboard-preferences PUT:dashboard-preferences GET:dashboard-preferences/defaults GET:dashboard-preferences/layout PUT:dashboard-preferences/layout
GET:settings/public
GET:permissions/user-permissions GET:msp/me GET:dashboard/stats GET:dashboard/navigation-stats GET:dashboard/host-filter-options GET:dashboard/hosts
GET:dashboard/hosts/facets GET:dashboard/host-counts GET:dashboard/hosts/{hostId}
GET:dashboard/recent-collection GET:hosts/options GET:hosts/{hostId}/next-activity GET:ws/status GET:ws/status/{apiId} GET:host-groups
GET:packages GET:packages/categories/list GET:packages/{packageId} GET:packages/{packageId}/activity GET:packages/{packageId}/hosts
GET:patching/dashboard GET:patching/runs GET:patching/runs/{id}
GET:vulnerabilities/summary GET:vulnerabilities/cves GET:vulnerabilities/cves/{id} GET:vulnerabilities/packages GET:vulnerabilities/hosts
GET:vulnerabilities/hosts/{hostId} GET:vulnerabilities/findings
POST:patching/trigger POST:patching/runs/{id}/approve POST:patching/runs/{id}/decline POST:patching/runs/{id}/retry POST:patching/runs/{id}/stop
POST:hosts/{hostId}/reboot`)

type routeKey = [2]string

func walk(t *testing.T, r *rig) []routeKey {
	t.Helper()
	var out []routeKey
	err := chi.Walk(r.h.(chi.Routes), func(method, pattern string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		out = append(out, routeKey{method, pattern})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// checkSessionRoutes finds the routes that ask for a session by their middleware, wherever they are mounted.
func checkSessionRoutes(t *testing.T, r *rig) {
	t.Helper()
	name := func(mw func(http.Handler) http.Handler) string {
		return runtime.FuncForPC(reflect.ValueOf(mw).Pointer()).Name()
	}
	inside, outside := 0, 0
	err := chi.Walk(r.h.(chi.Routes), func(method, pattern string, _ http.Handler, mws ...func(http.Handler) http.Handler) error {
		for i, mw := range mws {
			if !strings.Contains(name(mw), "AuthWithSessionCheck") {
				continue
			}
			if strings.HasPrefix(pattern, "/api/v1/ai/") || strings.HasPrefix(pattern, "/api/v1/support/") {
				outside++
			} else {
				inside++
			}
			if i+1 == len(mws) || !strings.Contains(name(mws[i+1]), "ClientScope") {
				t.Errorf("%s %s asks for a session and does not check for a client user directly after it", method, pattern)
			}
		}
		return nil
	})
	if err != nil || inside < 250 || outside < 3 {
		t.Fatalf("%d session routes and %d outside the main group: the walk is not covering the router: %v", inside, outside, err)
	}
}

func (o *owner) ids() []string {
	out := slices.Concat(o.hosts, o.apis, o.runs, []string{o.pkgID, o.mark + "-pkg", o.groupID, o.repoID, strings.ToUpper(o.cve)})
	for _, id := range []string{o.clientID, o.userID, o.sessionID} {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

func fill(pattern, id string) string {
	return strings.ReplaceAll(routeParam.ReplaceAllString(pattern, url.PathEscape(id)), "*", "x")
}

func leaks(body string, marks []string) string {
	low := strings.ToLower(body)
	for _, m := range marks {
		if i := strings.Index(low, m); i >= 0 {
			return m + " in ..." + body[max(0, i-80):min(len(body), i+80)]
		}
	}
	return ""
}

func TestAllowListMatchesTheContractAndTheRouter(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	registered := map[routeKey]bool{}
	mspMounted := false
	for _, k := range walk(t, r) {
		registered[k] = true
		mspMounted = mspMounted || strings.HasPrefix(k[1], "/api/v1/msp/")
	}
	want := map[routeKey]bool{}
	for _, f := range contractRoutes {
		method, path, _ := strings.Cut(f, ":")
		want[routeKey{method, "/api/v1/" + path}] = true
	}
	for k, access := range msp.ClientRoutes() {
		if !want[k] {
			t.Errorf("%v is open to client users but not in the contract", k)
		}
		if action := strings.HasPrefix(k[1], "/api/v1/patching/") && k[0] == http.MethodPost || strings.HasSuffix(k[1], "/reboot"); action != (access == clientscope.ClientAction) || access == clientscope.Refused {
			t.Errorf("%v has access %d", k, access)
		}
		if !registered[k] && (mspMounted || k[1] != "/api/v1/msp/me") {
			t.Errorf("%v is on the list but the router has no such route", k)
		}
		delete(want, k)
	}
	for k := range want {
		t.Errorf("%v is in the contract but closed", k)
	}
}

func TestEveryRouteAsEachClient(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, shared, unmapped := seedAll(r)
	open := msp.ClientRoutes()
	routes := walk(t, r)
	checkSessionRoutes(t, r)
	r.exec(`INSERT INTO mcp_settings (id, enabled) VALUES (1, true) ON CONFLICT (id) DO UPDATE SET enabled = true`)
	if rec := r.do("", http.MethodPost, "/oauth/authorize", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("MCP is not on: %d %s", rec.Code, rec.Body.String())
	}
	before := tableHashes(t, r)
	r.queryErrors()
	for _, c := range []struct {
		me    *owner
		other *owner
	}{{r.alpha, r.beta}, {r.beta, r.alpha}} {
		marks := []string{c.other.mark, shared.mark, unmapped.mark, staff, private}
		foreign := slices.Concat(c.other.ids(), shared.ids(), unmapped.ids(), []string{w.staffID, w.straySide})
		closed, served, elsewhere := 0, 0, 0
		for _, k := range routes {
			method, pattern := k[0], k[1]
			anon := r.do("", method, fill(pattern, foreign[0]), "{}")
			session := anon.Code == http.StatusUnauthorized && strings.TrimSpace(anon.Body.String()) == `{"error":"Unauthorized"}`
			for i, id := range foreign {
				if i > 0 && !strings.Contains(pattern, "{") {
					break
				}
				r.exec(`UPDATE user_sessions SET is_revoked = false WHERE user_id = $1`, c.me.userID)
				path := fill(pattern, id)
				rec := r.do(c.me.token, method, path, "{}")
				body := rec.Body.String()
				if l := leaks(body, marks); l != "" {
					t.Errorf("%s as %s: %s %s: %d leaks %s", method, c.me.mark, method, path, rec.Code, l)
				}
				refused := rec.Code == http.StatusForbidden && strings.Contains(body, `"code":"client_scope"`)
				if _, ok := open[k]; ok {
					served++
					if refused || rec.Code >= 500 {
						t.Errorf("open route as %s: %s %s: %d %s", c.me.mark, method, path, rec.Code, body)
					}
					continue
				}
				if session {
					closed++
					if !refused {
						t.Errorf("closed route as %s: %s %s: %d %s", c.me.mark, method, path, rec.Code, body)
					}
					break
				}
				elsewhere++
				if rec.Code != anon.Code && !refused && pattern != "/api/v1/auth/logout" {
					t.Errorf("route outside the session group knows the client: %s %s: %d for a stranger, %d %s", method, path, anon.Code, rec.Code, body)
				}
			}
		}
		for _, e := range r.queryErrors() {
			t.Errorf("as %s, query failed on the client connection: %s", c.me.mark, e)
		}
		var live bool
		if err := r.d.RawQueryRow(t.Context(), `SELECT NOT is_revoked FROM user_sessions WHERE id = $1`, c.other.sessionID).Scan(&live); err != nil || !live {
			t.Errorf("%s ended the session of %s: %v", c.me.mark, c.other.mark, err)
		}
		t.Logf("%s: %d closed routes, %d requests to open routes, %d to routes outside the session group", c.me.mark, closed, served, elsewhere)
		if closed < 250 {
			t.Errorf("only %d closed routes were reached; the walk is not covering the router", closed)
		}
	}
	for table, h := range tableHashes(t, r) {
		if h != before[table] && !ownAccountTables[table] {
			t.Errorf("a client request changed table %s", table)
		}
	}
}

var ownAccountTables = map[string]bool{"users": true, "user_sessions": true, "dashboard_preferences": true, "dashboard_layout": true, "trusted_devices": true, "mcp_oauth_audit": true, "audit_logs": true}

func tableHashes(t *testing.T, r *rig) map[string]string {
	t.Helper()
	ctx := t.Context()
	rows, err := r.d.Raw(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	out := map[string]string{}
	for _, n := range names {
		var h string
		if err := r.d.RawQueryRow(ctx, `SELECT count(*) || md5(COALESCE(string_agg(md5(t::text), '' ORDER BY md5(t::text)), '')) FROM public."`+n+`" t`).Scan(&h); err != nil {
			t.Fatal(err)
		}
		out[n] = h
	}
	return out
}

// pageRequests is every kind of request the open pages make, with IDs of o.
func pageRequests(o *owner) []string {
	host, api, q := o.hosts[0], o.apis[0], url.QueryEscape(o.mark)
	out := strings.Fields(`msp/me permissions/user-permissions dashboard/stats dashboard/navigation-stats dashboard/host-filter-options dashboard/hosts
		dashboard/hosts?limit=50 dashboard/hosts?limit=50&lastPatch=true dashboard/hosts?limit=50&connection=connected dashboard/hosts?limit=50&connection=offline dashboard/hosts?limit=50&reporting=reporting
		dashboard/hosts?limit=50&filter=needsUpdates dashboard/hosts?limit=50&reboot=true dashboard/hosts?limit=50&group=ungrouped
		dashboard/host-counts dashboard/recent-collection
		hosts/options host-groups packages packages?needsUpdate=true packages?isSecurityUpdate=true packages?isSecurityUpdate=false packages?deprecated=true
		packages?sort=status&order=desc packages?sort=category packages?sort=packageHosts packages/categories/list patching/dashboard patching/runs
		patching/runs?sort_by=started_at patching/runs?sort_by=started_at&sort_dir=asc patching/runs?sort_by=completed_at patching/runs?sort_by=completed_at&sort_dir=asc
		patching/runs?sort_by=status patching/runs?sort_by=status&sort_dir=desc patching/runs?sort_dir=asc
		patching/runs?status=pending_approval vulnerabilities/summary vulnerabilities/cves vulnerabilities/packages vulnerabilities/hosts vulnerabilities/findings`)
	for _, s := range []string{"updates", "security_updates", "group", "notes", "integrations", "ssg_version", "last_patched", "last_patch_status"} {
		out = append(out, "dashboard/hosts?limit=50&sort="+s)
	}
	for _, c := range []string{"os", "os_version", "agent_version", "config_version", "ssg_version", "auto_update", "needs_reboot", "group", "integrations", "connection", "reporting"} {
		out = append(out, "dashboard/hosts/facets?column="+c)
	}
	out = append(out, "ws/status?apiIds="+strings.Join(o.apis, ","), "ws/status/"+api, "dashboard/hosts/"+host,
		"vulnerabilities/hosts/"+host, "vulnerabilities/cves/"+strings.ToUpper(o.cve),
		"vulnerabilities/cves?host_id="+host, "vulnerabilities/cves?search="+q, "vulnerabilities/findings?host_id="+host,
		"packages/"+o.pkgID, "packages/"+o.mark+"-pkg", "packages/"+o.pkgID+"/hosts", "packages/"+o.pkgID+"/activity", "packages/"+o.mark+"-pkg/activity",
		"packages/"+o.pkgID+"/hosts?search="+q, "packages/common-pkg/hosts?search="+q, "packages?search="+q, "packages?host="+host, "packages?repository="+o.repoID, "packages?category=Application",
		"hosts/options?search="+q, "dashboard/hosts?limit=50&search="+q, "dashboard/hosts?limit=50&group="+o.groupID, "dashboard/hosts?limit=50&osVersion=24.04-"+q,
		"dashboard/hosts?limit=50&filter=selected&selected="+strings.Join(o.hosts, ","), "patching/runs?host_id="+host)
	for _, run := range o.runs[:4] {
		out = append(out, "patching/runs/"+run)
	}
	return out
}

// canonical sorts every list and drops times, so two answers compare equal when they say the same.
func canonical(body string) string {
	var v any
	if json.Unmarshal([]byte(timestamps.ReplaceAllString(body, "T")), &v) != nil {
		return body
	}
	var norm func(any) any
	norm = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			delete(x, "disconnected_seconds_ago")
			for k := range x {
				x[k] = norm(x[k])
			}
		case []any:
			keys := make([]string, len(x))
			for i := range x {
				b, _ := json.Marshal(norm(x[i]))
				keys[i] = string(b)
			}
			sort.Strings(keys)
			return keys
		}
		return v
	}
	b, _ := json.Marshal(norm(v))
	return string(b)
}

func answers(t testing.TB, r *rig, o *owner, paths []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range paths {
		rec := r.do(o.token, http.MethodGet, "/api/v1/"+p, "")
		if rec.Code >= 500 {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
		out[p] = rec.Result().Status + " " + canonical(rec.Body.String())
	}
	return out
}

func leaking(got map[string]string, marks []string) (paths []string) {
	for p, body := range got {
		if leaks(body, marks) != "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths
}

func differences(a, b map[string]string) []string {
	var out []string
	for p, v := range a {
		if b[p] != v {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func TestClientPagesAnswerWithTheClientsOwnData(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	_, shared, unmapped := seedAll(r)
	marks := []string{r.beta.mark, shared.mark, unmapped.mark, staff, private}
	paths := pageRequests(r.alpha)
	r.queryErrors()
	var read strings.Builder
	var mu sync.Mutex
	msp.ResetPools(r.hook)
	msp.OnQuery(r.hook, func(sql string) {
		mu.Lock()
		defer mu.Unlock()
		read.WriteString(sql + "\n")
	})
	for _, p := range paths {
		rec := r.do(r.alpha.token, http.MethodGet, "/api/v1/"+p, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", p, rec.Code, rec.Body.String())
		}
		if l := leaks(rec.Body.String(), marks); l != "" {
			t.Errorf("%s leaks %s", p, l)
		}
	}
	for _, e := range r.queryErrors() {
		t.Errorf("query failed on the client connection: %s", e)
	}
	msp.ResetPools(r.hook)
	msp.OnQuery(r.hook, nil)
	for _, v := range msp.Views() {
		if !regexp.MustCompile(`(?i)(from|join)\s+` + v.Name + `\b`).MatchString(read.String()) {
			t.Errorf("no open page reads the view %s", v.Name)
		}
	}
	for p, want := range map[string]string{
		"dashboard/host-counts":               `"total":2`,
		"hosts/options":                       "alphamark-host",
		"msp/me":                              `"client_name":"alphamark-client"`,
		"packages/" + r.alpha.pkgID:           `"latest_version":"2-alphamark"`,
		"dashboard/hosts?limit=50":            `"total":2`,
		"host-groups":                         `"_count":{"hosts":2}`,
		"packages":                            "alphamark-pkg",
		"packages/common-pkg/hosts?limit=50":  `"total":2`,
		"packages/categories/list":            "alphamark-hpcat",
		"patching/runs":                       `"total":8`,
		"patching/runs/" + r.alpha.runs[0]:    `"triggered_by_username":"alphamark-user"`,
		"patching/runs/" + r.alpha.runs[1]:    `"cause":"network"`,
		"vulnerabilities/hosts":               "alphamark-host",
		"vulnerabilities/cves":                "CVE-2026-ALPHAMARK",
		"vulnerabilities/findings":            "alphamark",
		"ws/status/" + r.alpha.apis[0]:        `"connected":true`,
		"dashboard/hosts/" + r.alpha.hosts[0]: "alphamark-group",
		"permissions/user-permissions":        `"can_view_hosts":true`,
		"dashboard/stats":                     `"totalUsers":1`,
	} {
		if body := r.do(r.alpha.token, http.MethodGet, "/api/v1/"+p, "").Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s: no %s in %s", p, want, body)
		}
	}
	docker := r.do(r.alpha.token, http.MethodGet, "/api/v1/dashboard/hosts/"+r.alpha.hosts[0]+"?include=docker", "")
	if docker.Code != http.StatusOK || strings.Contains(docker.Body.String(), `"docker":`) {
		t.Errorf("docker data on a client's host page: %d", docker.Code)
	}
}

func TestAnotherClientsIDsAnswerLikeMadeUpOnes(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	_, shared, unmapped := seedAll(r)
	invented := func(o *owner) *owner {
		n := &owner{mark: "nobodymark", groupID: uuid.NewString(), pkgID: uuid.NewString(), repoID: uuid.NewString(), cve: "CVE-2026-nobodymark"}
		for range o.hosts {
			n.hosts, n.apis = append(n.hosts, uuid.NewString()), append(n.apis, "api-"+uuid.NewString())
		}
		for range o.runs {
			n.runs = append(n.runs, uuid.NewString())
		}
		return n
	}
	for _, o := range []*owner{r.beta, shared, unmapped} {
		n := invented(o)
		real, fake := pageRequests(o), pageRequests(n)
		swap := func(from *owner, s string) string {
			for i, id := range slices.Concat(from.hosts, from.apis, from.runs, []string{from.groupID, from.pkgID, from.repoID, strings.ToUpper(from.cve), from.mark}) {
				s = strings.ReplaceAll(s, id, "id"+string(rune('a'+i)))
			}
			return s
		}
		for i := range real {
			a, b := r.do(r.alpha.token, http.MethodGet, "/api/v1/"+real[i], ""), r.do(r.alpha.token, http.MethodGet, "/api/v1/"+fake[i], "")
			if a.Code != b.Code || canonical(swap(o, a.Body.String())) != canonical(swap(n, b.Body.String())) {
				t.Errorf("%s of %s: %d %s\nmade up: %d %s", real[i], o.mark, a.Code, a.Body.String(), b.Code, b.Body.String())
			}
		}
	}
}

func TestOtherClientsChangeNothingAClientSees(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w := newWorld(r)
	r.alpha = w.client(r, "alphamark")
	w.host(r, r.alpha, r.alpha.groupID, w.straySide)
	w.host(r, r.alpha, r.alpha.groupID)
	paths := pageRequests(r.alpha)
	alone := answers(t, r, r.alpha, paths)
	seedOthers(r, w)
	w.stats(r)
	crowded := answers(t, r, r.alpha, paths)
	for _, p := range differences(alone, crowded) {
		t.Errorf("%s changed when other clients were added\nalone:   %.600s\ncrowded: %.600s", p, alone[p], crowded[p])
	}
}

// viewRows reads every view directly on o's connection.
func viewRows(t *testing.T, r *rig, o *owner) map[string][]string {
	t.Helper()
	ctx := clientscope.With(t.Context(), clientscope.Scope{ClientID: o.clientID, Role: "readonly", UserID: o.userID})
	d, err := r.hook.ClientDB(ctx, r.d)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, v := range msp.Views() {
		var exists bool
		if err := r.d.RawQueryRow(ctx, `SELECT to_regclass('public.' || $1) IS NOT NULL`, v.Name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			continue
		}
		rows, err := d.Raw(ctx, "SELECT to_jsonb(t)::text FROM "+v.Name+" t")
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			out[v.Name] = append(out[v.Name], row)
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
	}
	return out
}

func TestEachViewHoldsOnlyTheClientsRows(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	w, shared, unmapped := seedAll(r)
	for _, c := range []struct{ me, other *owner }{{r.alpha, r.beta}, {r.beta, r.alpha}} {
		marks := []string{c.other.mark, shared.mark, unmapped.mark, staff, private, strings.ToLower(w.staffID), w.straySide}
		for _, id := range slices.Concat(c.other.ids(), shared.ids(), unmapped.ids()) {
			if id != c.me.groupID && id != shared.groupID {
				marks = append(marks, strings.ToLower(id))
			}
		}
		got := viewRows(t, r, c.me)
		for name, rows := range got {
			if l := leaks(strings.Join(rows, "\n"), marks); l != "" {
				t.Errorf("view %s of %s holds %s", name, c.me.mark, l)
			}
		}
		for name, want := range map[string]int{
			"hosts": 2, "host_groups": 1, "host_group_memberships": 2, "host_packages": 4, "packages": 2, "mv_package_stats": 2, "repositories": 1, "patch_runs": 8,
			"patch_run_items": 8, "update_history": 2, "users": 1, "role_permissions": 1, "settings": 1, "msp_clients": 1, "msp_client_users": 1, "system_statistics": 0,
			"host_vulnerabilities": 2, "host_security_findings": 6, "vuln_host_state": 2, "vuln_cves": 1, "vuln_risk_history": 2, "vuln_inventories": 2,
		} {
			if len(got[name]) != want {
				t.Errorf("view %s of %s has %d rows, want %d", name, c.me.mark, len(got[name]), want)
			}
		}
	}
}

// TestABrokenViewIsNoticed proves the tests above can fail: it opens one view at a time and expects a different answer.
func TestABrokenViewIsNoticed(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	_, shared, unmapped := seedAll(r)
	paths := append(pageRequests(r.alpha), pageRequests(r.beta)...)
	sort.Strings(paths)
	paths = slices.Compact(paths)
	good := answers(t, r, r.alpha, paths)
	foreign := []string{r.beta.mark, shared.mark, unmapped.mark}
	goodRows := viewRows(t, r, r.alpha)
	for _, v := range msp.Views() {
		if v.Where == msp.HiddenRows {
			continue
		}
		t.Run("rows of "+v.Name, func(t *testing.T) {
			msp.ShowEveryRow(t, v.Name)
			msp.ResetPools(r.hook)
			got := answers(t, r, r.alpha, paths)
			extra := len(viewRows(t, r, r.alpha)[v.Name]) - len(goodRows[v.Name])
			t.Logf("%s: %d answers changed, %d leaked another owner's marker, %d extra rows on the connection", v.Name, len(differences(good, got)), len(leaking(got, foreign)), extra)
			if extra <= 0 && v.Name != "settings" {
				t.Error("showing every row of this table added none, so no test would notice")
			}
		})
	}
	for _, name := range []string{"hosts", "host_groups", "repositories", "patch_runs", "patch_run_items", "update_history", "host_security_findings", "vuln_inventories"} {
		t.Run("columns of "+name, func(t *testing.T) {
			msp.ShowEveryColumn(t, name)
			msp.ResetPools(r.hook)
			got := leaking(answers(t, r, r.alpha, paths), []string{private})
			t.Logf("%s: %d answers leaked a hidden column", name, len(got))
			if len(got) == 0 {
				t.Error("showing every column of this table leaked nothing, so no test would notice")
			}
		})
	}
	msp.ResetPools(r.hook)
}

func TestAClientUserSeesOnlyTheirOwnMembership(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	mate := r.user("mate", "readonly", r.alpha.clientID)
	rows := viewRows(t, r, r.alpha)
	if got := rows["msp_client_users"]; len(got) != 1 || !strings.Contains(got[0], r.alpha.userID) {
		t.Errorf("memberships: %v, want only that of %s", got, r.alpha.userID)
	}
	if got := strings.Join(rows["users"], " "); !strings.Contains(got, mate) {
		t.Errorf("the colleague is not in the users view, so the check above proves nothing: %s", got)
	}
}

func TestAClientLoginDoesNotLearnOfTheCVELimit(t *testing.T) {
	r := newRig(t, rigOptions{modules: allModules})
	seedAll(r)
	o := r.alpha
	for _, id := range o.hosts {
		r.insert("vuln_scans", map[string]any{"id": "s-" + id, "host_id": id, "trigger": "agent", "status": "failed", "started_at": time.Now(), "finished_at": time.Now(), "error": "cve_limit_reached 2027-02-01T00:00:00Z"})
	}
	for _, stored := range []bool{true, false} {
		r.exec(`UPDATE vuln_host_state SET cves = 0, unconfirmed = 0, matched_at = CASE WHEN $1 THEN NOW() - INTERVAL '1 hour' END`, stored)
		for who, client := range map[string]bool{o.userName: true, staff + "-admin": false} {
			token := r.login(who)
			for _, path := range []string{"/hosts", "/hosts/" + o.hosts[0], "/summary"} {
				rec := r.do(token, http.MethodGet, "/api/v1/vulnerabilities"+path, "")
				body := rec.Body.String()
				told := strings.Contains(body, "2027-02-01") || strings.Contains(body, `"reason":"cve_limit"`) || strings.Contains(body, `"cve_limit":{`)
				unchecked := strings.Contains(body, `"not_checked":true`) || (path == "/summary" && !strings.Contains(body, `"hosts_not_checked":0`))
				wantTold := !client && (path != "/summary" || !stored)
				if rec.Code != http.StatusOK || told != wantTold || unchecked == stored {
					t.Errorf("%s %s, stored results %v: %d, told %v, not checked %v: %s", who, path, stored, rec.Code, told, unchecked, body)
				}
				if stored && path != "/summary" && !strings.Contains(body, `"last_scan_incomplete":true`) {
					t.Errorf("%s %s does not say that the last scan is incomplete: %s", who, path, body)
				}
			}
		}
	}
	r.exec(`UPDATE vuln_scans SET status = 'partial', items_total = 10, items_unanswered = 8, error = 'cve_no_data 8'`)
	token := r.login(o.userName)
	for _, path := range []string{"/hosts", "/hosts/" + o.hosts[0]} {
		body := r.do(token, http.MethodGet, "/api/v1/vulnerabilities"+path, "").Body.String()
		if !strings.Contains(body, `"not_checked":true`) || strings.Contains(body, "scan_block") || (path != "/hosts" && !strings.Contains(body, `"reason":"no_data"`)) {
			t.Errorf("%s without data for the system: %s", path, body)
		}
	}
}
