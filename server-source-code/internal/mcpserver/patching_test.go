package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"os"
)

type patchFixture struct {
	*fixture
	host, names, token string
	inspector          *asynq.Inspector
	redis              *miniredis.Miniredis
	patching           *handler.PatchingHandler
}

func newPatchFixture(t *testing.T) *patchFixture {
	f := newFixture(t)
	ctx := context.Background()
	redis := miniredis.RunT(t)
	opts := asynq.RedisClientOpt{Addr: redis.Addr()}
	client := asynq.NewClient(opts)
	inspector := asynq.NewInspector(opts)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	hosts := store.NewHostsStore(f.db)
	pm := "apt"
	h := &models.Host{FriendlyName: "MCP patch fixture", OSType: "Ubuntu", PackageManager: &pm, ApiID: uuid.NewString(), ApiKey: "must-not-leak-" + uuid.NewString()}
	if err := hosts.Create(ctx, h); err != nil {
		t.Fatal(err)
	}
	name := "mcp-test-" + uuid.NewString()
	id := uuid.NewString()
	for _, q := range []struct {
		sql  string
		args []any
	}{{`INSERT INTO packages(id,name,updated_at) VALUES($1,$2,now())`, []any{id, name}}, {`INSERT INTO host_packages(id,host_id,package_id,current_version,available_version,needs_update) VALUES($1,$2,$3,'1','2',true)`, []any{uuid.NewString(), h.ID, id}}} {
		if _, err := f.db.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	ph := handler.NewPatchingHandler(store.NewPatchRunsStore(f.db), store.NewPatchPoliciesStore(f.db), store.NewPatchPolicyAssignmentsStore(f.db), store.NewPatchPolicyExclusionsStore(f.db), hosts, store.NewSettingsStore(f.db), &config.Config{}, client, inspector, nil, nil).
		WithPermissions(store.NewPermissionsStore(f.db)).WithAudit(store.NewAuditLogsStore(f.db)).WithPolicies(policy.NewResolver(store.NewPoliciesStore(f.db)))
	f.s.SetPatchExecutor(ph)
	q := f.authorizeQuery()
	q.Set("scope", HostsRead+" "+PackagesRead+" "+PatchingRead+" "+PatchingWrite)
	return &patchFixture{f, h.ID, name, f.token(q), inspector, redis, ph}
}
func patchData(t *testing.T, r *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out struct {
		Result struct {
			IsError bool           `json:"isError"`
			Data    map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || r.Code != 200 || out.Result.IsError || out.Result.Data == nil {
		t.Fatalf("tool failed: %d %s", r.Code, r.Body.String())
	}
	return out.Result.Data
}
func (f *patchFixture) preview() string {
	f.t.Helper()
	return patchData(f.t, f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}}))["preview_id"].(string)
}
func (f *patchFixture) submit(id string) *httptest.ResponseRecorder {
	return f.callWithArgs(f.token, "submit_selected_updates", map[string]any{"preview_id": id})
}
func (f *patchFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.db.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *patchFixture) hostPolicy(name, schedule string) {
	f.t.Helper()
	id := uuid.NewString()
	f.exec(`INSERT INTO policies (id, name, settings) VALUES ($1, $2, jsonb_build_object('version', 1, 'schedule', $3::jsonb))`, id, name, schedule)
	f.exec(`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ($1, 'host', $2)`, id, f.host)
}

