package store

import (
	"context"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
)

func TestParseAlertHandling(t *testing.T) {
	got := ParseAlertHandling(" Urgent,unacknowledged,bogus,urgent,,in_hand")
	want := []string{HandlingUrgent, HandlingUnacknowledged, HandlingInHand}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if ParseAlertHandling("") != nil {
		t.Fatal("empty filter must parse to nil")
	}
}

func TestAlertsListSQLHandlingFilterAndSort(t *testing.T) {
	p := AlertListParams{Handling: []string{HandlingUrgent}, SortBy: "handling", SortOrder: "asc", Limit: 50, Page: 2}
	sql, args := listAlertsSQL(p)
	if !strings.Contains(sql, "= ANY($1::text[])") {
		t.Fatalf("handling filter missing: %s", sql)
	}
	if !strings.Contains(sql, "WHERE a.id IN (SELECT a.id FROM alerts a WHERE ") {
		t.Fatalf("handling sort must pick the page's ids before joining history: %s", sql)
	}
	if !strings.HasSuffix(sql, "ORDER BY handling_rank ASC, severity_rank DESC, a.created_at DESC, a.id ASC") {
		t.Fatalf("outer order missing: %s", sql)
	}
	if strings.Count(sql, "LIMIT $2 OFFSET $3") != 1 {
		t.Fatalf("page window must be on the id query only: %s", sql)
	}
	if !reflect.DeepEqual(args, []any{[]string{HandlingUrgent}, 50, 50}) {
		t.Fatalf("args = %v", args)
	}
	count, _ := countAlertsSQL(p)
	if strings.Contains(count, "LEFT JOIN LATERAL") {
		t.Fatal("handling filter must not need the latest-history LATERAL")
	}
}

func TestAlertsListByHost(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, metadata, created_at, updated_at) VALUES
		('mine', 'host_down', 'error', 't', 'm', '{"host_id":"h1"}', NOW(), NOW()), ('other', 'host_down', 'error', 't', 'm', '{"host_id":"h2"}', NOW(), NOW()),
		('release', 'server_update', 'error', 't', 'm', '{}', NOW(), NOW()), ('none', 'host_down', 'error', 't', 'm', NULL, NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string][]string{"h1": {"mine"}, "missing": {}, "": {"mine", "none", "other", "release"}} {
		got, total, err := NewAlertsStore(d).ListFiltered(t.Context(), AlertListParams{HostID: host, Limit: 10})
		ids := []string{}
		for _, a := range got {
			ids = append(ids, a.ID)
		}
		sort.Strings(ids)
		if err != nil || total != len(want) || !reflect.DeepEqual(ids, want) {
			t.Errorf("host %q: %v, total %d, %v; want %v", host, ids, total, err, want)
		}
	}
}

