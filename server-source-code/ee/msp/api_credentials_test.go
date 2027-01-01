package msp_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const apiBase = "/api/v1/api"

type apiCredential struct {
	r        *rig
	id, auth string
	from     string
}

func everyScope() map[string][]string {
	out := map[string][]string{}
	for _, res := range apiscope.Resources() {
		for _, a := range res.Actions {
			if a.Unavailable == "" {
				out[res.Key] = append(out[res.Key], a.Key)
			}
		}
	}
	return out
}

// credential stores a scoped API credential of owner. No groups means every host.
func (r *rig) credential(name, owner string, scopes map[string][]string, groups ...string) *apiCredential {
	r.t.Helper()
	c := &apiCredential{r: r, id: uuid.NewString()}
	raw, _ := json.Marshal(scopes)
	row := map[string]any{"id": c.id, "token_name": name, "token_key": "key-" + c.id, "token_secret": r.hash, "is_active": true, "allowed_ip_ranges": []string{},
		"metadata": `{"integration_type":"api"}`, "scopes": string(raw), "updated_at": time.Now().UTC(), "created_by_user_id": owner}
	if len(groups) > 0 {
		row["allowed_host_group_ids"] = groups
	}
	r.insert("auto_enrollment_tokens", row)
	c.auth = "Basic " + base64.StdEncoding.EncodeToString([]byte("key-"+c.id+":"+testPassword))
	return c
}

func (c *apiCredential) do(method, path string, body any) *httptest.ResponseRecorder {
	c.r.t.Helper()
	raw := ""
	if body != nil {
		b, _ := json.Marshal(body)
		raw = string(b)
	}
	req := httptest.NewRequest(method, "http://a.example.com"+apiBase+path, strings.NewReader(raw))
	req.Header.Set("Authorization", c.auth)
	if c.from != "" {
		req.RemoteAddr = c.from
	}
	rec := httptest.NewRecorder()
	c.r.h.ServeHTTP(rec, req)
	return rec
}

