package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *readFixture) send(method, path, userID, role, sessionID string, body any) *httptest.ResponseRecorder {
	f.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	ctx := context.WithValue(req.Context(), middleware.UserIDKey, userID)
	ctx = context.WithValue(ctx, middleware.UserRoleKey, role)
	ctx = context.WithValue(ctx, middleware.SessionIDKey, sessionID)
	rec := httptest.NewRecorder()
	f.ServeHTTP(rec, req.WithContext(ctx))
	return rec
}

func (f *readFixture) count(sql string, args ...any) (n int) {
	f.t.Helper()
	if err := f.d.RawQueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestAcceptedReleaseNotesStayFew(t *testing.T) {
	f := newListReadFixture(t)
	accepted := store.NewReleaseNotesAcceptanceStore(f.d)
	f.mux.Post("/accept", NewReleaseNotesAcceptanceHandler(accepted, nil).Accept)
	user := seedEditUser(t, store.NewUsersStore(f.d), "user")
	for _, v := range []string{strings.Repeat("1", 60) + ".0", "latest", "1", "2.2.0\n", "2.2.0<b>", " 2.2.0"} {
		if rec := f.send(http.MethodPost, "/accept", user.ID, "user", "", map[string]string{"version": v}); rec.Code != http.StatusBadRequest {
			t.Errorf("version %.20q: %d", v, rec.Code)
		}
	}
	f.exec(`INSERT INTO release_notes_acceptances (user_id, version, accepted_at) SELECT $1, '1.0.' || n, NOW() - interval '1 day' - n * interval '1 minute' FROM generate_series(1, 80) n`, user.ID)
	f.exec(`INSERT INTO release_notes_acceptances (user_id, version) VALUES ($1, repeat('9', 150000))`, user.ID)
	if got, err := accepted.GetAcceptedVersions(f.ctx, user.ID); err != nil || len(got) != 50 || got[0] != "1.0.1" {
		t.Errorf("%d versions, %v", len(got), err)
	}
	for _, v := range []string{"2.2.0", "v2.2.0-beta.1", "2.2.0", "2.1.57+build.3"} {
		if rec := f.send(http.MethodPost, "/accept", user.ID, "user", "", map[string]string{"version": v}); rec.Code != http.StatusOK {
			t.Errorf("version %q: %d %s", v, rec.Code, rec.Body)
		}
	}
	got, err := accepted.GetAcceptedVersions(f.ctx, user.ID)
	if err != nil || len(got) != 50 || strings.Join(got[:3], " ") != "2.1.57+build.3 v2.2.0-beta.1 2.2.0" {
		t.Errorf("%d versions, first %v, %v", len(got), got[:3], err)
	}
	if n := f.count(`SELECT COUNT(*) FROM release_notes_acceptances WHERE user_id = $1`, user.ID); n != 50 {
		t.Errorf("%d rows are kept", n)
	}
}

func TestRolesHaveALimit(t *testing.T) {
	f := newListReadFixture(t)
	h := NewPermissionsHandler(store.NewPermissionsStore(f.d))
	f.mux.Put("/roles/{role}", h.UpdateRole)
	f.mux.Get("/roles", h.GetRoles)
	admin := seedEditUser(t, store.NewUsersStore(f.d), "superadmin")
	session := seedSession(t, f.d, admin.ID)
	put := func(role string) (int, string) {
		rec := f.send(http.MethodPut, "/roles/"+role, admin.ID, "superadmin", session, map[string]bool{"can_view_hosts": true})
		return rec.Code, rec.Body.String()
	}
	old := strings.Repeat("o", 300)
	f.exec(`INSERT INTO role_permissions (id, role, created_at, updated_at) VALUES ('old', $1, NOW(), NOW())`, old)
	if code, body := put(old); code != http.StatusOK {
		t.Errorf("a role with a long name from before: %d %s", code, body)
	}
	if code, body := put(strings.Repeat("a", 101)); code != http.StatusBadRequest || !strings.Contains(body, "at most 100 characters") {
		t.Errorf("a new long name: %d %s", code, body)
	}
	if code, body := put(strings.Repeat("a", 100)); code != http.StatusOK {
		t.Errorf("100 characters: %d %s", code, body)
	}
	f.exec(`INSERT INTO role_permissions (id, role, created_at, updated_at) SELECT 'r' || n, 'r' || n, NOW(), NOW() FROM generate_series(1, 200 - (SELECT COUNT(*)::int FROM role_permissions)) n`)
	if code, body := put("one-more"); code != http.StatusBadRequest || !strings.Contains(body, "at most 200 roles") {
		t.Errorf("a role too many: %d %s", code, body)
	}
	f.exec(`DELETE FROM role_permissions WHERE role IN ('r1', 'r2', 'r3', 'r4', 'r5')`)
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Go(func() { put(fmt.Sprintf("at-once-%d", i)) })
	}
	wg.Wait()
	if n := f.count(`SELECT COUNT(*) FROM role_permissions`); n != 200 {
		t.Errorf("30 new roles at once with room for 5: %d roles", n)
	}
	if code, body := put("r6"); code != http.StatusOK {
		t.Errorf("a role that exists: %d %s", code, body)
	}
	if rec := f.get("/roles"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), old) {
		t.Errorf("the list: %d", rec.Code)
	}
}

