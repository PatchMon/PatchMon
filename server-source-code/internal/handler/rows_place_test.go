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