func (c *apiCredential) get(path string) (int, map[string]any, string) {
	c.r.t.Helper()
	rec := c.do(http.MethodGet, path, nil)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func (r *rig) text(sql string, args ...any) (v string) {
	r.t.Helper()
	if err := r.d.RawQueryRow(context.Background(), sql, args...).Scan(&v); err != nil {
		r.t.Fatalf("%s: %v", sql, err)
	}
	return v
}

type scopedRoute struct {
	method, pattern string
	*middleware.ApiRoute
}

func (r *rig) scopedRoutes() (out []scopedRoute) {
	r.t.Helper()
	err := chi.Walk(r.h.(chi.Routes), func(method, route string, h http.Handler, _ ...func(http.Handler) http.Handler) error {
		if !strings.HasPrefix(route, apiBase+"/") {
			return nil
		}
		scoped, ok := h.(*middleware.ApiRoute)
		if !ok {
			r.t.Errorf("%s %s has no scope", method, route)
			return nil
		}
		out = append(out, scopedRoute{method, strings.TrimPrefix(route, apiBase), scoped})
		return nil
	})
	if err != nil || len(out) == 0 {
		r.t.Fatalf("%d routes: %v", len(out), err)
	}
	return out
}

// apiSide is what one owner's hosts have, by the name of the path parameter.
type apiSide struct {
	*owner
	params map[string]string
}

func (s apiSide) path(pattern string) string {
	for name, id := range s.params {
		pattern = strings.ReplaceAll(pattern, "{"+name+"}", id)
	}
	return pattern
}

func (r *rig) apiSide(o *owner, staffID string) apiSide {
	r.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	host, m := o.hosts[0], o.mark
	id := func() string { return uuid.NewString() }
	s := apiSide{o, map[string]string{"id": host, "hostId": host, "groupId": o.groupID, "packageId": o.pkgID, "repositoryId": o.repoID, "runId": o.runs[0],
		"scanId": id(), "ruleId": id(), "alertId": id(), "containerId": id(), "imageId": id(), "policyId": id(), "cveId": strings.ToUpper(o.cve), "rebootId": id()}}
	profile := id()
	r.exec(`UPDATE hosts SET docker_enabled = true, compliance_enabled = true WHERE id = $1`, host)
	r.insert("host_reboots", map[string]any{"id": s.params["rebootId"], "host_id": host, "status": "completed", "source": "manual", "reason": m, "requested_by_user_id": staffID})
	r.insert("compliance_profiles", map[string]any{"id": profile, "name": m + "-profile", "type": "openscap", "updated_at": now})
	r.insert("compliance_rules", map[string]any{"id": s.params["ruleId"], "profile_id": profile, "rule_ref": m + "-rule", "title": m + "-title", "severity": "high"})
	r.insert("compliance_scans", map[string]any{"id": s.params["scanId"], "host_id": host, "profile_id": profile, "started_at": now, "completed_at": now, "status": "completed", "total_rules": 1, "failed": 1,
		"score": 50.0, "updated_at": now, "raw_output": private})
	r.insert("compliance_results", map[string]any{"id": id(), "scan_id": s.params["scanId"], "rule_id": s.params["ruleId"], "status": "fail", "finding": m})
	r.insert("alerts", map[string]any{"id": s.params["alertId"], "type": "host_down", "severity": "warning", "title": m, "message": m + " told staffmark-admin@example.com", "metadata": `{"host_id":"` + host + `","secret":"` + private + `"}`,
		"assigned_to_user_id": staffID, "updated_at": now})
	r.insert("alert_history", map[string]any{"id": id(), "alert_id": s.params["alertId"], "user_id": staffID, "action": "acknowledged", "metadata": `{"secret":"` + private + `"}`})
	r.insert("docker_images", map[string]any{"id": s.params["imageId"], "repository": m + "-image", "tag": "1", "image_id": "sha256:" + m, "created_at": now, "updated_at": now})
	r.insert("docker_host_images", map[string]any{"host_id": host, "image_id": s.params["imageId"], "last_seen": now})
	r.insert("docker_image_checks", map[string]any{"id": id(), "host_id": host, "image_id": s.params["imageId"], "status": "update_available", "checked_at": now, "updated_at": now})
	r.insert("docker_containers", map[string]any{"id": s.params["containerId"], "host_id": host, "container_id": m, "name": m + "-container", "image_id": s.params["imageId"], "image_name": m, "status": "running",
		"labels": `{"k":"` + private + `"}`, "created_at": now, "updated_at": now})
	r.insert("docker_volumes", map[string]any{"id": id(), "host_id": host, "volume_id": m, "name": m + "-volume", "driver": "local", "options": `{"password":"` + private + `"}`, "created_at": now, "updated_at": now})
	r.insert("docker_networks", map[string]any{"id": id(), "host_id": host, "network_id": m, "name": m + "-network", "driver": "bridge", "updated_at": now})
	r.insert("policies", map[string]any{"id": s.params["policyId"], "name": m + "-policy", "settings": `{"version": 1}`})
	r.insert("policy_assignments", map[string]any{"id": id(), "policy_id": s.params["policyId"], "target_type": "group", "target_id": o.groupID})
	r.insert("vuln_scans", map[string]any{"id": id(), "host_id": host, "status": "complete", "error": private})
	return s
}

type apiWorld struct {
	*rig
	staffID     string
	alpha, beta apiSide
}

func newAPIWorld(t *testing.T, modules ...string) *apiWorld {
	r := newRig(t, rigOptions{modules: modules})
	w := newWorld(r)
	a := &apiWorld{rig: r, staffID: w.staffID}
	for mark, side := range map[string]*apiSide{"alphamark": &a.alpha, "betamark": &a.beta} {
		o := &owner{mark: mark}
		w.group(r, o)
		w.host(r, o, o.groupID, w.straySide)
		w.host(r, o, o.groupID)
		*side = r.apiSide(o, w.staffID)
	}
	w.stats(r)
	return a
}

func TestEveryScopedRouteHasOneScopeAndALimit(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	all := w.credential("all", w.staffID, everyScope())
	used, limitable := map[string]bool{}, map[string]bool{}
	for _, route := range w.scopedRoutes() {
		name := route.method + " " + route.pattern
		scope, ok := apiscope.Find(route.Resource, route.Action)
		if !ok || scope.Unavailable != "" || !slices.Contains([]apiscope.Limit{apiscope.LimitHost, apiscope.LimitBody, apiscope.LimitFilter, apiscope.LimitRefuse}, route.Limit) {
			t.Errorf("%s: scope %s:%s, limit %q", name, route.Resource, route.Action, route.Limit)
		}
		used[route.Resource+":"+route.Action] = true
		if route.Limit != apiscope.LimitRefuse {
			limitable[route.Resource+":"+route.Action] = true
		}

		without := everyScope()
		without[route.Resource] = slices.DeleteFunc(slices.Clone(without[route.Resource]), func(a string) bool { return a == route.Action })
		without["host"] = append(without["host"], "put", "patch", "update")
		c := w.credential("all but one", w.staffID, without)
		rec := c.do(route.method, w.alpha.path(route.pattern), nil)
		if want := "permission to " + route.Action + " " + route.Resource; rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s without its scope: %d %s", name, rec.Code, rec.Body)
		}
		only := w.credential("only one", w.staffID, map[string][]string{route.Resource: {route.Action}})
		if route.method == http.MethodGet {
			if code, _, body := only.get(w.alpha.path(route.pattern)); code != http.StatusOK {
				t.Errorf("%s with only its scope: %d %s", name, code, body)
			}
		}
	}
	for resource, actions := range everyScope() {
		for _, a := range actions {
			if !used[resource+":"+a] {
				t.Errorf("%s:%s has no route", resource, a)
			}
			if scope, _ := apiscope.Find(resource, a); (scope.Limit != apiscope.LimitRefuse) != limitable[resource+":"+a] {
				t.Errorf("%s:%s: the list and the routes differ on host group limits", resource, a)
			}
		}
	}
	if code, _, body := all.get("/hosts?include=stats,compliance"); code != http.StatusOK || !strings.Contains(body, "alphamark-profile") {
		t.Errorf("include=compliance: %d %s", code, body)
	}
	hosts := w.credential("hosts", w.staffID, map[string][]string{"host": {"get"}})
	if code, _, body := hosts.get("/hosts?include=compliance"); code != http.StatusForbidden {
		t.Errorf("include=compliance without compliance:get: %d %s", code, body)
	}
}

