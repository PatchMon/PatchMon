package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestListsOfLongTextsWaitForAPlace(t *testing.T) {
	f := newReadFixture(t)
	hosts := store.NewHostsStore(f.d)
	host := f.host("[]")
	notify := &NotificationsHandler{db: f.d}
	f.mux.Get("/routes", notify.ListRoutes)
	f.mux.Get("/reports", notify.ListScheduledReports)
	f.mux.Get("/destinations", notify.ListDestinations)
	f.mux.Get("/tokens", (&AutoEnrollmentHandler{tokens: store.NewAutoEnrollmentStore(f.d)}).List)
	f.mux.Get("/admin-list", (&HostsHandler{hosts: hosts}).AdminList)
	f.mux.Get("/repositories/{hostId}", (&RepositoriesHandler{repos: store.NewRepositoriesStore(f.d)}).GetByHost)
	f.mux.Get("/rollouts/{rolloutId}", (&PoliciesHandler{store: store.NewPoliciesStore(f.d)}).GetRollout)
	f.mux.Get("/rules/{ruleId}", NewComplianceHandler(store.NewComplianceStore(f.d), hosts, nil, nil, nil, nil, "", nil, nil).GetRuleDetail)
	f.mux.Get("/groups/{id}", (&HostGroupsHandler{hosts: hosts, hostGroups: store.NewHostGroupsStore(f.d)}).GetHosts)
	f.mux.Get("/assignment", (&UsersHandler{users: store.NewUsersStore(f.d)}).ListForAssignment)

	fill := func(n int) {
		f.exec(`DELETE FROM notification_routes`)
		f.exec(`DELETE FROM notification_destinations`)
		f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, updated_at) SELECT i, 'webhook', 'd' || i, repeat('c', 60000), NOW() FROM generate_series(1, $1::int) i`, n)
		f.exec(`INSERT INTO notification_routes (id, destination_id, min_severity, event_types, host_ids, match_rules, updated_at) SELECT id, id, 'low', '["*"]', jsonb_build_array(repeat('h', 60000)), '{}', NOW() FROM notification_destinations`)
		f.exec(`DELETE FROM scheduled_reports`)
		f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, definition, destination_ids, updated_at) SELECT i, 'r', '0 9 * * *', jsonb_build_object('x', repeat('d', 60000)), '[]', NOW() FROM generate_series(1, $1::int) i`, n)
		f.exec(`DELETE FROM auto_enrollment_tokens`)
		f.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, metadata, updated_at) SELECT i, 't', i, 's', '{}', jsonb_build_object('x', repeat('m', 60000)), NOW() FROM generate_series(1, $1::int) i`, n)
		f.exec(`DELETE FROM hosts WHERE id LIKE 'n%'`)
		f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, notes, created_at, updated_at) SELECT 'n' || i, 'n', 'debian', '12', 'active', 'n' || i, 'n' || i, repeat('n', 60000), NOW(), NOW() FROM generate_series(1, $1::int) i`, n)
		f.exec(`DELETE FROM repositories`)
		f.exec(`WITH r AS (INSERT INTO repositories (id, name, url, distribution, components, repo_type, description, updated_at) SELECT i, 'r' || i, 'u' || i, 'd', 'c', 'deb', repeat('d', 60000), NOW() FROM generate_series(1, $1::int) i RETURNING id)
			INSERT INTO host_repositories (id, host_id, repository_id) SELECT id, $2, id FROM r`, n, host)
		f.exec(`DELETE FROM rollouts`)
		f.exec(`INSERT INTO rollouts (id, policy_name, trigger_ref, status, rings, package_set) VALUES ('ro', 'p', 't', 'completed', '[]', '[]')`)
		f.exec(`INSERT INTO rollout_events (id, rollout_id, event, detail) SELECT i, 'ro', 'started', jsonb_build_object('x', repeat('e', 60000)) FROM generate_series(1, $1::int) i`, n)
	}
	rule := "11111111-2222-4000-8000-000000000001"
	f.exec(`INSERT INTO compliance_profiles (id, name, type, updated_at) VALUES ('p', 'p', 'openscap', NOW())`)
	f.exec(`INSERT INTO compliance_rules (id, profile_id, rule_ref, title, description) VALUES ($1, 'p', 'r', 't', repeat('x', 4000000))`, rule)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('g', 'g', NOW())`)

	fill(100)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT id, id, 'g' FROM hosts`)
	long := []string{"/routes", "/reports", "/tokens", "/admin-list?all=true", "/repositories/" + host, "/rollouts/ro?limit=500", "/rules/" + rule}
	light := []string{"/destinations", "/groups/g", "/assignment"}
	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	for _, path := range long {
		out := &discardedAnswer{h: http.Header{}}
		f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil))
		if out.code != http.StatusOK || out.n < 3_900_000 || out.place < 4*out.n {
			t.Errorf("%s: %d, %d bytes with a place of %d", path, out.code, out.n, out.place)
		}
	}
	release, err := readLane.acquire(context.Background(), "", 1<<40)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	readLane.wait = 100 * time.Millisecond
	for _, path := range long {
		if rec := f.get(path); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s without a place: %d", path, rec.Code)
		}
	}
	for _, path := range light {
		out := &discardedAnswer{h: http.Header{}}
		live := peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) })
		if out.code != http.StatusOK || live > 2*mib {
			t.Errorf("%s: %d, %d KB", path, out.code, live>>10)
		}
	}
	var destinations []struct {
		Name   string `json:"display_name"`
		Secret bool   `json:"has_secret"`
	}
	if err := json.Unmarshal(f.get("/destinations").Body.Bytes(), &destinations); err != nil || len(destinations) != 100 || !destinations[0].Secret {
		t.Errorf("destinations: %v, %d", err, len(destinations))
	}
	if body := f.get("/groups/g").Body.String(); strings.Count(body, `"friendly_name":"n"`) != 100 {
		t.Errorf("the hosts of a group: %.200s", body)
	}

	fill(3)
	for _, path := range long[:6] {
		if rec := f.get(path); rec.Code != http.StatusOK {
			t.Errorf("a usual list beside large ones, %s: %d", path, rec.Code)
		}
	}
}