func TestMCPPatchSubmissionAndConcurrentReplay(t *testing.T) {
	f := newPatchFixture(t)
	id := f.preview()
	f.exec(`UPDATE hosts SET last_update = last_update + interval '1 minute' WHERE id=$1`, f.host)
	var count int
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&count); err != nil || count != 0 {
		t.Fatal("preview created a run", err)
	}
	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 6)
	for i := range responses {
		wg.Add(1)
		go func() { defer wg.Done(); responses[i] = f.submit(id) }()
	}
	wg.Wait()
	var runID string
	for _, r := range responses {
		data := patchData(t, r)
		if runID != "" && runID != data["run_id"] {
			t.Fatal("multiple run IDs")
		}
		runID = data["run_id"].(string)
	}
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1 AND triggered_by_user_id=$2`, f.host, f.user).Scan(&count); err != nil || count != 1 {
		t.Fatalf("runs=%d err=%v", count, err)
	}
	tasks, err := f.inspector.ListPendingTasks(queue.QueuePatching)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("tasks=%d err=%v", len(tasks), err)
	}
	if strings.Contains(string(tasks[0].Payload), "patch_all") {
		t.Fatal("broadened selection")
	}
	status := patchData(t, f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": runID}))
	if status["status"] != "queued" {
		t.Fatalf("status=%v", status)
	}
	f.exec(`UPDATE patch_runs SET status='completed',shell_output='must-not-leak',completed_at=now() WHERE id=$1`, runID)
	r := f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": runID})
	if strings.Contains(r.Body.String(), "must-not-leak") || patchData(t, r)["status"] != "completed" {
		t.Fatal(r.Body.String())
	}
	// A completed run must not make the same preview reusable.
	if patchData(t, f.submit(id))["replayed"] != true {
		t.Fatal("completed preview reused")
	}
}

func TestMCPPatchPreviewBoundaries(t *testing.T) {
	for _, tc := range []string{"expired", "inventory changed", "policy changed", "license revoked", "permission revoked", "different grant", "read scope only", "queue unavailable"} {
		t.Run(tc, func(t *testing.T) {
			f := newPatchFixture(t)
			id := f.preview()
			switch tc {
			case "expired":
				f.exec(`UPDATE mcp_patch_requests SET expires_at=now()-interval '1 second' WHERE id=$1`, id)
			case "inventory changed":
				f.exec(`UPDATE host_packages SET available_version='3' WHERE host_id=$1`, f.host)
			case "policy changed":
				f.hostPolicy("MCP policy", `{"patch_delay_type":"immediate"}`)
			case "license revoked":
				f.exec(`UPDATE hosts SET license_refused_platform='linux' WHERE id=$1`, f.host)
			case "permission revoked":
				f.exec(`UPDATE users SET role='readonly' WHERE id=$1`, f.user)
			case "different grant":
				q := f.authorizeQuery()
				q.Set("scope", HostsRead+" "+PackagesRead+" "+PatchingRead+" "+PatchingWrite)
				f.token = f.fixture.token(q)
			case "read scope only":
				q := f.authorizeQuery()
				q.Set("scope", HostsRead+" "+PackagesRead+" "+PatchingRead)
				f.token = f.fixture.token(q)
			case "queue unavailable":
				f.redis.Close()
			}
			r := f.submit(id)
			if !strings.Contains(r.Body.String(), `"isError":true`) && r.Code != 403 {
				t.Fatalf("unexpected success: %s", r.Body.String())
			}
			var count int
			if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1 AND status!='cancelled'`, f.host).Scan(&count); err != nil || count != 0 {
				t.Fatalf("unexpected active run: %d %v", count, err)
			}
		})
	}
}

func TestMCPPatchPreviewRejectsUnselectedOrUnsupportedTargets(t *testing.T) {
	f := newPatchFixture(t)
	for _, names := range [][]string{nil, {}, {f.names, f.names}, {"invented-package"}, {"*"}} {
		r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": names})
		if !strings.Contains(r.Body.String(), `"isError":true`) {
			t.Fatal(r.Body.String())
		}
	}
	f.exec(`UPDATE hosts SET package_manager='pacman' WHERE id=$1`, f.host)
	r := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}})
	if !strings.Contains(r.Body.String(), `"isError":true`) {
		t.Fatal("pacman selected patch allowed", r.Body.String())
	}
}

func TestMCPPatchWindowsTargetsAndScheduling(t *testing.T) {
	for _, kind := range []string{"wua", "winget"} {
		t.Run(kind, func(t *testing.T) {
			f := newPatchFixture(t)
			f.exec(`UPDATE hosts SET os_type='Windows Server 2025',package_manager='winget',agent_version='2.1.8' WHERE id=$1`, f.host)
			identifier := uuid.NewString()
			if kind == "wua" {
				f.exec(`UPDATE host_packages SET wua_guid=$2,wua_revision_number=1 WHERE host_id=$1`, f.host, identifier)
			} else {
				identifier = "Fixture.Application"
				f.exec(`UPDATE host_packages SET winget_id=$2 WHERE host_id=$1`, f.host, identifier)
			}
			f.hostPolicy("Delayed selected updates", `{"patch_delay_type":"delayed","delay_minutes":30}`)
			id := f.preview()
			data := patchData(t, f.submit(id))
			if data["submission_state"] != "submitted" {
				t.Fatal(data)
			}
			runID := data["run_id"].(string)
			items, err := store.NewPatchRunsStore(f.db).ListItems(context.Background(), runID)
			if err != nil || len(items) != 1 || items[0].Identifier != identifier {
				t.Fatalf("items=%v err=%v", items, err)
			}
			tasks, err := f.inspector.ListScheduledTasks(queue.QueuePatching)
			if err != nil || len(tasks) != 1 {
				t.Fatalf("scheduled tasks=%v err=%v", tasks, err)
			}
		})
	}
}