func TestTheHistoryOfAnAlertComesInPages(t *testing.T) {
	f := newListReadFixture(t)
	h := NewAlertsHandler(store.NewAlertsStore(f.d), nil, f.d)
	f.mux.Get("/alerts/{id}/history", h.GetHistory)
	f.mux.Post("/alerts/{id}/action", h.PerformAction)
	f.alerts(1)
	f.exec(`INSERT INTO alert_history (id, alert_id, action, metadata, created_at) SELECT 'h' || n, 'a1', 'silenced', jsonb_build_object('reason', repeat('r', 300), 'a', repeat('x', 16000)), NOW() - n * interval '1 minute' FROM generate_series(1, 450) n`)
	f.exec(`INSERT INTO alert_history (id, alert_id, action, metadata, created_at) VALUES ('short', 'a1', 'resolved', '{"resolved_reason": "Host came back", "n": 1}', NOW()), ('none', 'a1', 'silenced', NULL, NOW() - interval '1 day')`)
	seen := map[string]bool{}
	for page, want := range map[int]int{1: 200, 2: 200, 3: 52, 4: 0} {
		var out struct {
			Data []struct {
				ID       string         `json:"id"`
				Metadata map[string]any `json:"metadata"`
			} `json:"data"`
			Total int `json:"total"`
		}
		rec := f.get(fmt.Sprintf("/alerts/a1/history?page=%d", page))
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Data) != want || out.Total != 452 || rec.Body.Len() > 200<<10 {
			t.Errorf("page %d: %d of %d entries, %d bytes, %v", page, len(out.Data), out.Total, rec.Body.Len(), err)
		}
		for _, e := range out.Data {
			seen[e.ID] = true
			if e.ID == "none" && e.Metadata["cut"] != nil {
				t.Errorf("no metadata: %v", e.Metadata)
			}
			if e.ID == "short" && e.Metadata["resolved_reason"] != "Host came back" || e.ID == "h1" && (e.Metadata["reason"] != strings.Repeat("r", 200) || e.Metadata["cut"] != true || e.Metadata["a"] != nil) {
				t.Errorf("%s: %v", e.ID, e.Metadata)
			}
		}
	}
	if len(seen) != 452 {
		t.Errorf("%d different entries", len(seen))
	}
	for size, want := range map[int]int{900: http.StatusOK, 1100: http.StatusBadRequest} {
		if rec := f.send(http.MethodPost, "/alerts/a1/action", "", "", "", map[string]any{"action": "silenced", "metadata": map[string]string{"a": strings.Repeat("x", size)}}); rec.Code != want {
			t.Errorf("metadata of %d bytes: %d %s", size, rec.Code, rec.Body)
		}
	}
}

