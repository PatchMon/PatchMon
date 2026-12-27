package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func newListReadFixture(t *testing.T) *readFixture {
	f := newReadFixture(t)
	f.d = pgtest.OpenEmpty(t)
	f.mux.Get("/alerts", NewAlertsHandler(store.NewAlertsStore(f.d), nil, f.d).List)
	f.mux.Get("/alerts/overview", NewAlertsHandler(store.NewAlertsStore(f.d), nil, f.d).Overview)
	hosts := NewDashboardHandler(store.NewDashboardStore(f.d), store.NewHostsStore(f.d), store.NewPackagesStore(f.d), nil, nil, nil, nil)
	f.mux.Get("/all-hosts", hosts.Hosts)
	f.mux.Get("/patch-runs", f.h.ListRuns)
	return f
}

func (f *readFixture) alerts(n int) {
	f.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, is_active, created_at, updated_at)
		SELECT 'a' || n, CASE WHEN n % 3 = 0 THEN 'host_down' ELSE 'server_update' END, CASE WHEN n % 2 = 0 THEN 'critical' ELSE 'warning' END, 't' || n, repeat('x', 300), jsonb_build_object('a', repeat('x', 300)), true, NOW() AT TIME ZONE 'UTC', NOW() FROM generate_series(1, $1) n`, n)
}

func TestAlertsWithoutAPageHaveAnEnd(t *testing.T) {
	f := newListReadFixture(t)
	f.alerts(2500)
	f.exec(`UPDATE alerts SET resolved_at = created_at, created_at = created_at - interval '3 days' WHERE id IN ('a1', 'a2')`)
	f.exec(`INSERT INTO alert_history (id, alert_id, action, created_at) VALUES ('h1', 'a1', 'resolved', NOW()), ('h2', 'a2', 'Done', NOW()), ('h3', 'a3', 'done', NOW() - interval '1 hour'), ('h4', 'a3', 'acknowledged', NOW())`)
	user := seedEditUser(t, store.NewUsersStore(f.d), "admin")
	f.exec(`UPDATE alerts SET assigned_to_user_id = $1 WHERE id IN ('a1', 'a4', 'a5')`, user.ID)

	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	out := &discardedAnswer{h: http.Header{}}
	live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/alerts", nil)) }))
	t.Logf("alerts: answer %.1f MiB, asked for %.1f MiB, took %.1f MiB", float64(out.n)/mib, float64(out.place)/mib, float64(live)/mib)
	if out.code != http.StatusOK || out.place != 1000*readAlertRow || live > out.place*3/2+3*mib {
		t.Errorf("alerts: %d, asked for %d, took %d", out.code, out.place, live)
	}
	var list struct {
		Data  []json.RawMessage `json:"data"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(f.get("/alerts").Body.Bytes(), &list); err != nil || len(list.Data) != 1000 || list.Total != 2500 {
		t.Errorf("%d alerts of %d, %v", len(list.Data), list.Total, err)
	}

	for _, tz := range []string{"Asia/Kolkata", "Asia/Calcutta", "Europe/Kiev", "America/Los_Angeles", "Not/AZone", ""} {
		var o struct {
			Data store.AlertOverview `json:"data"`
		}
		rec := f.get("/alerts/overview?tz=" + tz)
		if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code != http.StatusOK || len(o.Data.Days) != 30 {
			t.Fatalf("%q: %d %.300s %v", tz, rec.Code, rec.Body, err)
		}
		today, before := o.Data.Days[29], o.Data.Days[26]
		if today.Created != 2498 || today.Resolved != 2 || today.Critical != 1249 || today.Warning != 1249 || before.Created != 2 {
			t.Errorf("%q: today %+v, three days ago %+v", tz, today, before)
		}
		if loc, err := time.LoadLocation(tz); err == nil && tz != "" && today.Day != time.Now().In(loc).Format(time.DateOnly) {
			t.Errorf("%q: today is %s", tz, today.Day)
		}
		if got := o.Data.ByType; len(got) != 2 || got[0].Type != "server_update" || got[0].Count != 1667 || got[1].Count != 833 {
			t.Errorf("by type %+v", got)
		}
		if got := o.Data.OpenByAssignee; len(got) != 2 || got[0].UserID != "" || got[0].Count != 2496 || got[1].UserID != user.ID || got[1].Count != 2 {
			t.Errorf("open by assignee %+v", got)
		}
		if len(o.Data.Recent) != 5 {
			t.Errorf("%d recent alerts", len(o.Data.Recent))
		}
	}
}

func TestTheHostListWaitsForAPlace(t *testing.T) {
	f := newListReadFixture(t)
	f.exec(`INSERT INTO hosts (id, friendly_name, hostname, ip, os_type, os_version, status, api_id, api_key, notes, last_update, created_at, updated_at)
		SELECT gen_random_uuid(), 'host-' || n, 'host-' || n || '.example.org', '10.0.0.1', 'debian', '12', 'pending', 'p' || n, 'k' || n, repeat('x', 1000), NOW(), NOW(), NOW() FROM generate_series(1, 5000) n`)
	shrinkReadLane(t, 1<<40, time.Second, time.Minute)
	out := &discardedAnswer{h: http.Header{}}
	live := int64(peakHeap(func() { f.ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/all-hosts", nil)) }))
	t.Logf("hosts: answer %.1f MiB, asked for %.1f MiB, took %.1f MiB", float64(out.n)/mib, float64(out.place)/mib, float64(live)/mib)
	if out.code != http.StatusOK || out.place != 5000*readHostRow+5000*1000*readTextBytes || live > out.place*3/2+3*mib {
		t.Errorf("hosts: %d, asked for %d, took %d", out.code, out.place, live)
	}
	f.get("/all-hosts?limit=100")
	if used(readLane)+used(usualReadLane) != 0 {
		t.Error("a place was kept")
	}
}

func TestAListOfRunsHasShortErrors(t *testing.T) {
	f := newListReadFixture(t)
	hostID := f.host("[]")
	run := func(message *string) string {
		id := uuid.NewString()
		f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, error_message, created_at, updated_at) VALUES ($1, $2, 'j', 'patch_all', 'failed', $3, NOW(), NOW())`, id, hostID, message)
		return id
	}
	long := strings.Repeat("é", 8000)
	longID, noneID := run(&long), run(nil)
	f.h.patchRuns = store.NewPatchRunsStore(f.d)
	var out struct {
		Runs []struct {
			ID    string  `json:"id"`
			Error *string `json:"error_message"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(f.get("/patch-runs?limit=200").Body.Bytes(), &out); err != nil || len(out.Runs) != 2 {
		t.Fatalf("%d runs, %v", len(out.Runs), err)
	}
	for _, r := range out.Runs {
		if r.ID == longID && (r.Error == nil || *r.Error != long[:2048]) || r.ID == noneID && r.Error != nil {
			t.Errorf("%s: %.40v", r.ID, r.Error)
		}
	}
	if body := f.get("/runs/" + longID).Body.String(); !strings.Contains(body, long) {
		t.Error("the page of a run has no full error")
	}
}