func TestMCPPatchUncertainClaimAndActiveHost(t *testing.T) {
	f := newPatchFixture(t)
	id := f.preview()
	f.exec(`UPDATE mcp_patch_requests SET state='submitting' WHERE id=$1`, id)
	data := patchData(t, f.submit(id))
	if data["submission_state"] != "submitting" || data["replayed"] != true {
		t.Fatal(data)
	}
	var count int
	if err := f.db.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&count); err != nil || count != 0 {
		t.Fatal("uncertain claim dispatched", err)
	}
	first := f.preview()
	if patchData(t, f.submit(first))["submission_state"] != "submitted" {
		t.Fatal("first submission failed")
	}
	second := f.preview()
	for range 2 {
		out := f.submit(second)
		if !strings.Contains(out.Body.String(), `"isError":true`) || strings.Contains(out.Body.String(), "run_id") || !strings.Contains(out.Body.String(), "no job was created") {
			t.Fatalf("failed dispatch must be a tool error without a run ID: %s", out.Body.String())
		}
	}
}

func TestMCPPatchAuditPageAndRollback(t *testing.T) {
	f := newPatchFixture(t)
	id := f.preview()
	data := patchData(t, f.submit(id))
	runID := data["run_id"].(string)
	events, err := store.NewMCPAdminStore(f.db).PatchRequests(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		if e.RunID == runID && e.State == "submitted" && slices.Contains(e.Packages, f.names) {
			found = true
		}
	}
	if !found {
		t.Fatal("submitted request missing from activity")
	}
	tx, err := f.db.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	down, err := os.ReadFile("../migrate/migrations/000091_v2-1-56_mcp_patching.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	up, err := os.ReadFile("../migrate/migrations/000091_v2-1-56_mcp_patching.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), string(down)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE id=$1`, runID).Scan(&count); err != nil || count != 1 {
		t.Fatal("rollback removed job", err)
	}
	if _, err := tx.Exec(context.Background(), string(up)); err != nil {
		t.Fatal(err)
	}
}

type approvalPolicies struct {
	host string
	must *atomic.Bool
}

func (a approvalPolicies) ForHost(_ context.Context, hostID string) (*policy.Effective, error) {
	e := &policy.Effective{}
	e.Approval.ApproverMustDiffer = hostID == a.host && a.must.Load()
	return e, nil
}

func TestMCPPatchHostPolicyApprovalGate(t *testing.T) {
	f := newPatchFixture(t)
	must := &atomic.Bool{}
	must.Store(true)
	f.patching.WithPolicies(approvalPolicies{host: f.host, must: must})
	ctx := context.Background()

	preview := patchData(t, f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}}))
	if p, _ := preview["preview"].(map[string]any); p["approval_required"] != true || !strings.Contains(preview["execution_note"].(string), "second person") {
		t.Fatalf("preview did not show the approval rule: %v", preview)
	}
	out := patchData(t, f.submit(preview["preview_id"].(string)))
	if out["awaiting_approval"] != true {
		t.Fatalf("submit did not report the approval wait: %v", out)
	}
	runID := out["run_id"].(string)
	var status, by string
	if err := f.db.RawQueryRow(ctx, `SELECT status, triggered_by_user_id FROM patch_runs WHERE id=$1`, runID).Scan(&status, &by); err != nil || status != "pending_approval" || by != f.user {
		t.Fatalf("run status=%q by=%q err=%v", status, by, err)
	}
	if tasks, err := f.inspector.ListPendingTasks(queue.QueuePatching); (err != nil && !errors.Is(err, asynq.ErrQueueNotFound)) || len(tasks) != 0 {
		t.Fatalf("a run awaiting approval was queued: tasks=%d err=%v", len(tasks), err)
	}
	if again := patchData(t, f.submit(preview["preview_id"].(string))); again["replayed"] != true || again["awaiting_approval"] != true {
		t.Fatalf("replay lost the approval wait: %v", again)
	}

	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	actx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(ctx, f.db), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, f.user)
	rec := httptest.NewRecorder()
	f.patching.ApproveRun(rec, httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/approve", nil).WithContext(actx))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "approver_is_requester") {
		t.Fatalf("requester approved their own MCP run: %d %s", rec.Code, rec.Body.String())
	}
	if before := patchData(t, f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": runID})); before["status"] != "pending_approval" || before["approved_run_id"] != nil {
		t.Fatalf("run before approval: %v", before)
	}
	approver := uuid.NewString()
	if err := store.NewUsersStore(f.db).Create(ctx, &models.User{ID: approver, Username: approver, Email: approver + "@example.invalid", Role: "superadmin", IsActive: true}); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	f.patching.ApproveRun(rec, httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/approve", nil).WithContext(context.WithValue(actx, middleware.UserIDKey, approver)))
	if rec.Code != http.StatusOK {
		t.Fatalf("second user could not approve: %d %s", rec.Code, rec.Body.String())
	}
	after := patchData(t, f.callWithArgs(f.token, "get_patch_run", map[string]any{"run_id": runID}))
	if after["approved_run_id"] != runID || after["run_id"] == runID || after["host_id"] != f.host || after["status"] != "queued" {
		t.Fatalf("get_patch_run did not follow the approval: %v", after)
	}
	f.exec(`UPDATE patch_runs SET status='cancelled' WHERE host_id=$1`, f.host)

	must.Store(false)
	drift := f.preview()
	must.Store(true)
	r := f.submit(drift)
	if !strings.Contains(r.Body.String(), `"isError":true`) || !strings.Contains(r.Body.String(), "preview again") {
		t.Fatalf("an approval rule added after the preview was not caught: %s", r.Body.String())
	}
	var n int
	if err := f.db.RawQueryRow(ctx, `SELECT count(*) FROM patch_runs WHERE host_id=$1 AND status <> 'cancelled'`, f.host).Scan(&n); err != nil || n != 0 {
		t.Fatalf("runs=%d err=%v", n, err)
	}
}

type windowPolicies struct {
	host     string
	schedule *atomic.Pointer[policy.ScheduleSettings]
	must     bool
}

func (w windowPolicies) ForHost(_ context.Context, hostID string) (*policy.Effective, error) {
	e := &policy.Effective{Sources: map[string]policy.Source{"schedule.trigger": {Kind: "policy", PolicyName: "Night shift"}}}
	if hostID == w.host {
		e.Schedule = *w.schedule.Load()
		e.Approval.ApproverMustDiffer = w.must
	}
	return e, nil
}

func dailyWindow(start time.Time, minutes int32) *policy.ScheduleSettings {
	daily, tz := "daily", "UTC"
	at := start.UTC().Format("15:04")
	return &policy.ScheduleSettings{Trigger: "recurring", Recurrence: &daily, WindowStart: &at, WindowMinutes: &minutes, Timezone: &tz}
}

func TestMCPPatchMaintenanceWindow(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)
	runs := func(f *patchFixture) int {
		var n int
		if err := f.db.RawQueryRow(ctx, `SELECT count(*) FROM patch_runs WHERE host_id=$1`, f.host).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	f := newPatchFixture(t)
	schedule := &atomic.Pointer[policy.ScheduleSettings]{}
	schedule.Store(dailyWindow(now.Add(3*time.Hour), 60))
	f.patching.WithPolicies(windowPolicies{host: f.host, schedule: schedule})
	preview := patchData(t, f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}}))
	p, _ := preview["preview"].(map[string]any)
	w, _ := p["untrusted"].(map[string]any)["maintenance_window"].(map[string]any)
	if w["restricted"] != true || w["open"] != false || w["timezone"] != "UTC" || w["policy_name"] != "Night shift" ||
		w["start"] != now.Add(3*time.Hour).Format(time.RFC3339) || w["end"] != now.Add(4*time.Hour).Format(time.RFC3339) {
		t.Fatalf("closed window in preview: %v", w)
	}
	if !strings.Contains(preview["execution_note"].(string), "closed now") {
		t.Fatalf("note: %v", preview["execution_note"])
	}
	r := f.submit(preview["preview_id"].(string))
	body := r.Body.String()
	if !strings.Contains(body, `"isError":true`) || !strings.Contains(body, "maintenance window") || !strings.Contains(body, "can_manage_policies") || !strings.Contains(body, "Host Policies") || strings.Contains(body, "run_id") {
		t.Fatalf("submit outside the window: %s", body)
	}
	if n := runs(f); n != 0 {
		t.Fatalf("a run was created outside the window: %d", n)
	}

	schedule.Store(dailyWindow(now.Add(-10*time.Minute), 60))
	out := patchData(t, f.submit(f.preview()))
	var deadline time.Time
	var status string
	if err := f.db.RawQueryRow(ctx, `SELECT status, dispatch_deadline FROM patch_runs WHERE id=$1`, out["run_id"]).Scan(&status, &deadline); err != nil {
		t.Fatal(err)
	}
	if want := now.Add(50 * time.Minute); status != "queued" || !deadline.Equal(want) {
		t.Fatalf("run in an open window: status=%q deadline=%v want %v", status, deadline, want)
	}
	f.exec(`UPDATE patch_runs SET status='cancelled' WHERE host_id=$1`, f.host)

	g := newPatchFixture(t)
	g.patching.WithPolicies(windowPolicies{host: g.host, schedule: schedule, must: true})
	out = patchData(t, g.submit(g.preview()))
	if out["awaiting_approval"] != true {
		t.Fatalf("four-eyes inside the window: %v", out)
	}
	if err := g.db.RawQueryRow(ctx, `SELECT status, dispatch_deadline FROM patch_runs WHERE id=$1`, out["run_id"]).Scan(&status, &deadline); err != nil || status != "pending_approval" || !deadline.Equal(now.Add(50*time.Minute)) {
		t.Fatalf("pending run: status=%q deadline=%v err=%v", status, deadline, err)
	}
	g.exec(`UPDATE patch_runs SET status='cancelled' WHERE host_id=$1`, g.host)

	window, two := *schedule.Load(), int32(120)
	window.PatchDelayType, window.ManualDelayMinutes = "delayed", &two
	schedule.Store(&window)
	late := g.submit(g.preview())
	if b := late.Body.String(); !strings.Contains(b, `"isError":true`) || !strings.Contains(b, "a delay of 120 minutes") || !strings.Contains(b, "Policy that sets the window: Night shift") || !strings.Contains(b, "can_manage_policies") || strings.Contains(b, "run_id") {
		t.Fatalf("a run delayed past the window: %s", b)
	}
	var open int
	if err := g.db.RawQueryRow(ctx, `SELECT count(*) FROM patch_runs WHERE host_id=$1 AND status <> 'cancelled'`, g.host).Scan(&open); err != nil || open != 0 {
		t.Fatalf("runs after a late refusal: %d %v", open, err)
	}

	for _, trigger := range []string{"manual", "on_available", "on_available_delay"} {
		schedule.Store(&policy.ScheduleSettings{Trigger: trigger})
		pv := patchData(t, g.callWithArgs(g.token, "preview_selected_updates", map[string]any{"host_id": g.host, "package_names": []string{g.names}}))
		if mw := pv["preview"].(map[string]any)["untrusted"].(map[string]any)["maintenance_window"].(map[string]any); mw["restricted"] != false {
			t.Fatalf("%s: %v", trigger, mw)
		}
		res := patchData(t, g.submit(pv["preview_id"].(string)))
		var dl *time.Time
		if err := g.db.RawQueryRow(ctx, `SELECT dispatch_deadline FROM patch_runs WHERE id=$1`, res["run_id"]).Scan(&dl); err != nil || dl != nil {
			t.Fatalf("%s: deadline %v err %v", trigger, dl, err)
		}
		g.exec(`UPDATE patch_runs SET status='cancelled' WHERE host_id=$1`, g.host)
	}
}

func TestMCPPatchNamesThePolicyWithoutAStartTime(t *testing.T) {
	f := newPatchFixture(t)
	f.hostPolicy("Lost delay", `{"patch_delay_type":"delayed"}`)
	b := f.callWithArgs(f.token, "preview_selected_updates", map[string]any{"host_id": f.host, "package_names": []string{f.names}}).Body.String()
	if !strings.Contains(b, `"isError":true`) || !strings.Contains(b, "Lost delay") || !strings.Contains(b, "no number of minutes") || !strings.Contains(b, "can_manage_policies") || strings.Contains(b, "run immediately") {
		t.Fatalf("refusal: %s", b)
	}
}