func TestAnEventReadsNoDestinationConfiguration(t *testing.T) {
	f := newListReadFixture(t)
	f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled) VALUES ('d', 'webhook', 'd', (SELECT string_agg(md5(n::text), '') FROM generate_series(1, 3600) n), true)`)
	f.exec(`INSERT INTO notification_routes (id, destination_id, event_types, min_severity, host_group_ids, host_ids, enabled) SELECT 'r' || n, 'd', '["*"]', 'low', '[]', '[]', true FROM generate_series(1, 1000) n`)
	n := 0
	live := peakHeap(func() {
		rows, err := f.d.Queries.ListNotificationRoutesForEvent(f.ctx, "host_down")
		if err != nil {
			t.Fatal(err)
		}
		n = len(rows)
	})
	if n < 1000 || live > 4*mib {
		t.Errorf("%d rules, %d MiB", n, live/mib)
	}
	h := &NotificationsHandler{db: f.d}
	f.exec(`INSERT INTO notification_destinations (id, channel_type, display_name, config_encrypted, enabled) SELECT 'd' || n, 'webhook', 'd', repeat(md5(n::text), 3600), true FROM generate_series(1, 200) n`)
	var ids []byte
	live = peakHeap(func() {
		ids, _ = h.reportDestinations(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), []string{"d7", "gone", "d", "d7"})
	})
	if string(ids) != `["d7","d"]` || live > 4*mib {
		t.Errorf("%s, %d MiB; most is %d", ids, live/mib, notifications.MaxReportDestinations)
	}
}

func TestTheHostListCountsNotes(t *testing.T) {
	f := newListReadFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, notes, last_update, created_at, updated_at)
		SELECT 'n' || n, 'n' || n, 'debian', '12', 'active', 'n' || n, 'n' || n, CASE WHEN n <= 400 THEN repeat('x', 40000) END, NOW(), NOW(), NOW() FROM generate_series(1, 800) n`)
	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	for path, want := range map[string]int64{"/all-hosts": 800*readHostRow + 400*40000*readTextBytes, "/all-hosts?limit=300": 300*readHostRow + 300*40000*readTextBytes} {
		out := &discardedAnswer{h: http.Header{}}
		live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, path, nil)) }))
		if out.code != http.StatusOK || out.place != want || live > out.place*3/2+3*mib {
			t.Errorf("%s: %d, asked for %d, want %d, took %d", path, out.code, out.place, want, live)
		}
	}
}