func total(out map[string]any) float64 {
	if p, ok := out["pagination"].(map[string]any); ok {
		return p["total"].(float64)
	}
	n, _ := out["total"].(float64)
	return n
}

func TestALimitedCredentialSeesOnlyItsHosts(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	all := w.credential("all", w.staffID, everyScope())
	limited := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID)
	gone := w.credential("gone", w.staffID, everyScope(), uuid.NewString())
	inventory := map[string]bool{"/compliance/summary": true, "/vulnerabilities/summary": true, "/alerts/counts": true}
	for _, route := range w.scopedRoutes() {
		if route.method != http.MethodGet {
			continue
		}
		path := w.alpha.path(route.pattern)
		_, everything, whole := all.get(path)
		code, out, body := limited.get(path)
		if code != http.StatusOK || strings.Contains(body, "betamark") || strings.Contains(body, w.beta.hosts[0]) {
			t.Errorf("%s: %d %s", route.pattern, code, body)
		}
		for _, answer := range []string{whole, body} {
			for _, secret := range append([]string{private, "@example.com", "api_id", "api_key", "token_secret", "key-"}, w.alpha.apis...) {
				if secret == private && (route.pattern == "/hosts/{id}/notes" || route.pattern == "/hosts/{id}/info" || strings.HasPrefix(route.pattern, "/host_groups") || strings.HasPrefix(route.pattern, "/patching/runs") ||
					route.pattern == "/hosts/{id}/package_reports" || strings.HasPrefix(route.pattern, "/repositories") || route.pattern == "/vulnerabilities/findings") {
					continue
				}
				if strings.Contains(answer, secret) {
					t.Errorf("%s shows %q: %s", route.pattern, secret, answer)
				}
			}
		}
		foreign := w.beta.path(route.pattern)
		if foreign != path {
			if code, _, body := all.get(foreign); code != http.StatusOK || route.pattern != "/alerts/{alertId}/history" && !strings.Contains(body, "betamark") && !strings.Contains(body, w.beta.hosts[0]) {
				t.Errorf("%s of the other host, without a limit: %d %s", route.pattern, code, body)
			}
			if code, _, body := limited.get(foreign); code != http.StatusNotFound {
				t.Errorf("%s of the other host: %d %s", route.pattern, code, body)
			}
			if code, _, body := gone.get(path); code != http.StatusNotFound && !strings.HasPrefix(route.pattern, "/policies") {
				t.Errorf("%s with every group deleted: %d %s", route.pattern, code, body)
			}
			continue
		}
		if !inventory[route.pattern] {
			if total(everything) <= total(out) || total(out) == 0 {
				t.Errorf("%s: total %v of %v", route.pattern, total(out), total(everything))
			}
		} else if whole == body {
			t.Errorf("%s: the same numbers with and without a limit: %s", route.pattern, body)
		}
		code, out, body = gone.get(path)
		if code != http.StatusOK || strings.Contains(body, "mark-") && route.pattern != "/policies" || total(out) != 0 && route.pattern != "/policies" {
			t.Errorf("%s with every group deleted: %d %s", route.pattern, code, body)
		}
		if _, _, body := limited.get(path + "?host_id=" + w.beta.hosts[0]); strings.Contains(body, "betamark") {
			t.Errorf("%s with the ID of the other host: %s", route.pattern, body)
		}
	}
	if fails := w.queryErrors(); len(fails) > 0 {
		t.Error(fails)
	}
}

