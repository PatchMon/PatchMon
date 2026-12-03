package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

type fixedAgents []string

func (f fixedAgents) GetConnectedApiIDs(string) []string { return f }

type attentionFixture struct {
	t *testing.T
	d *database.DB
	h *AttentionHandler
}

func newAttentionFixture(t *testing.T) *attentionFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	p := &hostctx.DBResolver{Default: d}
	perms := store.NewPermissionsStore(p)
	roles := []models.RolePermission{
		{ID: "r-all", Role: "att_all", CanViewDashboard: true, CanViewHosts: true, CanViewReports: true, CanManagePatching: true},
		{ID: "r-hosts", Role: "att_hosts", CanViewDashboard: true, CanViewHosts: true},
		{ID: "r-reports", Role: "att_reports", CanViewDashboard: true, CanViewReports: true},
		{ID: "r-dash", Role: "att_dash", CanViewDashboard: true},
	}
	for i := range roles {
		if err := perms.UpsertRole(context.Background(), &roles[i]); err != nil {
			t.Fatal(err)
		}
	}
	f := &attentionFixture{t: t, d: d}
	f.h = NewAttentionHandler(store.NewAttentionStore(p), perms, store.NewSettingsStore(p), nil).
		WithConnectedAgents(fixedAgents{"api-live"}).
		WithPolicies(policy.NewResolver(store.NewPoliciesStore(p)))
	f.exec(`INSERT INTO settings (id, updated_at) SELECT 'att-settings', NOW() WHERE NOT EXISTS (SELECT 1 FROM settings)`)
	f.exec(`UPDATE settings SET update_interval = 60, alerts_enabled = true`)
	for _, u := range []string{"u-alice", "u-bob"} {
		f.exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES ('` + u + `', '` + u[2:] + `', '` + u + `@example.test', 'att_all', NOW())`)
	}
	return f
}

func (f *attentionFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *attentionFixture) host(id, apiID string, lastUpdate time.Time, reboot bool) {
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, last_update, needs_reboot)
		VALUES ($1, $1, 'linux', '1', NOW(), $2, $2, $3, $4)`, id, apiID, lastUpdate, reboot)
}

func (f *attentionFixture) get(role, userID string) (int, store.Attention) {
	f.t.Helper()
	ctx := context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), f.d), middleware.UserRoleKey, role), middleware.UserIDKey, userID)
	rec := httptest.NewRecorder()
	f.h.Get(rec, httptest.NewRequest(http.MethodGet, "/api/v1/dashboard/attention", nil).WithContext(ctx))
	var out store.Attention
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			f.t.Fatal(err)
		}
	}
	return rec.Code, out
}