func TestGroupsAndPoliciesHaveALimitForAllTogether(t *testing.T) {
	f := newListReadFixture(t)
	groups := &HostGroupsHandler{hostGroups: store.NewHostGroupsStore(f.d), hosts: store.NewHostsStore(f.d)}
	policies := NewPoliciesHandler(store.NewPoliciesStore(f.d), policy.NewResolver(store.NewPoliciesStore(f.d)), store.NewAuditLogsStore(f.d)).WithPermissions(store.NewPermissionsStore(f.d))
	f.mux.Route("/groups", func(r chi.Router) { r.Get("/", groups.List); r.Post("/", groups.Create); r.Put("/{id}", groups.Update) })
	f.mux.Route("/policies", func(r chi.Router) {
		r.Get("/", policies.List)
		r.Post("/", policies.Create)
		r.Put("/{policyId}", policies.Update)
	})
	admin := seedEditUser(t, store.NewUsersStore(f.d), "superadmin")
	body := func(name string, description int) map[string]any {
		return map[string]any{"name": name, "description": strings.Repeat("d", description), "settings": map[string]any{"version": 1}}
	}
	for kind, table := range map[string]string{"/groups": "host_groups", "/policies": "policies"} {
		send := func(method, path string, b any) (int, string) {
			rec := f.send(method, kind+path, admin.ID, "superadmin", "", b)
			return rec.Code, rec.Body.String()
		}
		if code, out := send(http.MethodPost, "/", body("first", 10)); code != http.StatusCreated {
			t.Fatalf("%s: %d %s", kind, code, out)
		}
		f.exec(`INSERT INTO ` + table + ` (id, name, description, created_at, updated_at) SELECT 'x' || n, 'x' || n, repeat('d', 2000), NOW(), NOW() FROM generate_series(1, 5000) n`)
		if code, out := send(http.MethodPost, "/", body("second", 10)); code != http.StatusConflict || !strings.Contains(out, "together can have 8 MB") {
			t.Errorf("%s, one more: %d %s", kind, code, out)
		}
		if code, out := send(http.MethodPut, "/x1", body("x1", 500)); code != http.StatusOK {
			t.Errorf("%s, a shorter one: %d %s", kind, code, out)
		}
		if code, out := send(http.MethodPut, "/x1", body("x1", 900)); code != http.StatusOK {
			t.Errorf("%s, a usual edit between the levels: %d %s", kind, code, out)
		}
		f.exec(`INSERT INTO ` + table + ` (id, name, description, created_at, updated_at) SELECT 'y' || n, 'y' || n, repeat('d', 2000), NOW(), NOW() FROM generate_series(1, 4000) n`)
		if code, _ := send(http.MethodPut, "/x1", body("x1", 950)); code != http.StatusConflict {
			t.Errorf("%s, a longer one above both: %d", kind, code)
		}
		if code, out := send(http.MethodPut, "/x1", body("x1", 100)); code != http.StatusOK {
			t.Errorf("%s, a shorter one above both: %d %s", kind, code, out)
		}
		f.exec(`DELETE FROM ` + table + ` WHERE id LIKE 'y%'`)
		shrinkReadLane(t, 1<<40, time.Second, time.Minute)
		out := &discardedAnswer{h: http.Header{}}
		live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, kind+"/", nil)) }))
		t.Logf("%s: asked for %.1f MiB, took %.1f MiB", kind, float64(out.place)/mib, float64(live)/mib)
		if out.code != http.StatusOK || out.place < 40*mib || live > out.place*3/2+3*mib {
			t.Errorf("%s: %d, asked for %d, took %d", kind, out.code, out.place, live)
		}
		f.exec(`INSERT INTO ` + table + ` (id, name, description, created_at, updated_at) SELECT 'z' || n, 'z' || n, repeat('d', 2000), NOW(), NOW() FROM generate_series(1, 5000) n`)
		shrinkReadLane(t, 64*mib, time.Second, time.Minute)
		if rec := f.get(kind + "/"); rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), "DELETE /api/v1/") {
			t.Errorf("%s above every place: %d %.200s", kind, rec.Code, rec.Body)
		}
		f.exec(`DELETE FROM ` + table + ` WHERE id LIKE 'z%' OR id LIKE 'x%'`)

		list := map[string]store.BoundedList{"/groups": store.HostGroups, "/policies": store.Policies}[kind]
		f.exec(`INSERT INTO ` + table + ` (id, name, description, created_at, updated_at) SELECT 'x' || n, 'x' || n, repeat('d', 2000), NOW(), NOW() FROM generate_series(1, 3790) n`)
		_, before, err := list.Size(f.ctx, f.d)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		var made atomic.Int64
		for i := range 40 {
			wg.Go(func() {
				switch code, out := send(http.MethodPost, "/", body(fmt.Sprintf("at-once-%d", i), 900)); code {
				case http.StatusCreated:
					made.Add(1)
				case http.StatusConflict:
				default:
					t.Errorf("%s, 40 at once: %d %.200s", kind, code, out)
				}
			})
		}
		wg.Wait()
		_, after, err := list.Size(f.ctx, f.d)
		if err != nil || after > 8*mib || after+1200 < 8*mib || made.Load() == 40 {
			t.Errorf("%s, 40 at once: %d made, %d bytes before, %d after, %v", kind, made.Load(), before, after, err)
		}
		f.exec(`DELETE FROM ` + table + ` WHERE id LIKE 'x%'`)
		if code, out := send(http.MethodPost, "/", body("second", 10)); code != http.StatusCreated {
			t.Errorf("%s, with room again: %d %s", kind, code, out)
		}
	}
}