func TestALimitedCredentialChangesOnlyItsHosts(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	limited := w.credential("limited", w.staffID, everyScope(), w.alpha.groupID)
	snapshot := func() string {
		return w.text(`SELECT md5((SELECT string_agg(t::text, '' ORDER BY id) FROM hosts t) || (SELECT string_agg(t::text, '' ORDER BY id) FROM alerts t) || (SELECT string_agg(t::text, '' ORDER BY id) FROM host_groups t)
			|| (SELECT string_agg(t::text, '' ORDER BY id) FROM host_group_memberships t))`)
	}
	before, writes := snapshot(), 0
	for _, route := range w.scopedRoutes() {
		if route.method == http.MethodGet {
			continue
		}
		writes++
		want := http.StatusNotFound
		if route.Limit == apiscope.LimitRefuse || route.Limit == apiscope.LimitFilter {
			want = http.StatusForbidden
		}
		body := map[string]any{"friendly_name": "changed", "name": "changed", "host_group_ids": []string{w.beta.groupID}, "host_ids": []string{w.alpha.hosts[0], w.beta.hosts[0]}, "action": "resolved"}
		rec := limited.do(route.method, w.beta.path(route.pattern), body)
		if rec.Code != want || strings.Contains(rec.Body.String(), "betamark") {
			t.Errorf("%s %s: %d %s", route.method, route.pattern, rec.Code, rec.Body)
		}
	}
	if snapshot() != before {
		t.Error("a refused write changed something")
	}
	if n := w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_write' AND NOT success AND user_id = $1 AND details::jsonb ->> 'credential_id' = $2 AND details::jsonb ->> 'credential_name' = 'limited'`,
		w.staffID, limited.id); n != fmt.Sprint(writes) {
		t.Errorf("%s audit entries for %d refused writes", n, writes)
	}
	host := w.alpha.hosts[0]
	if rec := limited.do(http.MethodPatch, "/hosts/"+host, map[string]any{"host_group_ids": []string{}}); rec.Code != http.StatusForbidden {
		t.Errorf("out of every group: %d %s", rec.Code, rec.Body)
	}
	if rec := limited.do(http.MethodPatch, "/hosts/"+host, map[string]any{"host_group_ids": []string{w.alpha.groupID}, "friendly_name": "alphamark-new"}); rec.Code != http.StatusOK {
		t.Errorf("edit: %d %s", rec.Code, rec.Body)
	}
	if n := w.text(`SELECT COUNT(*)::text FROM host_group_memberships WHERE host_id = $1`, host); n != "2" {
		t.Errorf("the host is in %s groups, want its other group kept", n)
	}
	for _, path := range []string{"/hosts", "/hosts/" + host} {
		method := http.MethodPost
		if path != "/hosts" {
			method = http.MethodPatch
		}
		if rec := limited.do(method, path, map[string]any{"friendly_name": "both", "host_group_ids": []string{w.alpha.groupID, w.beta.groupID}}); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s with a group outside: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	if rec := limited.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "none"}); rec.Code != http.StatusForbidden {
		t.Errorf("create outside every group: %d %s", rec.Code, rec.Body)
	}
	if rec := limited.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "mine", "host_group_ids": []string{w.alpha.groupID}}); rec.Code != http.StatusCreated {
		t.Errorf("create: %d %s", rec.Code, rec.Body)
	}
	if rec := limited.do(http.MethodDelete, "/hosts/"+host, nil); rec.Code != http.StatusOK {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
}