func TestAlertStatsByHost(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(t.Context(), `INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, resolved_at, created_at, updated_at) VALUES
		('a', 'host_down', 'error', 't', 'm', '{"host_id":"h1"}', true, NULL, NOW(), NOW()), ('b', 'host_down', 'warning', 't', 'm', '{"host_id":"h1"}', true, NULL, NOW(), NOW()),
		('resolved', 'host_down', 'error', 't', 'm', '{"host_id":"h1"}', false, NOW(), NOW(), NOW()), ('other', 'host_down', 'error', 't', 'm', '{"host_id":"h2"}', true, NULL, NOW(), NOW()),
		('release', 'server_update', 'informational', 't', 'm', '{}', true, NULL, NOW(), NOW()), ('none', 'host_down', 'critical', 't', 'm', NULL, true, NULL, NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]map[string]int{
		"h1":      {"informational": 0, "warning": 1, "error": 1, "critical": 0, "total": 2},
		"missing": {"informational": 0, "warning": 0, "error": 0, "critical": 0, "total": 0},
		"":        {"informational": 1, "warning": 1, "error": 2, "critical": 1, "total": 5},
	} {
		got, err := NewAlertsStore(d).GetStats(t.Context(), host)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("host %q: %v, %v; want %v", host, got, err, want)
		}
	}
}

func TestAlertHandlingStatesFromHistory(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	var userID string
	if err := d.RawQueryRow(ctx, `INSERT INTO users (id, username, email, password_hash, role, is_active, created_at, updated_at)
		VALUES (gen_random_uuid()::TEXT, 'handler-'||substr(md5(random()::text),1,8), substr(md5(random()::text),1,8)||'@example.com', 'x', 'user', true, NOW(), NOW())
		RETURNING id`).Scan(&userID); err != nil {
		t.Fatal(err)
	}

	type step struct {
		action string
		byUser bool
	}
	cases := []struct {
		name     string
		severity string
		history  []step
		resolved bool
		want     string
	}{
		{"critical with no history", "critical", nil, false, HandlingUrgent},
		{"error auto-assigned by the system", "error", []step{{"created", false}, {"assigned", false}}, false, HandlingUrgent},
		{"warning assigned by a user but not acknowledged", "warning", []step{{"created", false}, {"assigned", true}}, false, HandlingUnacknowledged},
		{"critical acknowledged then updated by the system", "critical", []step{{"acknowledged", true}, {"updated", false}}, false, HandlingInHand},
		{"warning silenced by a user", "warning", []step{{"silenced", true}}, false, HandlingSilenced},
		{"silenced then unsilenced", "warning", []step{{"silenced", true}, {"unsilenced", true}}, false, HandlingInHand},
		{"resolved by the system", "critical", []step{{"resolved", false}}, true, HandlingResolved},
	}

	s := NewAlertsStore(d)
	alertType := "handling_test_" + strconv.FormatInt(time.Now().UnixNano(), 36)
	ids := map[string]string{}
	for _, c := range cases {
		var id string
		if err := d.RawQueryRow(ctx, `INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, resolved_at, created_at, updated_at)
			VALUES (gen_random_uuid()::TEXT, $4, $1, $2, '', '{}', $3, CASE WHEN $3 THEN NULL ELSE NOW() END, NOW(), NOW())
			RETURNING id`, c.severity, c.name, !c.resolved, alertType).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i, st := range c.history {
			var uid *string
			if st.byUser {
				uid = &userID
			}
			if _, err := d.Exec(ctx, `INSERT INTO alert_history (id, alert_id, user_id, action, metadata, created_at)
				VALUES (gen_random_uuid()::TEXT, $1, $2, $3, '{}', NOW() + make_interval(secs => $4))`, id, uid, st.action, float64(i)); err != nil {
				t.Fatal(err)
			}
		}
		ids[id] = c.want
		got, err := s.HandlingStateByID(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: HandlingStateByID = %q, want %q", c.name, got, c.want)
		}
		var bulk string
		if err := d.RawQueryRow(ctx, `SELECT `+alertHandlingBulkSQL+` FROM alerts a WHERE a.id = $1`, id).Scan(&bulk); err != nil {
			t.Fatal(err)
		}
		if bulk != c.want {
			t.Errorf("%s: bulk handling = %q, want %q", c.name, bulk, c.want)
		}
	}

	rows, _, err := s.ListFiltered(ctx, AlertListParams{Type: alertType, SortBy: "handling", SortOrder: "asc"})
	if err != nil {
		t.Fatal(err)
	}
	rank := map[string]int{}
	for i, st := range AlertHandlingStates {
		rank[st] = i
	}
	last := -1
	for _, r := range rows {
		if r.HandlingState != ids[r.ID] {
			t.Errorf("%s: list handling_state = %q, want %q", r.Title, r.HandlingState, ids[r.ID])
		}
		if rank[r.HandlingState] < last {
			t.Errorf("list is not in handling order at %s", r.Title)
		}
		last = rank[r.HandlingState]
	}

	paged, _, err := s.ListFiltered(ctx, AlertListParams{Type: alertType, SortBy: "handling", SortOrder: "asc", Limit: 3, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(paged) != 3 || paged[0].ID != rows[3].ID || paged[2].ID != rows[5].ID {
		t.Fatalf("page 2 of 3 does not continue the unpaged order")
	}

	urgent, total, err := s.ListFiltered(ctx, AlertListParams{Type: alertType, Handling: []string{HandlingUrgent}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(urgent) != 2 {
		t.Fatalf("urgent filter returned %d of %d, want 2", len(urgent), total)
	}
}
