package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func TestALongNameFromAnOlderVersionIsRepeatedShort(t *testing.T) {
	f := newListReadFixture(t)
	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	f.mux.Get("/routes", (&NotificationsHandler{db: f.d}).ListRoutes)
	f.mux.Get("/tokens", NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), nil, nil, nil, nil, nil, nil).List)
	user := seedEditUser(t, store.NewUsersStore(f.d), "admin")
	f.exec(`UPDATE users SET first_name = repeat('é', 500000), last_name = NULL WHERE id = $1`, user.ID)
	f.exec(`DELETE FROM notification_routes`)
	f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted) VALUES ('long', 'webhook', repeat('é', 500000), ''), ('short', 'webhook', 'Alerts', '')`)
	f.exec(`INSERT INTO notification_routes (id, destination_id, event_types) SELECT 'r' || n, CASE n WHEN 1 THEN 'short' ELSE 'long' END, '["host_down"]' FROM generate_series(1, 1000) n`)
	f.alerts(1000)
	f.exec(`UPDATE alerts SET assigned_to_user_id = $1`, user.ID)
	f.exec(`INSERT INTO host_groups (id, name, description, updated_at) VALUES ('g', 'long', repeat('é', 500000), NOW()), ('none', 'none', NULL, NOW())`)
	f.exec(`INSERT INTO hosts (id, friendly_name, ip, os_type, os_version, api_id, api_key, status, updated_at) SELECT 'h' || n, 'h' || n, '10.0.0.1', 'debian', '12', 'p' || n, 'k' || n, 'active', NOW() FROM generate_series(1, 1000) n`)
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) SELECT 'm' || n, 'h' || n, 'g' FROM generate_series(1, 1000) n UNION ALL SELECT 'x', 'h1', 'none'`)
	f.exec(`INSERT INTO auto_enrollment_tokens (id, token_name, token_key, token_secret, created_by_user_id, allowed_ip_ranges, default_host_group_id, updated_at) SELECT 't' || n, 't' || n, 't' || n, '', $1, '{}', 'g', NOW() FROM generate_series(1, 1000) n`, user.ID)

	for _, path := range []string{"/routes", "/routes?fields=id,name", "/alerts", "/tokens"} {
		out := &discardedAnswer{h: http.Header{}}
		live := peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) })
		t.Logf("%s: answer %.1f MiB, took %.1f MiB", path, float64(out.n)/mib, float64(live)/mib)
		if out.code != http.StatusOK || out.n > 3*mib || live > 16*mib {
			t.Errorf("%s: %d, answer %d, took %d", path, out.code, out.n, live)
		}
	}

	var tokens []store.TokenListItem
	if err := json.Unmarshal(f.get("/tokens").Body.Bytes(), &tokens); err != nil || len(tokens) != 1000 || tokens[0].HostGroups.Name != "long" || tokens[0].Users.Username != user.Username ||
		len([]rune(*tokens[0].Users.FirstName)) != 255 || tokens[0].Users.LastName != nil {
		t.Errorf("%d tokens, %v", len(tokens), err)
	}

	var routes []struct {
		ID   string `json:"id"`
		Name string `json:"destination_display_name"`
	}
	if err := json.Unmarshal(f.get("/routes").Body.Bytes(), &routes); err != nil || len(routes) != 1000 || routes[0].Name != "Alerts" || len([]rune(routes[1].Name)) != 255 {
		t.Errorf("%d routes, %v", len(routes), err)
	}
	largest, err := store.EventRules.Largest(f.ctx, f.d, 1000)
	if err != nil || len(largest) != 1000 {
		t.Fatalf("%d rules, %v", len(largest), err)
	}
	for _, e := range largest {
		if e.ID == "r1" && e.Name != "Alerts" || e.ID != "r1" && len([]rune(e.Name)) != 255 {
			t.Fatalf("rule %s has a name of %d", e.ID, len(e.Name))
		}
	}

	ids := make([]string, 0, 1000)
	for _, e := range largest {
		ids = append(ids, "h"+e.ID[1:])
	}
	live := peakHeap(func() {
		groups, err := store.NewHostsStore(f.d).GetHostGroupsForHosts(f.ctx, ids)
		if err != nil || len(groups) != 1000 || len(groups["h1"]) != 2 || groups["h1"][1].Description != nil || len([]rune(*groups["h1"][0].Description)) != 2000 {
			t.Errorf("groups of %d hosts, %v", len(groups), err)
		}
	})
	if live > 16*mib {
		t.Errorf("groups took %d", live)
	}
}