func TestStoredListsHaveAnEnd(t *testing.T) {
	f := newReadFixture(t)
	notify := &NotificationsHandler{db: f.d}
	tokens := &AutoEnrollmentHandler{tokens: store.NewAutoEnrollmentStore(f.d)}
	f.mux.Post("/routes", notify.CreateRoute)
	f.mux.Put("/routes/{id}", notify.UpdateRoute)
	f.mux.Put("/reports/{id}", notify.UpdateScheduledReport)
	f.mux.Post("/tokens", tokens.Create)
	f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, updated_at) VALUES ('d', 'webhook', 'd', 'c', NOW())`)
	f.exec(`INSERT INTO notification_routes (id, destination_id, min_severity, event_types, host_ids, match_rules, updated_at)
		SELECT i, 'd', 'low', '["*"]', jsonb_build_array(repeat('h', 1000000)), '{}', NOW() FROM generate_series(1, 11) i`)
	f.exec(`INSERT INTO notification_routes (id, destination_id, min_severity, event_types, host_ids, match_rules, updated_at) VALUES ('short', 'd', 'low', '["*"]', '[]', '{}', NOW())`)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, definition, destination_ids, updated_at) SELECT i, 'r', '0 9 * * *', jsonb_build_object('x', repeat('d', 500000)), '[]', NOW() FROM generate_series(1, 20) i`)
	f.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, metadata, updated_at) SELECT i, 't', i, 's', '{}', jsonb_build_object('x', repeat('m', 1000000)), NOW() FROM generate_series(1, 11) i`)
	send := func(method, path string, body any) (int, string) {
		raw, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		f.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(string(raw))))
		return rec.Code, rec.Body.String()
	}
	long := []string{strings.Repeat("h", 1_040_000)}
	for name, c := range map[string]struct {
		method, path string
		body         any
		want         int
	}{
		"another rule":            {http.MethodPost, "/routes", map[string]any{"destination_id": "d"}, http.StatusConflict},
		"a much longer rule":      {http.MethodPut, "/routes/short", map[string]any{"host_ids": long}, http.StatusConflict},
		"a shorter rule":          {http.MethodPut, "/routes/1", map[string]any{"host_ids": []string{"h"}, "enabled": false}, http.StatusOK},
		"one more host in a rule": {http.MethodPut, "/routes/2", map[string]any{"host_ids": []string{strings.Repeat("h", 1_000_000), "one-more-host"}}, http.StatusOK},
		"a report as it was":      {http.MethodPut, "/reports/1", map[string]any{"name": "new"}, http.StatusOK},
		"a token beside others":   {http.MethodPost, "/tokens", map[string]any{"token_name": "t"}, http.StatusConflict},
	} {
		if code, body := send(c.method, c.path, c.body); code != c.want || (c.want == http.StatusConflict && !strings.Contains(body, "together can have 8 MB")) {
			t.Errorf("%s: %d %.200s", name, code, body)
		}
	}
	f.exec(`DELETE FROM notification_routes WHERE id NOT IN ('2', '3', '4', '5', '6')`)
	f.exec(`DELETE FROM auto_enrollment_tokens WHERE id NOT IN ('2', '3', '4', '5', '6')`)
	for path, body := range map[string]any{"/routes": map[string]any{"destination_id": "d", "host_ids": long}, "/tokens": map[string]any{"token_name": "t"}} {
		if code, answer := send(http.MethodPost, path, body); code != http.StatusCreated {
			t.Errorf("%s with room: %d %.200s", path, code, answer)
		}
	}
}

func TestARolloutLeavesLongListsOut(t *testing.T) {
	f := newReadFixture(t)
	f.mux.Get("/rollouts/{rolloutId}", (&PoliciesHandler{store: store.NewPoliciesStore(f.d)}).GetRollout)
	short, long := f.host("[]"), f.host("[]")
	f.exec(`INSERT INTO rollouts (id, policy_name, trigger_ref, status, rings, package_set) VALUES ('ro', 'p', 't', 'completed', '[]', '{}')`)
	f.exec(`INSERT INTO rollout_ring_hosts (id, rollout_id, ring_ordinal, host_id, status, planned) VALUES ('1', 'ro', 1, $1, 'succeeded', '{"vim": "2"}'), ('2', 'ro', 1, $2, 'succeeded', jsonb_build_object('vim', repeat('2', 9000)))`, short, long)
	get := func(query string) map[string][2]bool {
		var ro struct {
			Hosts []struct {
				ID      string            `json:"host_id"`
				Planned map[string]string `json:"planned"`
				LeftOut bool              `json:"planned_left_out"`
			} `json:"hosts"`
		}
		rec := f.get("/rollouts/ro" + query)
		if err := json.Unmarshal(rec.Body.Bytes(), &ro); err != nil || len(ro.Hosts) != 2 {
			t.Fatalf("%d %.200s %v", rec.Code, rec.Body, err)
		}
		out := map[string][2]bool{}
		for _, h := range ro.Hosts {
			out[h.ID] = [2]bool{h.Planned["vim"] != "", h.LeftOut}
		}
		return out
	}
	if got := get(""); got[short] != [2]bool{true, false} || got[long] != [2]bool{false, true} {
		t.Errorf("without the package set: %v", got)
	}
	if got := get("?include=package_set"); got[short] != [2]bool{true, false} || got[long] != [2]bool{true, false} {
		t.Errorf("with the package set: %v", got)
	}
}