func (f *attentionFixture) seed() {
	now := time.Now().UTC()
	old := now.Add(-5 * time.Hour)
	f.host("h-offline", "api-offline", old, false)
	f.host("h-live-stale", "api-live", old, false)
	f.host("h-web", "api-web", now, false)
	f.host("h-sec", "api-sec", now, true)
	f.host("h-ok", "api-ok", now, false)
	f.host("h-down", "api-down", now, false)

	f.exec(`INSERT INTO packages (id, name, updated_at) VALUES ('p1', 'openssl', NOW()), ('p2', 'curl', NOW())`)
	f.exec(`INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, is_security_update) VALUES
		('hp1', 'h-sec', 'p1', '1', true, true), ('hp2', 'h-sec', 'p2', '1', true, true), ('hp3', 'h-web', 'p1', '1', true, false)`)

	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at, created_at, completed_at) VALUES
		('run-failed', 'h-web', 'j1', 'patch_all', 'failed', NOW(), NOW() - interval '2 hours', NOW() - interval '1 hour'),
		('run-old-failed', 'h-ok', 'j2', 'patch_all', 'failed', NOW(), NOW() - interval '3 days', NOW() - interval '3 days'),
		('run-superseded', 'h-sec', 'j3', 'patch_all', 'failed', NOW(), NOW() - interval '3 hours', NOW() - interval '3 hours'),
		('run-fixed', 'h-sec', 'j4', 'patch_all', 'completed', NOW(), NOW() - interval '1 hour', NOW() - interval '30 minutes')`)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at, created_at, triggered_by_user_id, approval_required_by_policy, dispatch_deadline) VALUES
		('run-by-alice', 'h-ok', 'j5', 'patch_all', 'pending_approval', NOW(), NOW(), 'u-alice', true, NULL),
		('run-window-closed', 'h-web', 'j6', 'patch_all', 'pending_approval', NOW(), NOW() - interval '1 day', 'u-alice', false, NOW() - interval '1 hour')`)

	f.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, updated_at) VALUES
		('al-down', 'host_down', 'critical', 'Host down', 'm', '{"host_id":"h-down"}', NOW()),
		('al-crit', 'server_update', 'critical', 'Critical thing', 'm', NULL, NOW()),
		('al-acked', 'other', 'critical', 'Already seen', 'm', NULL, NOW()),
		('al-warn', 'other', 'warning', 'Just a warning', 'm', NULL, NOW())`)
	f.exec(`INSERT INTO alerts (id, type, severity, title, message, updated_at, created_at) VALUES
		('al-auto', 'other', 'critical', 'Auto-assigned', 'm', NOW(), NOW() - interval '10 minutes')`)
	f.exec(`INSERT INTO alert_history (id, alert_id, user_id, action, created_at) VALUES
		('ah1', 'al-crit', NULL, 'created', NOW() - interval '1 minute'),
		('ah2', 'al-acked', NULL, 'created', NOW() - interval '2 minutes'),
		('ah3', 'al-acked', 'u-bob', 'acknowledged', NOW() - interval '1 minute'),
		('ah4', 'al-auto', NULL, 'created', NOW() - interval '10 minutes'),
		('ah5', 'al-auto', NULL, 'assigned', NOW() - interval '10 minutes')`)
}

func itemIDs(a store.Attention) map[string]store.AttentionItem {
	out := map[string]store.AttentionItem{}
	for _, it := range a.Items {
		out[it.ID] = it
	}
	return out
}

func TestAttentionRanksAndCountsForFullAccess(t *testing.T) {
	f := newAttentionFixture(t)
	f.seed()

	code, a := f.get("att_all", "u-bob")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	items := itemIDs(a)
	for _, want := range []string{"host-h-down", "host-h-offline", "alert-al-crit", "alert-al-auto", "run-run-failed", "host-h-sec", "run-run-by-alice"} {
		if _, ok := items[want]; !ok {
			t.Fatalf("missing %s in %+v", want, a.Items)
		}
	}
	for _, unwanted := range []string{"host-h-live-stale", "host-h-ok", "run-run-old-failed", "run-run-superseded", "alert-al-down", "alert-al-acked", "alert-al-warn", "run-run-window-closed"} {
		if _, ok := items[unwanted]; ok {
			t.Fatalf("%s should not be listed", unwanted)
		}
	}
	if a.Items[0].ID != "host-h-down" || a.Items[1].ID != "alert-al-crit" {
		t.Fatalf("ranking: first two are %s, %s", a.Items[0].ID, a.Items[1].ID)
	}
	if a.Truncated {
		t.Fatal("no source reached its row limit")
	}
	if items["alert-al-crit"].Link != "/reporting?tab=alerts&status=unacknowledged&severity=critical" {
		t.Fatalf("alert link %q", items["alert-al-crit"].Link)
	}
	if items["run-run-by-alice"].Reasons[0].Code != store.ReasonApprovalYours {
		t.Fatalf("bob can approve alice's run: %+v", items["run-run-by-alice"].Reasons)
	}
	s := a.Summary
	if *s.TotalHosts != 6 || *s.OfflineHosts != 2 || *s.SecurityUpdates != 2 || *s.HostsNeedingReboot != 1 ||
		*s.FailedRuns != 1 || *s.AwaitingApproval != 1 || *s.AwaitingYourApproval != 1 ||
		*s.UnacknowledgedAlerts != 4 || *s.UnacknowledgedCritical != 3 || *s.UnacknowledgedError != 0 || *s.HostsAwaitingData != 4 {
		b, _ := json.Marshal(s)
		t.Fatalf("summary %s", b)
	}

	_, mine := f.get("att_all", "u-alice")
	if it := itemIDs(mine)["run-run-by-alice"]; it.Reasons[0].Code != store.ReasonApprovalWaiting || it.Rank != 30 {
		t.Fatalf("alice requested the run under four-eyes, so it waits for someone else: %+v", it)
	}
	if *mine.Summary.AwaitingYourApproval != 0 {
		t.Fatalf("awaiting your approval for alice: %d", *mine.Summary.AwaitingYourApproval)
	}
}

func TestAttentionOmitsWhatTheRoleCannotView(t *testing.T) {
	f := newAttentionFixture(t)
	f.seed()

	_, hosts := f.get("att_hosts", "")
	for _, it := range hosts.Items {
		if it.Kind == store.AttentionKindAlert {
			t.Fatalf("hosts-only role sees alert %s", it.ID)
		}
		if it.Reasons[0].Code == store.ReasonApprovalYours {
			t.Fatalf("role without can_manage_patching is asked to approve %s", it.ID)
		}
		for _, r := range it.Reasons {
			if r.Code == store.ReasonHostDownAlert {
				t.Fatalf("hosts-only role learns of a host_down alert via %s", it.ID)
			}
		}
	}
	if hosts.Summary.UnacknowledgedAlerts != nil || hosts.Summary.TotalHosts == nil {
		t.Fatalf("hosts-only summary: %+v", hosts.Summary)
	}
	if _, ok := itemIDs(hosts)["host-h-down"]; ok {
		t.Fatal("hosts-only role sees a host flagged only by an alert it cannot view")
	}

	_, reports := f.get("att_reports", "")
	for _, it := range reports.Items {
		if it.Kind != store.AttentionKindAlert || it.HostID != "" || it.RunID != "" {
			t.Fatalf("reports-only role sees %+v", it)
		}
	}
	if reports.Summary.TotalHosts != nil || reports.Summary.FailedRuns != nil || reports.Summary.UnacknowledgedAlerts == nil {
		t.Fatalf("reports-only summary: %+v", reports.Summary)
	}
	if _, ok := itemIDs(reports)["alert-al-down"]; !ok {
		t.Fatal("reports-only role should see the host_down alert itself, as no host row explains it")
	}

	_, dash := f.get("att_dash", "")
	if len(dash.Items) != 0 || dash.Total != 0 || dash.Summary.TotalHosts != nil || dash.Summary.UnacknowledgedAlerts != nil {
		t.Fatalf("dashboard-only role: %+v", dash)
	}

	f.exec(`UPDATE settings SET alerts_enabled = false`)
	_, off := f.get("att_all", "")
	if off.Summary.UnacknowledgedAlerts != nil {
		t.Fatal("alerts are off, so no alert facts")
	}
	for _, it := range off.Items {
		if it.Kind == store.AttentionKindAlert {
			t.Fatalf("alerts are off but %s is listed", it.ID)
		}
	}

	if code, _ := f.get("no_such_role", ""); code != http.StatusForbidden {
		t.Fatalf("unknown role: %d", code)
	}
}

func TestAttentionCountsEveryOfflineHostAndPutsFreshOutagesFirst(t *testing.T) {
	f := newAttentionFixture(t)
	now := time.Now().UTC()
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("h-stale-%02d", i)
		f.host(id, "api-"+id, now.Add(-time.Duration(3+i)*time.Hour), false)
	}
	f.host("h-just-down", "api-just-down", now, false)
	f.exec(`INSERT INTO alerts (id, type, severity, title, message, metadata, updated_at) VALUES
		('al-just-down', 'host_down', 'critical', 'Host down', 'm', '{"host_id":"h-just-down"}', NOW())`)

	_, a := f.get("att_all", "")
	if *a.Summary.OfflineHosts != 31 {
		t.Fatalf("offline %d, want 31", *a.Summary.OfflineHosts)
	}
	if len(a.Items) != 8 || !a.Truncated {
		t.Fatalf("items %d truncated %v", len(a.Items), a.Truncated)
	}
	if a.Items[0].ID != "host-h-just-down" || a.Items[1].ID != "host-h-stale-00" {
		t.Fatalf("order: %s, %s", a.Items[0].ID, a.Items[1].ID)
	}
}

func TestAttentionLeavesAlertsOutWhenSettingsCannotBeRead(t *testing.T) {
	f := newAttentionFixture(t)
	f.seed()
	f.exec(`ALTER TABLE settings RENAME TO settings_hidden`)
	code, a := f.get("att_all", "")
	if code != http.StatusOK || a.Summary.UnacknowledgedAlerts != nil {
		t.Fatalf("status %d, alerts %v", code, a.Summary.UnacknowledgedAlerts)
	}
	for _, it := range a.Items {
		if it.Kind == store.AttentionKindAlert {
			t.Fatalf("alert %s listed without settings", it.ID)
		}
	}
}

func TestAttentionAnswers503WhenTheDatabaseIsDown(t *testing.T) {
	f := newAttentionFixture(t)
	f.d.Close()
	if code, _ := f.get("att_all", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", code)
	}
}

func TestAlertsListFiltersUnacknowledged(t *testing.T) {
	f := newAttentionFixture(t)
	f.seed()
	p := &hostctx.DBResolver{Default: f.d}
	rows, total, err := store.NewAlertsStore(p).ListFiltered(hostctx.WithDB(context.Background(), f.d), store.AlertListParams{Status: store.AlertStatusUnacknowledged})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, r := range rows {
		got[r.ID] = true
	}
	if total != 4 || !got["al-down"] || !got["al-crit"] || !got["al-auto"] || !got["al-warn"] || got["al-acked"] {
		t.Fatalf("total %d, ids %v", total, got)
	}
}
