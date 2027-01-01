package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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

type listFixture struct {
	*readFixture
	name, path, table string
	entry             func(size int) map[string]any
	method            string
}

// boundedLists are the three lists with a limit, each with a request whose entry has about size bytes of settings.
func boundedLists(t *testing.T) []listFixture {
	f := newReadFixture(t)
	notify := &NotificationsHandler{db: f.d}
	tokens := &AutoEnrollmentHandler{tokens: store.NewAutoEnrollmentStore(f.d)}
	f.mux.Post("/routes", notify.CreateRoute)
	f.mux.Get("/routes", notify.ListRoutes)
	f.mux.Put("/routes/{id}", notify.UpdateRoute)
	f.mux.Post("/reports", notify.CreateScheduledReport)
	f.mux.Get("/reports", notify.ListScheduledReports)
	f.mux.Put("/reports/{id}", notify.UpdateScheduledReport)
	f.mux.Post("/tokens", tokens.Create)
	f.mux.Get("/tokens", tokens.List)
	f.mux.Patch("/tokens/{tokenId}", tokens.Update)
	f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, updated_at) VALUES ('d', 'webhook', 'd', 'c', NOW())`)
	return []listFixture{
		{f, "event rules", "/routes", "notification_routes", func(n int) map[string]any {
			return map[string]any{"destination_id": "d", "host_ids": []string{strings.Repeat("h", n)}}
		}, http.MethodPut},
		{f, "scheduled reports", "/reports", "scheduled_reports", func(n int) map[string]any {
			return map[string]any{"name": "r", "cron_expr": "0 9 * * *", "enabled": false, "destination_ids": []string{"d"}, "definition": map[string]any{"version": 1, "sections": []string{"open_alerts"}, "host_group_ids": []string{strings.Repeat("n", n)}}}
		}, http.MethodPut},
		{f, "tokens", "/tokens", "auto_enrollment_tokens", func(n int) map[string]any {
			return map[string]any{"token_name": "t", "allowed_ip_ranges": addresses(n)}
		}, http.MethodPatch},
	}
}

func (l listFixture) send(method, path string, body map[string]any) (int, string) {
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	l.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(string(raw))))
	return rec.Code, rec.Body.String()
}

// fill leaves the list with n entries of about 100 KB, and returns the ID of one.
func (l listFixture) fill(n int) (id string) {
	l.t.Helper()
	l.exec(`DELETE FROM ` + l.table)
	switch l.table {
	case "notification_routes":
		l.exec(`INSERT INTO notification_routes (id, destination_id, min_severity, event_types, host_ids, match_rules, updated_at) SELECT 'e' || i, 'd', 'low', '["*"]', jsonb_build_array(repeat('h', 100000)), '{}', NOW() FROM generate_series(1, $1::int) i`, n)
	case "scheduled_reports":
		l.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, definition, destination_ids, updated_at) SELECT 'e' || i, 'r', '0 9 * * *', jsonb_build_object('note', repeat('n', 100000)), '["d"]', NOW() FROM generate_series(1, $1::int) i`, n)
	default:
		l.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, allowed_ip_ranges, metadata, updated_at) SELECT 'e' || i, 't', 'k' || i, 's', ARRAY[repeat('1', 100000)], '{}', NOW() FROM generate_series(1, $1::int) i`, n)
	}
	return "e1"
}

// addresses is a list of IP addresses that takes about n bytes.
func addresses(n int) []string {
	if n < 40 {
		return []string{"10.0.0.1"}
	}
	return slices.Repeat([]string{"2001:0db8:0000:0000:0000:0000:0000:0001"}, n/40)
}

func (l listFixture) stored() (rows int, bytes int64) {
	l.t.Helper()
	column := map[string]string{"notification_routes": "host_ids", "scheduled_reports": "definition", "auto_enrollment_tokens": "allowed_ip_ranges"}[l.table]
	if err := l.d.RawQueryRow(l.ctx, `SELECT COUNT(*), COALESCE(SUM(octet_length(`+column+`::text)), 0)::bigint FROM `+l.table).Scan(&rows, &bytes); err != nil {
		l.t.Fatal(err)
	}
	return rows, bytes
}

func TestStoredListsHaveAnEnd(t *testing.T) {
	for _, l := range boundedLists(t) {
		for _, c := range []struct {
			what    string
			entries int
			create  bool
			size    int
			want    int
		}{
			{"a new one with room", 70, true, 10, http.StatusCreated},
			{"a new one above 8 MB", 90, true, 10, http.StatusConflict},
			{"one much longer with room", 10, false, 60000, http.StatusOK},
			{"a little longer above 8 MB", 90, false, 150000, http.StatusOK},
			{"much longer above 8 MB", 90, false, 170000, http.StatusConflict},
			{"longer above 16 MB", 170, false, 100200, http.StatusConflict},
			{"shorter above 16 MB", 170, false, 99000, http.StatusOK},
		} {
			if l.table == "auto_enrollment_tokens" && c.size > 60000 {
				continue // a token has a limit of its own of 64 KB
			}
			id := l.fill(c.entries)
			before, bytes := l.stored()
			method, path := l.method, l.path+"/"+id
			if c.create {
				method, path = http.MethodPost, l.path
			}
			code, body := l.send(method, path, l.entry(c.size))
			if code != c.want || (code == http.StatusConflict && !strings.Contains(body, "All "+l.name+" together can have 8 MB")) {
				t.Errorf("%s, %s: %d %.200s", l.name, c.what, code, body)
			}
			if after, now := l.stored(); code == http.StatusConflict && (after != before || now != bytes) {
				t.Errorf("%s, %s: refused, and %d entries with %d bytes are now %d with %d", l.name, c.what, before, bytes, after, now)
			}
		}
	}
}

func TestATokenCannotGrowPastTheLimit(t *testing.T) {
	l := boundedLists(t)[2]
	id := l.fill(170)
	l.exec(`UPDATE auto_enrollment_tokens SET allowed_ip_ranges = '{10.0.0.1}' WHERE id = $1`, id)
	for size, want := range map[int]int{7: http.StatusOK, 50000: http.StatusConflict} {
		if code, body := l.send(http.MethodPatch, "/tokens/"+id, map[string]any{"allowed_ip_ranges": addresses(size)}); code != want {
			t.Errorf("%d bytes: %d %.200s", size, code, body)
		}
	}
	if code, body := l.send(http.MethodPatch, "/tokens/"+id, map[string]any{"is_active": false}); code != http.StatusOK {
		t.Errorf("turning a token off: %d %.200s", code, body)
	}
}

func TestSavesAtOnceKeepTheLimit(t *testing.T) {
	for _, l := range boundedLists(t) {
		l.fill(75)
		size := 60000
		var wg sync.WaitGroup
		var made atomic.Int32
		for range 40 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch code, body := l.send(http.MethodPost, l.path, l.entry(size)); code {
				case http.StatusCreated:
					made.Add(1)
				case http.StatusConflict:
				default:
					t.Errorf("%s: %d %.200s", l.name, code, body)
				}
			}()
		}
		wg.Wait()
		if rows, bytes := l.stored(); bytes > 8<<20 || made.Load() == 0 || rows != 75+int(made.Load()) {
			t.Errorf("%s: %d made, %d entries with %d bytes", l.name, made.Load(), rows, bytes)
		}
	}
}

func TestAListAboveEveryPlaceIsRefused(t *testing.T) {
	for _, l := range boundedLists(t) {
		l.fill(165)
		if rec := l.get(l.path); rec.Code != http.StatusOK {
			t.Errorf("%s at its limit: %d %.200s", l.name, rec.Code, rec.Body)
		}
		l.fill(190)
		out := &discardedAnswer{h: http.Header{}}
		live := peakHeap(func() { l.ServeHTTP(out, httptest.NewRequest(http.MethodGet, l.path, nil)) })
		if out.code != http.StatusRequestEntityTooLarge || live > 2*mib {
			t.Errorf("%s above it: %d, %d KB", l.name, out.code, live>>10)
		}
		l.exec(`UPDATE ` + l.table + ` SET id = 'the-short-one' WHERE id = 'e7'`)
		column := map[string]string{"notification_routes": "host_ids = '[]'", "scheduled_reports": "definition = '{}'", "auto_enrollment_tokens": "allowed_ip_ranges = '{}'"}[l.table]
		l.exec(`UPDATE ` + l.table + ` SET ` + column + ` WHERE id = 'the-short-one'`)
		var refused struct {
			Error, Code string
			Largest     []store.StoredEntry
		}
		if err := json.Unmarshal(l.get(l.path).Body.Bytes(), &refused); err != nil || refused.Code != "list_too_large" || len(refused.Largest) != 5 ||
			!strings.HasPrefix(refused.Error, "There is too much to show: your "+l.name+" have 18 MB of settings, and this server can show 17 MB. Delete the largest ones") {
			t.Errorf("%s: %+v %v", l.name, refused, err)
		}
		var all []store.StoredEntry
		if err := json.Unmarshal(l.get(l.path+"?fields=id,name").Body.Bytes(), &all); err != nil || len(all) != 190 || all[189].ID != "the-short-one" || all[0].Bytes < 100000 || all[0].Name == "" {
			t.Errorf("%s, the short form: %d entries, %+v, %v", l.name, len(all), all[:min(1, len(all))], err)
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