func TestTheWritesOfAScopedCredential(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	c := w.credential("writer", w.staffID, everyScope())
	host, alert := w.alpha.hosts[0], w.alpha.params["alertId"]
	w.exec(`UPDATE hosts SET compliance_scanner_status = '{"openscap":{"available":true},"status":"ready"}', compliance_openscap_enabled = true WHERE id = $1`, host)
	run := func(method, path string, body any, code int, wants ...string) map[string]any {
		t.Helper()
		rec := c.do(method, path, body)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != code || slices.ContainsFunc(wants, func(s string) bool { return !strings.Contains(rec.Body.String(), s) }) {
			t.Errorf("%s %s: %d %s, want %d with %v", method, path, rec.Code, rec.Body, code, wants)
		}
		if path != "/hosts" {
			for _, secret := range append([]string{"@example.com", "api_id", "apiId", "api_key"}, w.alpha.apis...) {
				if strings.Contains(rec.Body.String(), secret) {
					t.Errorf("%s %s shows %q: %s", method, path, secret, rec.Body)
				}
			}
		}
		return out
	}
	made := run(http.MethodPost, "/hosts", map[string]any{"friendly_name": "new", "host_group_ids": []string{w.alpha.groupID}}, 201, `"api_id":"patchmon_`, `"api_key":"`, "alphamark-group")
	id := made["host"].(map[string]any)["id"].(string)
	run(http.MethodPost, "/hosts", map[string]any{"friendly_name": ""}, 400)
	run(http.MethodPost, "/hosts", map[string]any{"friendly_name": "x", "host_group_ids": []string{"nope"}}, 400)
	run(http.MethodPatch, "/hosts/"+id, map[string]any{}, 400)
	run(http.MethodPatch, "/hosts/"+id, map[string]any{"friendly_name": "renamed", "notes": "a note", "host_group_ids": []string{w.beta.groupID}}, 200, "renamed", "a note", "betamark-group")
	run(http.MethodPatch, "/hosts/"+id, map[string]any{"notes": nil}, 200, `"notes":null`, "renamed")
	run(http.MethodPatch, "/hosts/"+uuid.NewString(), map[string]any{"notes": "x"}, 404)
	run(http.MethodPost, "/hosts/"+host+"/report", nil, 202)
	run(http.MethodPost, "/hosts/"+host+"/agent_update", nil, 409)
	group := run(http.MethodPost, "/host_groups", map[string]any{"name": "made"}, 201, `"hosts_count":0`)["host_group"].(map[string]any)["id"].(string)
	run(http.MethodPost, "/host_groups", map[string]any{"name": "made"}, 409)
	run(http.MethodPatch, "/host_groups/"+group, map[string]any{"description": "text"}, 200, "made", "text")
	run(http.MethodDelete, "/host_groups/"+group, nil, 200)
	run(http.MethodDelete, "/host_groups/"+group, nil, 404)
	run(http.MethodPost, "/alerts/"+alert+"/action", map[string]any{"action": "created"}, 400)
	run(http.MethodPost, "/alerts/"+alert+"/action", map[string]any{"action": "resolved"}, 200, `"is_active":false`, `"last_action":"resolved"`)
	run(http.MethodPost, "/alerts/"+alert+"/unassign", nil, 200, `"assigned_to":null`)
	run(http.MethodPost, "/alerts/"+alert+"/assign", nil, 200, `"assigned_to":"staffmark-admin"`)
	run(http.MethodPost, "/alerts/"+alert+"/assign", map[string]any{"user_id": uuid.NewString()}, 400)
	run(http.MethodPost, "/alerts/"+uuid.NewString()+"/action", map[string]any{"action": "resolved"}, 404)
	run(http.MethodPost, "/docker/image_checks", nil, 202, `"hosts_asked"`)
	run(http.MethodPost, "/hosts/"+host+"/docker/image_check", nil, 503)
	run(http.MethodPost, "/hosts/"+host+"/vulnerabilities/scan", nil, 409, `"reason":"`)
	run(http.MethodPost, "/hosts/"+host+"/compliance/scan", map[string]any{"profile_type": "openscap", "enable_remediation": true}, 202, "job_id")
	_, queued, err := queue.GetRunScanTask(w.queue, host)
	if err != nil || queued.APICredentialID == nil || *queued.APICredentialID != c.id || *queued.APICredentialName != "writer" || queued.EnableRemediation {
		t.Errorf("the queued scan: %+v %v", queued, err)
	}
	compliance := store.NewComplianceStore(w.d)
	if _, err := compliance.RecordRunningScans(context.Background(), host, []string{w.text(`SELECT profile_id FROM compliance_scans WHERE host_id = $1`, host)}, queued.APICredentialID, queued.APICredentialName); err != nil {
		t.Fatal(err)
	}
	if _, err := compliance.SubmitScan(context.Background(), host, store.ScanOnDemand, true, true, []store.SubmittedScan{{ProfileName: "alphamark-profile", ProfileType: "openscap"}, {ProfileName: "second", ProfileType: "openscap"}}); err != nil {
		t.Fatal(err)
	}
	if n := w.text(`SELECT COUNT(*)::text FROM compliance_scans WHERE host_id = $1 AND api_credential_id = $2 AND api_credential_name = 'writer'`, host, c.id); n != "2" {
		t.Errorf("%s of 2 scans name the credential", n)
	}
	run(http.MethodPost, "/hosts/"+host+"/compliance/cancel", nil, 200)
	run(http.MethodDelete, "/hosts/"+id, nil, 200)

	if by := w.text(`SELECT user_id FROM alert_history WHERE alert_id = $1 AND action = 'resolved' AND metadata ->> 'api_credential_name' = 'writer'`, alert); by != w.staffID {
		t.Errorf("the alert was resolved by %s", by)
	}
	sent, ok := w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_write'`), 0
	if sent != "26" {
		t.Errorf("%s audit entries for 26 writes", sent)
	}
	if err := w.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE event = 'api_credential_write' AND success AND details::jsonb ->> 'host_id' = $1`, id).Scan(&ok); err != nil || ok != 4 {
		t.Errorf("%d audit entries of successful writes name the new host, want 4: %v", ok, err)
	}
}

func TestAScopedCredentialCreatesOnlySoManyHostsADay(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("creator", w.staffID, everyScope())
	w.exec(`UPDATE auto_enrollment_tokens SET max_hosts_per_day = 5 WHERE id = $1`, c.id)
	codes := make(chan int, 20)
	for i := range 20 {
		go func() {
			codes <- c.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": fmt.Sprint("day-", i)}).Code
		}()
	}
	got := map[int]int{}
	for range 20 {
		got[<-codes]++
	}
	if got[http.StatusCreated] != 5 || got[http.StatusTooManyRequests] != 15 || w.text(`SELECT COUNT(*)::text FROM hosts WHERE friendly_name LIKE 'day-%'`) != "5" {
		t.Errorf("answers %v", got)
	}
	if rec := c.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "day-x"}); rec.Header().Get("Retry-After") == "" {
		t.Errorf("no Retry-After: %d %s", rec.Code, rec.Body)
	}
	w.exec(`UPDATE auto_enrollment_tokens SET last_reset_date = CURRENT_DATE - 1 WHERE id = $1`, c.id)
	if rec := c.do(http.MethodPost, "/hosts", map[string]any{"friendly_name": "day-next"}); rec.Code != http.StatusCreated {
		t.Errorf("the next day: %d %s", rec.Code, rec.Body)
	}
}

func TestTheOwnerOfACredentialIsCheckedOnEveryRequest(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	w.insert("role_permissions", map[string]any{"id": uuid.NewString(), "role": "operator", "updated_at": time.Now().UTC(), "can_view_hosts": true, "can_view_packages": true, "can_manage_hosts": true})
	ownerID := w.user("operator", "operator", "")
	c := w.credential("owned", ownerID, everyScope())
	old := w.credential("old", ownerID, map[string][]string{"host": {"get", "put", "patch", "update"}})
	status := func(want int, says string) {
		t.Helper()
		if code, _, body := c.get("/host_groups"); code != want || !strings.Contains(body, says) {
			t.Errorf("host_group:get: %d %s, want %d %s", code, body, want, says)
		}
		if code, _, body := old.get("/hosts"); code != http.StatusOK && want != http.StatusServiceUnavailable {
			t.Errorf("host:get: %d %s", code, body)
		}
	}
	status(200, "")
	if rec := old.do(http.MethodPatch, "/hosts/"+w.alpha.hosts[0], map[string]any{"notes": "x"}); rec.Code != http.StatusForbidden {
		t.Errorf("an edit with put, patch and update: %d %s", rec.Code, rec.Body)
	}
	w.exec(`UPDATE role_permissions SET can_view_hosts = false WHERE role = 'operator'`)
	status(403, "View Hosts")
	w.exec(`UPDATE role_permissions SET can_view_hosts = true WHERE role = 'operator'`)
	w.exec(`UPDATE users SET is_active = false WHERE id = $1`, ownerID)
	status(403, "not active")
	w.exec(`UPDATE users SET is_active = true WHERE id = $1`, ownerID)
	status(200, "")
	w.exec(`ALTER TABLE role_permissions RENAME TO role_permissions_away`)
	status(503, "")
	w.exec(`ALTER TABLE role_permissions_away RENAME TO role_permissions`)
	w.exec(`UPDATE auto_enrollment_tokens SET created_by_user_id = NULL WHERE id = ANY($1)`, []string{c.id, old.id})
	status(403, "does not exist any more")

	client := uuid.NewString()
	w.insert("msp_clients", map[string]any{"id": client, "name": "client"})
	w.exec(`UPDATE auto_enrollment_tokens SET created_by_user_id = $2 WHERE id = ANY($1)`, []string{c.id, old.id}, ownerID)
	w.exec(`ALTER TABLE msp_client_users DISABLE TRIGGER USER`)
	w.exec(`INSERT INTO msp_client_users (user_id, client_id, role) VALUES ($1, $2, 'readonly')`, ownerID, client)
	status(403, "client user")
}

func TestTheRateLimitsOfAScopedCredential(t *testing.T) {
	w := newAPIWorld(t)
	c, other := w.credential("busy", w.staffID, everyScope()), w.credential("quiet", w.staffID, everyScope())
	missing := "/hosts/" + uuid.NewString()
	for i := range 60 {
		if rec := c.do(http.MethodDelete, missing, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("write %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	for range 3 {
		if rec := c.do(http.MethodDelete, missing, nil); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Errorf("write 61: %d %s", rec.Code, rec.Body)
		}
	}
	if n := w.text(`SELECT COUNT(*)::text FROM audit_logs WHERE event = 'api_credential_write'`); n != "61" {
		t.Errorf("%s audit entries, want 60 and one for the limit", n)
	}
	if code, _, _ := c.get("/hosts"); code != http.StatusOK {
		t.Errorf("a read after too many writes: %d", code)
	}
	if rec := other.do(http.MethodDelete, missing, nil); rec.Code != http.StatusNotFound {
		t.Errorf("another credential: %d", rec.Code)
	}
}

func TestVulnerabilitiesNeedTheirModule(t *testing.T) {
	w := newAPIWorld(t)
	c := w.credential("all", w.staffID, everyScope())
	if code, out, body := c.get("/vulnerabilities/summary"); code != http.StatusPaymentRequired || out["code"] != "module_not_available" {
		t.Errorf("without the module: %d %s", code, body)
	}
	if rec := c.do(http.MethodPost, "/hosts/"+w.alpha.hosts[0]+"/vulnerabilities/scan", nil); rec.Code != http.StatusPaymentRequired {
		t.Errorf("a scan without the module: %d %s", rec.Code, rec.Body)
	}
	rec := w.do(w.login(staff+"-admin"), http.MethodGet, "/api/v1/auto-enrollment/scopes", "")
	if !strings.Contains(rec.Body.String(), "Your licence does not include this module") {
		t.Errorf("the catalogue: %d %s", rec.Code, rec.Body)
	}
}

// fieldsOf lists the fields of an answer, or of the schema of one, as paths. Free-form objects have none.
func fieldsOf(v any, at string, out map[string]bool) {
	switch v := v.(type) {
	case []any:
		if len(v) > 0 {
			fieldsOf(v[0], at+"[]", out)
		}
	case map[string]any:
		for k, x := range v {
			out[at+"."+k] = true
			fieldsOf(x, at+"."+k, out)
		}
	}
}

func documentedFields(spec, schema map[string]any, at string, out map[string]bool) {
	if ref, _ := schema["$ref"].(string); ref != "" {
		schemas := spec["components"].(map[string]any)["schemas"].(map[string]any)
		schema = schemas[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
	}
	if items, ok := schema["items"].(map[string]any); ok {
		documentedFields(spec, items, at+"[]", out)
	}
	properties, _ := schema["properties"].(map[string]any)
	for k, x := range properties {
		out[at+"."+k] = true
		documentedFields(spec, x.(map[string]any), at+"."+k, out)
	}
	if properties == nil && schema["items"] == nil && schema["type"] == "object" {
		out[at+".*"] = true
	}
}

func TestTheOpenAPIDocumentHasEveryScopedRouteAndField(t *testing.T) {
	w := newAPIWorld(t, "pmvas")
	c := w.credential("all", w.staffID, everyScope())
	var spec map[string]any
	if err := json.Unmarshal(w.do("", http.MethodGet, "/api/v1/openapi.json", "").Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	w.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false WHERE id = $1`, w.alpha.hosts[0])
	paths := spec["paths"].(map[string]any)
	for _, route := range w.scopedRoutes() {
		ops, _ := paths["/api"+route.pattern].(map[string]any)
		op, _ := ops[strings.ToLower(route.method)].(map[string]any)
		if op == nil {
			t.Errorf("%s %s is not documented", route.method, route.pattern)
			continue
		}
		if route.method != http.MethodGet || route.Resource == "host" {
			continue
		}
		_, answer, _ := c.get(w.alpha.path(route.pattern))
		ok := op["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		got, want := map[string]bool{}, map[string]bool{}
		fieldsOf(answer, "", got)
		documentedFields(spec, ok, "", want)
		for f := range got {
			free := false
			for parent := f; parent != "" && !free; parent = parent[:max(strings.LastIndexByte(parent, '.'), 0)] {
				free = want[parent+".*"]
			}
			if !want[f] && !free {
				t.Errorf("%s answers with %s, which is not documented", route.pattern, f)
			}
		}
		for f := range want {
			if strings.Count(f, ".") == 1 && !strings.HasSuffix(f, "*") && !got[f] {
				t.Errorf("%s documents %s, which is not in the answer", route.pattern, f)
			}
		}
	}
}
