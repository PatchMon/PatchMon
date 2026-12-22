package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/calendar"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store/storetest"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	goredis "github.com/redis/go-redis/v9"
)

const calendarNastyHost = `db,01;edge\west`

type calendarFixture struct {
	t        *testing.T
	d        *database.DB
	h        *CalendarHandler
	router   chi.Router
	mu       sync.Mutex
	sessions map[string]string
}

func newCalendarFixture(t *testing.T) *calendarFixture {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	p := &hostctx.DBResolver{Default: d}
	perms := store.NewPermissionsStore(p)
	ctx := context.Background()
	for _, rp := range []*models.RolePermission{
		{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true, CanViewCalendar: true, CanSubscribeCalendar: true},
		{ID: "r-cal-none", Role: "cal_none"},
		{ID: "r-cal-admin", Role: "cal_admin", CanViewHosts: true, CanManageUsers: true, CanViewCalendar: true, CanSubscribeCalendar: true},
	} {
		if err := perms.UpsertRole(ctx, rp); err != nil {
			t.Fatal(err)
		}
	}
	f := &calendarFixture{t: t, d: d}
	f.exec(`INSERT INTO settings (id, updated_at) SELECT 'cal-settings', NOW() WHERE NOT EXISTS (SELECT 1 FROM settings)`)
	for _, u := range [][2]string{{"u-owner", "cal_viewer"}, {"u-other", "cal_viewer"}, {"u-admin", "cal_admin"}} {
		f.exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES ('` + u[0] + `', '` + u[0] + `', '` + u[0] + `@example.test', '` + u[1] + `', NOW())`)
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ('h-cal', '` + calendarNastyHost + `', 'linux', '1', NOW(), 'h-cal', 'h-cal')`)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at, created_at, started_at, completed_at, policy_name)
		VALUES ('run-cal', 'h-cal', 'job', 'patch_all', 'completed', NOW(), NOW() - interval '2 hours', NOW() - interval '2 hours', NOW() - interval '1 hour', 'Nightly; core')`)
	f.exec(`INSERT INTO host_reboots (id, host_id, status, source, created_at, updated_at) VALUES ('rb-cal', 'h-cal', 'completed', 'manual', NOW() - interval '3 hours', NOW())`)
	f.exec(`INSERT INTO job_history (id, job_id, queue_name, job_name, host_id, status, updated_at, created_at, completed_at)
		VALUES ('jh-cal', 'j', 'agent-commands', 'report_now', 'h-cal', 'completed', NOW(), NOW() - interval '4 hours', NOW() - interval '4 hours')`)
	f.h = NewCalendarHandler(store.NewCalendarStore(p), store.NewUsersStore(p), perms, store.NewSettingsStore(p), store.NewAuditLogsStore(p), nil, &config.Config{}, nil)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(hostctx.WithDB(r.Context(), d)))
		})
	})
	r.Get("/api/v1/calendar-feed/{feedId}/{secret}.ics", f.h.ServeFeed)
	f.router = r
	return f
}

func (f *calendarFixture) exec(sql string) {
	f.t.Helper()
	if _, err := f.d.Exec(context.Background(), sql); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *calendarFixture) as(userID, role string, fn http.HandlerFunc, method, target, body string, params ...string) (int, string) {
	f.t.Helper()
	rc := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rc.URLParams.Add(params[i], params[i+1])
	}
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), f.d), chi.RouteCtxKey, rc),
		middleware.UserRoleKey, role), middleware.UserIDKey, userID)
	if sid := f.session(userID); sid != "" {
		ctx = context.WithValue(ctx, middleware.SessionIDKey, sid)
	}
	rec := httptest.NewRecorder()
	fn(rec, httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx))
	return rec.Code, rec.Body.String()
}

func (f *calendarFixture) session(userID string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions == nil {
		f.sessions = map[string]string{}
	}
	if sid, ok := f.sessions[userID]; ok {
		return sid
	}
	sess, err := storetest.Session(context.Background(), f.d, userID)
	sid := ""
	if err == nil {
		sid = sess.ID
	}
	f.sessions[userID] = sid
	return sid
}

func (f *calendarFixture) fetch(path string) (int, string, http.Header) {
	f.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "cal.example.test"
	f.router.ServeHTTP(rec, req)
	return rec.Code, strings.ReplaceAll(rec.Body.String(), "\r\n ", ""), rec.Header()
}

func (f *calendarFixture) create(body string) (string, string) {
	f.t.Helper()
	code, out := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", body)
	if code != http.StatusCreated {
		f.t.Fatalf("create = %d %s", code, out)
	}
	var res struct {
		Feed feedResponse `json:"feed"`
		Path string       `json:"path"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		f.t.Fatal(err)
	}
	return res.Feed.ID, res.Path
}

func TestCalendarFeedLifecycle(t *testing.T) {
	f := newCalendarFixture(t)
	id, path := f.create(`{"name":"Ops","filter":{"kinds":["patch_run","reboot"]}}`)
	if !strings.HasPrefix(path, "/api/v1/calendar-feed/"+id+"/") || !strings.HasSuffix(path, ".ics") {
		t.Fatalf("path = %q", path)
	}

	code, body, hdr := f.fetch(path)
	if code != http.StatusOK {
		t.Fatalf("fetch = %d %s", code, body)
	}
	if hdr.Get("Content-Type") != "text/calendar; charset=utf-8" || hdr.Get("Cache-Control") != "private, max-age=300" || hdr.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("headers = %v", hdr)
	}
	if !strings.Contains(body, `SUMMARY:Patch run: Nightly\; core (1 host)`) || !strings.Contains(body, "UID:patch_run-run-cal@cal.example.test") {
		t.Errorf("feed missing the run:\n%s", body)
	}
	if strings.Contains(body, "db\\,01") || strings.Contains(body, "edge") {
		t.Errorf("minimal feed leaked the host name:\n%s", body)
	}

	var fetchCount int64
	if err := f.d.RawQueryRow(context.Background(), `SELECT fetch_count FROM calendar_feeds WHERE id = $1`, id).Scan(&fetchCount); err != nil || fetchCount != 1 {
		t.Errorf("fetch_count = %d, %v", fetchCount, err)
	}

	code, out := f.as("u-owner", "cal_viewer", f.h.UpdateFeed, http.MethodPatch, "/", `{"detail_level":"full"}`, "id", id)
	if code != http.StatusBadRequest || !strings.Contains(out, "detail_level_not_allowed") {
		t.Errorf("full detail above the admin max = %d %s", code, out)
	}
	f.exec(`UPDATE settings SET calendar_feed_max_detail = 'full'`)
	if code, out := f.as("u-owner", "cal_viewer", f.h.UpdateFeed, http.MethodPatch, "/", `{"detail_level":"full"}`, "id", id); code != http.StatusOK {
		t.Fatalf("patch = %d %s", code, out)
	}
	if _, body, _ := f.fetch(path); !strings.Contains(body, `Host names: db\,01\;edge\\west`) {
		t.Errorf("full feed should list escaped host names:\n%s", body)
	}
	f.exec(`UPDATE settings SET calendar_feed_max_detail = 'minimal'`)
	if _, body, _ := f.fetch(path); strings.Contains(body, "Host names") {
		t.Errorf("lowering the admin max must make full feeds serve minimal:\n%s", body)
	}

	_, notFound, _ := f.fetch("/api/v1/calendar-feed/00000000-0000-0000-0000-000000000000/" + strings.Repeat("A", 43) + ".ics")
	expect404 := func(label, p string) {
		t.Helper()
		code, body, _ := f.fetch(p)
		if code != http.StatusNotFound || body != notFound {
			t.Errorf("%s: got %d %q, want the uniform 404 %q", label, code, body, notFound)
		}
	}
	secret := strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/calendar-feed/"+id+"/"), ".ics")
	expect404("wrong secret", "/api/v1/calendar-feed/"+id+"/"+strings.Repeat("B", 43)+".ics")
	expect404("garbage id", "/api/v1/calendar-feed/not-a-uuid/"+secret+".ics")
	expect404("short secret", "/api/v1/calendar-feed/"+id+"/abc.ics")

	f.exec(`UPDATE settings SET calendar_feeds_enabled = false`)
	expect404("feeds disabled", path)
	if code, out := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"x"}`); code != http.StatusForbidden || !strings.Contains(out, "calendar_feeds_disabled") {
		t.Errorf("create while disabled = %d %s", code, out)
	}
	if code, out := f.as("u-owner", "cal_viewer", f.h.RegenerateFeed, http.MethodPost, "/", ``, "id", id); code != http.StatusForbidden || !strings.Contains(out, "calendar_feeds_disabled") {
		t.Errorf("regenerate while disabled = %d %s", code, out)
	}
	if code, out := f.as("u-owner", "cal_viewer", f.h.UpdateFeed, http.MethodPatch, "/", `{"name":"y"}`, "id", id); code != http.StatusForbidden || !strings.Contains(out, "calendar_feeds_disabled") {
		t.Errorf("update while disabled = %d %s", code, out)
	}
	f.exec(`UPDATE settings SET calendar_feeds_enabled = true`)
	if code, _, _ := f.fetch(path); code != http.StatusOK {
		t.Errorf("re-enabling should restore the feed, got %d", code)
	}

	code, out = f.as("u-owner", "cal_viewer", f.h.RegenerateFeed, http.MethodPost, "/", ``, "id", id)
	if code != http.StatusOK {
		t.Fatalf("regenerate = %d %s", code, out)
	}
	var regen struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(out), &regen); err != nil || regen.Path == path {
		t.Fatalf("regenerate path %q %v", regen.Path, err)
	}
	expect404("old secret after regenerate", path)
	if code, _, _ := f.fetch(regen.Path); code != http.StatusOK {
		t.Errorf("new secret = %d", code)
	}

	if code, _ := f.as("u-other", "cal_viewer", f.h.DeleteFeed, http.MethodDelete, "/", ``, "id", id); code != http.StatusNotFound {
		t.Errorf("another user deleted the feed: %d", code)
	}
	if code, out := f.as("u-admin", "cal_admin", f.h.ListAllFeeds, http.MethodGet, "/", ``); code != http.StatusOK || !strings.Contains(out, `"username":"u-owner"`) {
		t.Errorf("admin list = %d %s", code, out)
	}
	if code, _ := f.as("u-admin", "cal_admin", f.h.DeleteFeed, http.MethodDelete, "/", ``, "id", id); code != http.StatusNoContent {
		t.Errorf("admin delete = %d", code)
	}
	expect404("deleted feed", regen.Path)

	var audits int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM audit_logs WHERE event LIKE 'calendar_feed_%'`).Scan(&audits); err != nil || audits != 3 {
		t.Errorf("audit rows = %d, %v; want created, regenerated, deleted", audits, err)
	}
}

func TestCalendarEventsEndpoint(t *testing.T) {
	f := newCalendarFixture(t)
	from := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	code, out := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, "")
	if code != http.StatusOK {
		t.Fatalf("events = %d %s", code, out)
	}
	var res struct {
		Events []struct {
			Kind string `json:"kind"`
			Refs struct {
				HostNames []string `json:"host_names"`
			} `json:"refs"`
		} `json:"events"`
		KindsAvailable []string `json:"kinds_available"`
		Truncated      bool     `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, e := range res.Events {
		kinds[e.Kind] = true
		if e.Kind == "patch_run" && (len(e.Refs.HostNames) != 1 || e.Refs.HostNames[0] != calendarNastyHost) {
			t.Errorf("JSON should carry full host names: %+v", e.Refs)
		}
	}
	if !kinds["patch_run"] || !kinds["reboot"] || kinds["server_job"] || kinds["scheduled_report"] {
		t.Errorf("kinds returned = %v from %s", kinds, out)
	}
	if strings.Join(res.KindsAvailable, ",") != "policy_window,patch_run,approval_deadline,reboot,rollout_ring" {
		t.Errorf("kinds_available = %v", res.KindsAvailable)
	}

	all := "&kinds=policy_window,patch_run,approval_deadline,reboot,rollout_ring,scheduled_report,server_job,alert"
	if code, out := f.as("u-admin", "cal_admin", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to+all+"&status=done&host_group_id=g&policy_id=p", ""); code != http.StatusOK {
		t.Errorf("filtered events = %d %s", code, out)
	}
	wide := time.Now().UTC().Add(101 * 24 * time.Hour).Format(time.RFC3339)
	if code, out := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+wide, ""); code != http.StatusBadRequest || !strings.Contains(out, "range_too_large") {
		t.Errorf("wide range = %d %s", code, out)
	}
	if code, _ := f.as("u-none", "cal_none", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, ""); code != http.StatusForbidden {
		t.Errorf("no permission = %d", code)
	}
}

func TestCalendarSourcesAllKindsExecute(t *testing.T) {
	f := newCalendarFixture(t)
	f.exec(`INSERT INTO alerts (id, type, severity, title, message, updated_at) VALUES ('al-cal', 'host_down', 'critical', 'Host ` + calendarNastyHost + ` down', 'm', NOW())`)
	f.exec(`INSERT INTO scheduled_reports (id, name, cron_expr, next_run_at) VALUES ('rep-cal', 'Weekly', '0 8 * * *', NOW() + interval '1 day')`)
	f.exec(`UPDATE settings SET alerts_enabled = true`)
	f.exec(`INSERT INTO role_permissions (id, role, can_view_hosts, can_view_reports, can_view_dashboard, can_manage_notifications, can_view_calendar, can_subscribe_calendar, updated_at) VALUES ('r-all', 'cal_all', true, true, true, true, true, true, NOW())`)
	from := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(72 * time.Hour).Format(time.RFC3339)
	code, out := f.as("u-owner", "cal_all", f.h.Events, http.MethodGet,
		"/calendar/events?from="+from+"&to="+to+"&kinds=policy_window,patch_run,approval_deadline,reboot,rollout_ring,scheduled_report,server_job,alert", "")
	if code != http.StatusOK {
		t.Fatalf("all kinds = %d %s", code, out)
	}
	for _, k := range []string{`"kind":"alert"`, `"kind":"scheduled_report"`, `"kind":"server_job"`, `"kind":"patch_run"`} {
		if !strings.Contains(out, k) {
			t.Errorf("missing %s in %s", k, out)
		}
	}
}

func TestPublicSettingsCarryCalendarFeedSettings(t *testing.T) {
	f := newCalendarFixture(t)
	sh := NewSettingsHandler(store.NewSettingsStore(&hostctx.DBResolver{Default: f.d}), nil, nil, nil, "")
	f.exec(`UPDATE settings SET calendar_feeds_enabled = false, calendar_feed_max_detail = 'full'`)
	code, out := f.as("u-other", "cal_viewer", sh.GetPublic, http.MethodGet, "/", "")
	if code != http.StatusOK || !strings.Contains(out, `"calendar_feeds_enabled":false`) || !strings.Contains(out, `"calendar_feed_max_detail":"full"`) {
		t.Errorf("public settings = %d %s", code, out)
	}
}

func TestCalendarFeedCapHoldsUnderParallelCreates(t *testing.T) {
	f := newCalendarFixture(t)
	const workers = 60
	var wg sync.WaitGroup
	codes := make(chan int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, _ := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"race"}`)
			codes <- code
		}()
	}
	wg.Wait()
	close(codes)
	byCode := map[int]int{}
	for c := range codes {
		byCode[c]++
	}
	var n int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = 'u-owner'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != maxCalendarFeedsPerUser || byCode[http.StatusCreated] != maxCalendarFeedsPerUser || byCode[http.StatusConflict] != workers-maxCalendarFeedsPerUser {
		t.Errorf("rows = %d, codes = %v; want exactly %d created", n, byCode, maxCalendarFeedsPerUser)
	}
}

func TestCalendarEventsHideHostRefsWithoutViewHosts(t *testing.T) {
	f := newCalendarFixture(t)
	if err := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d}).UpsertRole(context.Background(),
		&models.RolePermission{ID: "r-dash", Role: "cal_dash", CanViewDashboard: true, CanViewCalendar: true}); err != nil {
		t.Fatal(err)
	}
	from := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	code, out := f.as("u-owner", "cal_dash", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to+"&kinds=server_job", "")
	if code != http.StatusOK || !strings.Contains(out, `"kind":"server_job"`) || !strings.Contains(out, `"host_count":1`) {
		t.Fatalf("events = %d %s", code, out)
	}
	if strings.Contains(out, "host_ids") || strings.Contains(out, "host_names") || strings.Contains(out, "h-cal") || strings.Contains(out, "edge") {
		t.Errorf("dashboard-only viewer received host refs: %s", out)
	}
}

type absentModules struct{}

func (absentModules) Has(context.Context, string) license.ModuleState { return license.ModuleAbsent }

func TestCalendarEventsAndFeedRefusedWithoutCoreModule(t *testing.T) {
	f := newCalendarFixture(t)
	_, path := f.create(`{"name":"Ops"}`)
	f.h.modules = absentModules{}
	from := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	code, out := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, "")
	if code != http.StatusPaymentRequired || !strings.Contains(out, `"code":"module_not_available"`) || strings.Contains(out, "events") {
		t.Errorf("events without core = %d %s", code, out)
	}
	if code, _, _ := f.fetch(path); code != http.StatusNotFound {
		t.Errorf("feed without core = %d, want the uniform 404", code)
	}
}

func (f *calendarFixture) fetchIfNoneMatch(path, etag string) (int, string, http.Header) {
	f.t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "cal.example.test"
	req.Header.Set("If-None-Match", etag)
	f.router.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String(), rec.Header()
}

func TestCalendarFeedNotModifiedUntilSomethingChanges(t *testing.T) {
	f := newCalendarFixture(t)
	_, path := f.create(`{"name":"Ops","filter":{"kinds":["patch_run","reboot","policy_window"]}}`)
	code, body, hdr := f.fetch(path)
	etag := hdr.Get("ETag")
	if code != http.StatusOK || !strings.HasPrefix(etag, `W/"`) || !strings.Contains(body, "BEGIN:VEVENT") {
		t.Fatalf("first fetch = %d etag %q", code, etag)
	}
	code, body, hdr = f.fetchIfNoneMatch(path, etag)
	if code != http.StatusNotModified || body != "" || hdr.Get("ETag") != etag || hdr.Get("Content-Type") != "" {
		t.Fatalf("unchanged feed = %d %q %v", code, body, hdr)
	}
	if code, _, _ := f.fetchIfNoneMatch(path, `W/"other", `+strings.TrimPrefix(etag, "W/")); code != http.StatusNotModified {
		t.Errorf("a strong copy in a list = %d", code)
	}
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, updated_at, created_at, started_at, policy_name)
		VALUES ('run-new', 'h-cal', 'job2', 'patch_all', 'running', NOW(), NOW() - interval '10 minutes', NOW() - interval '10 minutes', 'Fresh')`)
	code, body, hdr = f.fetchIfNoneMatch(path, etag)
	if code != http.StatusOK || hdr.Get("ETag") == etag || !strings.Contains(body, "patch_run-run-new@") {
		t.Fatalf("after a new patch run = %d etag %q", code, hdr.Get("ETag"))
	}
}

type recordingEnqueuer struct {
	mu    sync.Mutex
	tasks []*asynq.Task
}

func (r *recordingEnqueuer) EnqueueContext(_ context.Context, task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tasks = append(r.tasks, task)
	return &asynq.TaskInfo{}, nil
}

func TestCalendarRebuildQueuedAfterWrites(t *testing.T) {
	q := &recordingEnqueuer{}
	n := NewCalendarRebuildNotifier(q, nil)
	write := func(method string, status int) {
		h := n.AfterWrite(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/", nil))
	}
	write(http.MethodGet, http.StatusOK)
	if len(q.tasks) != 0 {
		t.Fatalf("a GET queued a rebuild")
	}
	write(http.MethodDelete, http.StatusBadRequest)
	if len(q.tasks) != 0 {
		t.Fatalf("a failed write queued a rebuild")
	}
	write(http.MethodPut, http.StatusOK)
	if len(q.tasks) != 1 || q.tasks[0].Type() != queue.TypeCalendarRebuild {
		t.Fatalf("a write queued %d tasks", len(q.tasks))
	}
	var p queue.CalendarRebuildPayload
	if err := json.Unmarshal(q.tasks[0].Payload(), &p); err != nil || p.Full || p.Host != "" {
		t.Fatalf("payload %s %v", q.tasks[0].Payload(), err)
	}
	if NewCalendarRebuildNotifier(nil, nil).AfterWrite(http.NotFoundHandler()) == nil {
		t.Fatal("no queue must pass requests through")
	}
}

type slowEnqueuer struct{ delay time.Duration }

func (s slowEnqueuer) EnqueueContext(ctx context.Context, _ *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	select {
	case <-time.After(s.delay):
	case <-ctx.Done():
	}
	time.Sleep(s.delay)
	return &asynq.TaskInfo{}, nil
}

func TestCalendarRebuildNeverHoldsAWriteLong(t *testing.T) {
	n := NewCalendarRebuildNotifier(slowEnqueuer{delay: 3 * time.Second}, nil)
	h := n.AfterWrite(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	start := time.Now()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil))
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("a slow queue held the write for %v", elapsed)
	}
}

func TestCalendarBusyAnswersRetryLater(t *testing.T) {
	f := newCalendarFixture(t)
	_, path := f.create(`{"name":"Ops"}`)
	f.h.builder.WithGate(calendar.NewExpansionGate(0, 0))
	from := time.Now().UTC().Add(300 * 24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(301 * 24 * time.Hour).Format(time.RFC3339)
	rc := chi.NewRouteContext()
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), f.d), chi.RouteCtxKey, rc),
		middleware.UserRoleKey, "cal_viewer"), middleware.UserIDKey, "u-owner")
	rec := httptest.NewRecorder()
	f.h.Events(rec, httptest.NewRequest(http.MethodGet, "/calendar/events?from="+from+"&to="+to, nil).WithContext(ctx))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != calendarBusyRetryAfter || !strings.Contains(rec.Body.String(), "calendar_busy") {
		t.Fatalf("events while busy = %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	code, _, hdr := f.fetch(path)
	if code != http.StatusServiceUnavailable || hdr.Get("Retry-After") != feedBusyRetryAfter {
		t.Fatalf("feed while busy = %d %v", code, hdr)
	}
	f.h.builder.WithGate(calendar.NewExpansionGate(4, 2))
	if code, _, _ := f.fetch(path); code != http.StatusOK {
		t.Fatalf("feed with a free gate = %d", code)
	}
}

type stalledWriter struct {
	header    http.Header
	mu        sync.Mutex
	deadlines []time.Time
}

func (s *stalledWriter) Header() http.Header { return s.header }
func (s *stalledWriter) WriteHeader(int)     {}

func (s *stalledWriter) SetWriteDeadline(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deadlines = append(s.deadlines, t)
	return nil
}

func (s *stalledWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	d := s.deadlines[len(s.deadlines)-1]
	s.mu.Unlock()
	time.Sleep(time.Until(d))
	return 0, os.ErrDeadlineExceeded
}

func TestCalendarFeedCutsOffAStalledReader(t *testing.T) {
	f := newCalendarFixture(t)
	_, path := f.create(`{"name":"Ops","filter":{"kinds":["patch_run"]}}`)
	f.h.writeTimeout = 200 * time.Millisecond
	w := &stalledWriter{header: http.Header{}}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "cal.example.test"
	start := time.Now()
	f.router.ServeHTTP(w, req)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("a stalled reader held the feed for %v", elapsed)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(w.deadlines)
	if n < 2 || !w.deadlines[n-1].IsZero() {
		t.Fatalf("write deadlines %v: want them set and then cleared", w.deadlines)
	}
	for _, d := range w.deadlines[:n-1] {
		if d.IsZero() || d.After(start.Add(writeProgressTimeout+time.Second)) {
			t.Fatalf("write deadlines %v: each must be set and within the progress timeout", w.deadlines)
		}
	}
}

func TestCalendarDeadlineAnswersBusy(t *testing.T) {
	f := newCalendarFixture(t)
	f.h.builder.WithGate(calendar.NewExpansionGate(0, 0))
	from := time.Now().UTC().Add(300 * 24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(301 * 24 * time.Hour).Format(time.RFC3339)
	base, cancel := context.WithTimeout(hostctx.WithDB(context.Background(), f.d), 100*time.Millisecond)
	defer cancel()
	ctx := context.WithValue(context.WithValue(context.WithValue(base, chi.RouteCtxKey, chi.NewRouteContext()),
		middleware.UserRoleKey, "cal_viewer"), middleware.UserIDKey, "u-owner")
	rec := httptest.NewRecorder()
	f.h.Events(rec, httptest.NewRequest(http.MethodGet, "/calendar/events?from="+from+"&to="+to, nil).WithContext(ctx))
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "calendar_busy") {
		t.Fatalf("events past their deadline = %d %s", rec.Code, rec.Body.String())
	}
}

func TestCalendarPermissionsGateViewAndSubscribe(t *testing.T) {
	f := newCalendarFixture(t)
	perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
	_, path := f.create(`{"name":"Ops"}`)
	if code, _, _ := f.fetch(path); code != http.StatusOK {
		t.Fatalf("feed with both permissions = %d", code)
	}
	ctx := context.Background()
	set := func(view, subscribe bool) {
		t.Helper()
		if err := perms.UpsertRole(ctx, &models.RolePermission{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true,
			CanViewCalendar: view, CanSubscribeCalendar: subscribe}); err != nil {
			t.Fatal(err)
		}
	}
	set(true, false)
	if code, _, _ := f.fetch(path); code != http.StatusNotFound {
		t.Fatalf("feed after can_subscribe_calendar was revoked = %d, want 404", code)
	}
	if code, out := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"Other"}`); code != http.StatusForbidden {
		t.Fatalf("create without can_subscribe_calendar = %d %s", code, out)
	}
	from := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if code, out := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, ""); code != http.StatusOK {
		t.Fatalf("events with can_view_calendar = %d %s", code, out)
	}
	if code, _ := f.as("u-owner", "cal_viewer", f.h.ListFeeds, http.MethodGet, "/", ""); code != http.StatusOK {
		t.Fatalf("own feeds stay listable without can_subscribe_calendar = %d", code)
	}
	set(false, true)
	if code, _, _ := f.fetch(path); code != http.StatusNotFound {
		t.Fatalf("feed after can_view_calendar was revoked = %d, want 404", code)
	}
	if code, _ := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, ""); code != http.StatusForbidden {
		t.Fatalf("events without can_view_calendar = %d", code)
	}
	set(true, true)
	if code, _, _ := f.fetch(path); code != http.StatusNotFound {
		t.Fatalf("old feed URL after both permissions were restored = %d, want 404", code)
	}
}

func TestCalendarRevokingAccessDeletesFeeds(t *testing.T) {
	viewer := func(view, subscribe bool) *models.RolePermission {
		return &models.RolePermission{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true, CanViewCalendar: view, CanSubscribeCalendar: subscribe}
	}
	for _, c := range []struct {
		name            string
		revoke, restore func(f *calendarFixture, perms *store.PermissionsStore)
	}{
		{"role loses can_subscribe_calendar",
			func(f *calendarFixture, p *store.PermissionsStore) { mustUpsertRole(t, p, viewer(true, false)) },
			func(f *calendarFixture, p *store.PermissionsStore) { mustUpsertRole(t, p, viewer(true, true)) }},
		{"role loses can_view_calendar",
			func(f *calendarFixture, p *store.PermissionsStore) { mustUpsertRole(t, p, viewer(false, true)) },
			func(f *calendarFixture, p *store.PermissionsStore) { mustUpsertRole(t, p, viewer(true, true)) }},
		{"user deactivated",
			func(f *calendarFixture, _ *store.PermissionsStore) {
				f.exec(`UPDATE users SET is_active = false WHERE id = 'u-owner'`)
			},
			func(f *calendarFixture, _ *store.PermissionsStore) {
				f.exec(`UPDATE users SET is_active = true WHERE id = 'u-owner'`)
			}},
		{"user moved to a role without the calendar permissions",
			func(f *calendarFixture, _ *store.PermissionsStore) {
				f.exec(`UPDATE users SET role = 'cal_none' WHERE id = 'u-owner'`)
			},
			func(f *calendarFixture, _ *store.PermissionsStore) {
				f.exec(`UPDATE users SET role = 'cal_viewer' WHERE id = 'u-owner'`)
			}},
		{"role deleted",
			func(f *calendarFixture, _ *store.PermissionsStore) {
				f.exec(`DELETE FROM role_permissions WHERE role = 'cal_viewer'`)
			},
			func(f *calendarFixture, p *store.PermissionsStore) { mustUpsertRole(t, p, viewer(true, true)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCalendarFixture(t)
			perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
			_, path := f.create(`{"name":"Ops"}`)
			_, otherPath := f.create(`{"name":"Kept"}`)
			f.exec(`UPDATE calendar_feeds SET user_id = 'u-admin' WHERE name = 'Kept'`)
			c.revoke(f, perms)
			if n := f.count(`SELECT COUNT(*) FROM calendar_feeds WHERE user_id = 'u-owner'`); n != 0 {
				t.Fatalf("feeds left after revocation = %d", n)
			}
			c.restore(f, perms)
			if code, _, _ := f.fetch(path); code != http.StatusNotFound {
				t.Fatalf("old feed URL after access was restored = %d, want 404", code)
			}
			if code, _, _ := f.fetch(otherPath); code != http.StatusOK {
				t.Fatalf("another user's feed = %d, want 200", code)
			}
		})
	}
	t.Run("role update that keeps both permissions keeps feeds", func(t *testing.T) {
		f := newCalendarFixture(t)
		perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
		_, path := f.create(`{"name":"Ops"}`)
		keep := viewer(true, true)
		keep.CanViewReports = true
		mustUpsertRole(t, perms, keep)
		f.exec(`UPDATE users SET role = 'cal_admin' WHERE id = 'u-owner'`)
		if code, _, _ := f.fetch(path); code != http.StatusOK {
			t.Fatalf("feed after a harmless change = %d, want 200", code)
		}
	})
}

func mustUpsertRole(t *testing.T, p *store.PermissionsStore, rp *models.RolePermission) {
	t.Helper()
	if err := p.UpsertRole(context.Background(), rp); err != nil {
		t.Fatal(err)
	}
}

func (f *calendarFixture) count(sql string) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(context.Background(), sql).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func TestCalendarAdminFeedDeleteNeedsCoveringRole(t *testing.T) {
	f := newCalendarFixture(t)
	perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
	mustUpsertRole(t, perms, &models.RolePermission{ID: "r-cal-top", Role: "cal_top", CanViewHosts: true, CanManageUsers: true,
		CanManageSettings: true, CanViewCalendar: true, CanSubscribeCalendar: true})
	id, _ := f.create(`{"name":"Ops"}`)
	f.exec(`UPDATE users SET role = 'cal_top' WHERE id = 'u-owner'`)
	if code, out := f.as("u-admin", "cal_admin", f.h.DeleteFeed, http.MethodDelete, "/", "", "id", id); code != http.StatusNotFound {
		t.Fatalf("delete of a higher role's feed = %d %s, want 404 like a missing feed", code, out)
	}
	if code, _ := f.as("u-admin", "cal_admin", f.h.DeleteFeed, http.MethodDelete, "/", "", "id", "no-such-feed"); code != http.StatusNotFound {
		t.Fatalf("delete of a missing feed = %d", code)
	}
	if code, _ := f.as("u-admin", "cal_admin", f.h.UserFeedCount, http.MethodGet, "/", "", "userId", "u-owner"); code != http.StatusForbidden {
		t.Fatalf("feed count of a higher role's user = %d, want 403", code)
	}
	if code, _ := f.as("u-admin", "cal_admin", f.h.UserFeedCount, http.MethodGet, "/", "", "userId", "no-such-user"); code != http.StatusNotFound {
		t.Fatalf("feed count of a missing user = %d, want 404", code)
	}
	if n := f.count(`SELECT COUNT(*) FROM calendar_feeds`); n != 1 {
		t.Fatalf("feeds after refused delete = %d", n)
	}
	f.exec(`UPDATE users SET role = 'cal_viewer' WHERE id = 'u-owner'`)
	mustUpsertRole(t, perms, &models.RolePermission{ID: "r-cal-mgr", Role: "cal_mgr", CanViewHosts: true, CanManageUsers: true})
	f.exec(`UPDATE users SET role = 'cal_mgr' WHERE id = 'u-admin'`)
	if code, out := f.as("u-admin", "cal_mgr", f.h.DeleteFeed, http.MethodDelete, "/", "", "id", id); code != http.StatusNoContent {
		t.Fatalf("a user manager without the calendar permissions deleting a covered user's feed = %d %s, want 204", code, out)
	}
}

func TestAdminWithoutARoleRowIsNotOfferedTheCalendar(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	if _, err := d.Exec(context.Background(), `DELETE FROM role_permissions WHERE role IN ('admin', 'superadmin')`); err != nil {
		t.Fatal(err)
	}
	h := NewPermissionsHandler(store.NewPermissionsStore(&hostctx.DBResolver{Default: d}))
	for _, role := range []string{"admin", "superadmin"} {
		rec := httptest.NewRecorder()
		ctx := context.WithValue(hostctx.WithDB(context.Background(), d), middleware.UserRoleKey, role)
		h.UserPermissions(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, `"can_view_calendar":false`) || !strings.Contains(body, `"can_subscribe_calendar":false`) {
			t.Errorf("%s: %d %s", role, rec.Code, body)
		}
	}
}

func TestCalendarWriteSlotsAreCappedPerProcessContextAndKey(t *testing.T) {
	s := newWriteSlots(6, 2, 3, 2)
	a1, ok1 := s.tryAcquire("a", "feed:1")
	_, ok2 := s.tryAcquire("a", "feed:1")
	if _, ok := s.tryAcquire("a", "feed:1"); !ok1 || !ok2 || ok {
		t.Fatalf("one feed may hold at most perKey slots")
	}
	if _, ok := s.tryAcquire("a", "feed:2"); !ok {
		t.Fatalf("another feed of the same context still gets a slot")
	}
	if _, ok := s.tryAcquire("a", "feed:3"); ok {
		t.Fatalf("one context may hold at most perCtx slots")
	}
	if _, ok := s.tryAcquire("b", "feed:4"); !ok {
		t.Fatalf("b fits below the reserve")
	}
	if _, ok := s.tryAcquire("b", "feed:5"); !ok {
		t.Fatalf("a context holding fewer than 2 slots may use the reserve")
	}
	if _, ok := s.tryAcquire("b", "feed:9"); ok {
		t.Fatalf("b holds 2 slots and the free ones are reserved")
	}
	c1, ok := s.tryAcquire("c", "feed:6")
	if !ok {
		t.Fatalf("a context holding no slot is admitted from the reserve")
	}
	if _, ok := s.tryAcquire("d", "feed:7"); ok {
		t.Fatalf("the process total is a hard cap")
	}
	a1()
	a1()
	c1()
	if s.inUse != 4 || s.held["a"] != 2 || s.keys["a|feed:1"] != 1 || s.held["c"] != 0 {
		t.Fatalf("a release counts once: inUse=%d held=%v keys=%v", s.inUse, s.held, s.keys)
	}
}

func TestCalendarWriteSlotsAnswerBusyWhenFull(t *testing.T) {
	f := newCalendarFixture(t)
	_, path := f.create(`{"name":"Ops"}`)
	f.h.writes = newWriteSlots(0, 0, 0, 0)
	if code, _, h := f.fetch(path); code != http.StatusServiceUnavailable || h.Get("Retry-After") == "" || h.Get("ETag") != "" {
		t.Fatalf("feed with no write slot = %d %v", code, h)
	}
	from := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	to := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	if code, out := f.as("u-owner", "cal_viewer", f.h.Events, http.MethodGet, "/calendar/events?from="+from+"&to="+to, ""); code != http.StatusTooManyRequests || !strings.Contains(out, "calendar_busy") {
		t.Fatalf("events with no write slot = %d %s", code, out)
	}
}

func TestCalendarWriteDeadlineFitsMaxEvents(t *testing.T) {
	want := calendarWriteTimeout + time.Duration(calendar.MaxEvents*approxEventBytes/writeBytesPerSecond)*time.Second
	if maxCalendarWriteTimeout != want || maxCalendarWriteTimeout > 130*time.Second {
		t.Fatalf("maxCalendarWriteTimeout = %s, want %s", maxCalendarWriteTimeout, want)
	}
}

func TestExpansionAdmissionIsAtomicAndFallsBackLocally(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	h := &CalendarHandler{}
	ctx := hostctx.WithRedis(context.Background(), rdb)
	if err := h.admitExpansion(ctx); err != nil {
		t.Fatal(err)
	}
	key := hostctx.TenantKey(ctx, "ratelimit:context:calendar-expansion")
	if ttl := mr.TTL(key); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("the counter must carry its TTL from the first hit: %s", ttl)
	}
	addr := mr.Addr()
	mr.Close()
	dead := goredis.NewClient(&goredis.Options{Addr: addr, MaxRetries: -1, DialerRetries: 1, DialTimeout: 50 * time.Millisecond})
	t.Cleanup(func() { _ = dead.Close() })
	down := hostctx.WithRedis(context.Background(), dead)
	localExpansions.mu.Lock()
	delete(localExpansions.m, key)
	localExpansions.mu.Unlock()
	var busy int
	for range expansionsPerContextMinute + 5 {
		if errors.Is(h.admitExpansion(down), calendar.ErrBusy) {
			busy++
		}
	}
	if busy != 5 {
		t.Fatalf("with Redis down the local counter must still limit: %d busy", busy)
	}
}

func TestExpansionAdmissionBoundsAHungRedisAndKeepsTheLocalCountOnRecovery(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	hung := goredis.NewClient(&goredis.Options{Addr: ln.Addr().String(), MaxRetries: -1})
	t.Cleanup(func() { _ = hung.Close() })
	h := &CalendarHandler{}
	ctx := hostctx.WithRedis(context.Background(), hung)
	localExpansions.mu.Lock()
	delete(localExpansions.m, hostctx.TenantKey(ctx, "ratelimit:context:calendar-expansion"))
	localExpansions.mu.Unlock()
	start := time.Now()
	if err := h.admitExpansion(ctx); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > expansionCountTimeout+250*time.Millisecond {
		t.Fatalf("a hung Redis held the request for %s", d)
	}
	mr := miniredis.RunT(t)
	rdb := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	up := hostctx.WithRedis(context.Background(), rdb)
	key := hostctx.TenantKey(up, "ratelimit:context:calendar-expansion")
	localExpansions.mu.Lock()
	localExpansions.m[key] = &windowCount{start: time.Now(), n: expansionsPerContextMinute}
	localExpansions.mu.Unlock()
	if err := h.admitExpansion(up); !errors.Is(err, calendar.ErrBusy) {
		t.Fatalf("after Redis recovers the higher local count must still apply: %v", err)
	}
	localExpansions.mu.Lock()
	delete(localExpansions.m, key)
	localExpansions.mu.Unlock()
}

func TestCalendarProgressDeadlineDropsAStalledReader(t *testing.T) {
	h := &CalendarHandler{writeTimeout: calendarWriteTimeout}
	body := bytes.Repeat([]byte("x"), 8<<20)
	done := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pw, finish := h.progressWriter(w, calendar.MaxEvents)
		defer finish()
		_, err := pw.Write(body)
		done <- err
	}))
	defer srv.Close()
	cn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cn.Close() }()
	_ = cn.(*net.TCPConn).SetReadBuffer(2048)
	_, _ = cn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"))
	start := time.Now()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("a reader that never reads must not receive 8 MB")
		}
		if d := time.Since(start); d > writeProgressTimeout+3*time.Second {
			t.Fatalf("stalled reader dropped after %s", d)
		}
	case <-time.After(writeProgressTimeout + 10*time.Second):
		t.Fatalf("stalled reader was not dropped")
	}
}

func TestCalendarFeedWritesRacingRevocationLeaveNoFeed(t *testing.T) {
	f := newCalendarFixture(t)
	ctx := context.Background()
	perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
	grant := &models.RolePermission{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true, CanViewCalendar: true, CanSubscribeCalendar: true}
	revoke := &models.RolePermission{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true, CanViewCalendar: true}
	sid := f.session("u-owner")
	if sid == "" {
		t.Fatal("no session for u-owner")
	}
	const writers = 4
	blocked := func(t *testing.T, want int) {
		t.Helper()
		deadline := time.Now().Add(30 * time.Second)
		for {
			n := f.count(`SELECT COUNT(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`)
			if n == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%d sessions wait on a lock, want %d", n, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	write := func(codes chan<- int) {
		for range writers {
			go func() {
				code, _ := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"Race"}`)
				codes <- code
			}()
		}
	}
	collect := func(t *testing.T, codes <-chan int) (created, refused int) {
		t.Helper()
		for range writers {
			switch code := <-codes; code {
			case http.StatusCreated:
				created++
			case http.StatusForbidden:
				refused++
			default:
				t.Fatalf("create during revocation = %d", code)
			}
		}
		return created, refused
	}

	t.Run("write holds its access lock first", func(t *testing.T) {
		mustUpsertRole(t, perms, grant)
		hold, err := f.d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(ctx) }()
		if _, err := hold.Exec(ctx, `SELECT id FROM user_sessions WHERE id = $1 FOR UPDATE`, sid); err != nil {
			t.Fatal(err)
		}
		codes := make(chan int, writers)
		write(codes)
		blocked(t, writers)
		revoked := make(chan error, 1)
		go func() { revoked <- perms.UpsertRole(ctx, revoke) }()
		blocked(t, writers+1)
		if err := hold.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		created, _ := collect(t, codes)
		if err := <-revoked; err != nil {
			t.Fatal(err)
		}
		if n := f.count(`SELECT COUNT(*) FROM calendar_feeds`); n != 0 || created == 0 {
			t.Fatalf("%d of %d feeds created ahead of the revocation survived it", n, created)
		}
	})

	t.Run("revocation holds the role first", func(t *testing.T) {
		mustUpsertRole(t, perms, grant)
		hold, err := f.d.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(ctx) }()
		if _, err := hold.Exec(ctx, `UPDATE role_permissions SET can_subscribe_calendar = false WHERE role = 'cal_viewer'`); err != nil {
			t.Fatal(err)
		}
		codes := make(chan int, writers)
		write(codes)
		blocked(t, writers)
		if err := hold.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		created, refused := collect(t, codes)
		if n := f.count(`SELECT COUNT(*) FROM calendar_feeds`); n != 0 || created != 0 || refused != writers {
			t.Fatalf("writes that passed the permission check before the revocation committed: %d created, %d refused, %d feeds left", created, refused, n)
		}
	})

	t.Run("unordered", func(t *testing.T) {
		for i := range 8 {
			mustUpsertRole(t, perms, grant)
			codes := make(chan int, writers)
			revoked := make(chan error, 1)
			write(codes)
			go func() {
				time.Sleep(time.Duration(i) * 2 * time.Millisecond)
				revoked <- perms.UpsertRole(ctx, revoke)
			}()
			collect(t, codes)
			if err := <-revoked; err != nil {
				t.Fatal(err)
			}
			if n := f.count(`SELECT COUNT(*) FROM calendar_feeds`); n != 0 {
				t.Fatalf("round %d: %d feeds survived the revocation", i, n)
			}
		}
	})
}

func TestCalendarRevocationIsAudited(t *testing.T) {
	type row struct {
		actor   *string
		target  string
		details string
	}
	read := func(f *calendarFixture) []row {
		rows, err := f.d.Raw(context.Background(), `SELECT user_id, target_user_id, details FROM audit_logs
			WHERE event = 'calendar_feed_deleted' ORDER BY created_at, id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.actor, &r.target, &r.details); err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	ctx := context.Background()
	admin := store.CallerExpect{ID: "u-admin", SessionID: "s-admin", Role: "cal_admin"}
	for _, c := range []struct {
		name, op, actor string
		revoke          func(f *calendarFixture, p *store.PermissionsStore, u *store.UsersStore)
	}{
		{"role editor clears a flag", "role_permissions_updated", "u-admin", func(f *calendarFixture, p *store.PermissionsStore, _ *store.UsersStore) {
			rp := &models.RolePermission{ID: "r-cal-viewer", Role: "cal_viewer", CanViewHosts: true, CanViewCalendar: true}
			if err := p.UpsertRoleChecked(ctx, admin, rp, func(store.RoleEditCheck) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}},
		{"admin deactivates the user", "user_deactivated", "u-admin", func(f *calendarFixture, _ *store.PermissionsStore, u *store.UsersStore) {
			off := false
			if _, _, err := u.ApplyAdminEdit(ctx, "u-owner", store.AdminEditExpect{Role: "cal_viewer", IsActive: true}, admin, store.AdminUserChanges{IsActive: &off}); err != nil {
				t.Fatal(err)
			}
		}},
		{"admin moves the user to a role without the calendar", "user_role_changed", "u-admin", func(f *calendarFixture, _ *store.PermissionsStore, u *store.UsersStore) {
			role := "cal_none"
			if _, _, err := u.ApplyAdminEdit(ctx, "u-owner", store.AdminEditExpect{Role: "cal_viewer", IsActive: true}, admin, store.AdminUserChanges{Role: &role}); err != nil {
				t.Fatal(err)
			}
		}},
		{"role deleted outside the API", "role_deleted", "", func(f *calendarFixture, _ *store.PermissionsStore, _ *store.UsersStore) {
			f.exec(`DELETE FROM role_permissions WHERE role = 'cal_viewer'`)
		}},
		{"role renamed outside the API", "role_renamed", "", func(f *calendarFixture, _ *store.PermissionsStore, _ *store.UsersStore) {
			f.exec(`UPDATE role_permissions SET role = 'cal_viewer2' WHERE role = 'cal_viewer'`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newCalendarFixture(t)
			res := &hostctx.DBResolver{Default: f.d}
			id, _ := f.create(`{"name":"Ops"}`)
			f.exec(`INSERT INTO user_sessions (id, user_id, refresh_token, expires_at) VALUES ('s-admin', 'u-admin', 's-admin', NOW() + interval '1 hour')`)
			c.revoke(f, store.NewPermissionsStore(res), store.NewUsersStore(res))
			rows := read(f)
			if len(rows) != 1 {
				t.Fatalf("audit rows = %d, want 1", len(rows))
			}
			r := rows[0]
			var details map[string]string
			if err := json.Unmarshal([]byte(r.details), &details); err != nil {
				t.Fatal(err)
			}
			got := ""
			if r.actor != nil {
				got = *r.actor
			}
			if r.target != "u-owner" || got != c.actor || details["feed_id"] != id || details["reason"] != "access_revoked" || details["op"] != c.op {
				t.Fatalf("audit row actor=%q target=%q details=%s", got, r.target, r.details)
			}
			t.Logf("%s: actor=%q target=%s details=%s", c.name, got, r.target, r.details)
		})
	}
}

func TestRoleUpdateIsAudited(t *testing.T) {
	f := newCalendarFixture(t)
	h := NewPermissionsHandler(store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})).WithAudit(store.NewAuditLogsStore(&hostctx.DBResolver{Default: f.d}))
	mustUpsertRole(t, store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d}), &models.RolePermission{ID: "r-cal-top", Role: "cal_top", CanViewHosts: true,
		CanManageSettings: true, CanViewCalendar: true, CanSubscribeCalendar: true})
	f.exec(`UPDATE users SET role = 'cal_top' WHERE id = 'u-admin'`)
	code, out := f.as("u-admin", "cal_top", h.UpdateRole, http.MethodPut, "/", `{"can_view_hosts":true,"can_view_calendar":true,"can_subscribe_calendar":false}`, "role", "cal_viewer")
	if code != http.StatusOK {
		t.Fatalf("update = %d %s", code, out)
	}
	var actor, details string
	if err := f.d.RawQueryRow(context.Background(), `SELECT user_id, details FROM audit_logs WHERE event = 'role_permissions_updated'`).Scan(&actor, &details); err != nil {
		t.Fatal(err)
	}
	if actor != "u-admin" || !strings.Contains(details, `"revoked":["can_subscribe_calendar"]`) || !strings.Contains(details, `"role":"cal_viewer"`) {
		t.Fatalf("role audit actor=%s details=%s", actor, details)
	}
	t.Logf("role_permissions_updated: actor=%s details=%s", actor, details)
}

func TestCalendarWriteSlotsAreCappedPerFeedOwner(t *testing.T) {
	f := newCalendarFixture(t)
	_, first := f.create(`{"name":"One"}`)
	_, second := f.create(`{"name":"Two"}`)
	code, out := f.as("u-other", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"Other"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s", code, out)
	}
	var res struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	f.h.writes = newWriteSlots(32, 4, 8, 2)
	for range 2 {
		if _, ok := f.h.writes.tryAcquire("", "user:u-owner"); !ok {
			t.Fatal("slot")
		}
	}
	for _, p := range []string{first, second} {
		if code, _, _ := f.fetch(p); code != http.StatusServiceUnavailable {
			t.Fatalf("another feed of an owner already holding 2 slots = %d, want 503", code)
		}
	}
	if code, _, _ := f.fetch(res.Path); code != http.StatusOK {
		t.Fatalf("another owner's feed = %d, want 200", code)
	}
	if code, out := f.as("u-admin", "cal_admin", f.h.UserFeedCount, http.MethodGet, "/", "", "userId", "u-owner"); code != http.StatusOK || out != "{\"feeds\":2}\n" {
		t.Fatalf("feed count = %d %q", code, out)
	}
}

func TestCalendarAdminFeedListHidesFeedsItCannotDelete(t *testing.T) {
	f := newCalendarFixture(t)
	perms := store.NewPermissionsStore(&hostctx.DBResolver{Default: f.d})
	mustUpsertRole(t, perms, &models.RolePermission{ID: "r-cal-top", Role: "cal_top", CanViewHosts: true, CanManageUsers: true,
		CanManageSettings: true, CanViewCalendar: true, CanSubscribeCalendar: true})
	hidden, _ := f.create(`{"name":"Top"}`)
	visible, _ := f.create(`{"name":"Ops"}`)
	f.exec(`INSERT INTO users (id, username, email, role, updated_at) VALUES ('u-top', 'u-top', 'u-top@example.test', 'cal_top', NOW())`)
	f.exec(`UPDATE calendar_feeds SET user_id = 'u-top' WHERE id = '` + hidden + `'`)
	list := func(role string) map[string]bool {
		t.Helper()
		code, out := f.as("u-admin", role, f.h.ListAllFeeds, http.MethodGet, "/", "")
		if code != http.StatusOK {
			t.Fatalf("list as %s = %d %s", role, code, out)
		}
		var res struct {
			Feeds []feedResponse `json:"feeds"`
		}
		if err := json.Unmarshal([]byte(out), &res); err != nil {
			t.Fatal(err)
		}
		ids := map[string]bool{}
		for _, fr := range res.Feeds {
			ids[fr.ID] = true
		}
		return ids
	}
	if got := list("cal_admin"); got[hidden] || !got[visible] || len(got) != 1 {
		t.Fatalf("cal_admin sees %v, want only %s", got, visible)
	}
	if code, _ := f.as("u-admin", "cal_admin", f.h.DeleteFeed, http.MethodDelete, "/", "", "id", hidden); code != http.StatusNotFound {
		t.Fatalf("delete of the hidden feed = %d, want 404", code)
	}
	if got := list("superadmin"); !got[hidden] || !got[visible] || len(got) != 2 {
		t.Fatalf("superadmin sees %v, want both", got)
	}
}

func TestCalendarFeedWritesRefuseARevokedSession(t *testing.T) {
	f := newCalendarFixture(t)
	id, _ := f.create(`{"name":"Ops"}`)
	f.exec(`UPDATE user_sessions SET is_revoked = true WHERE user_id = 'u-owner'`)
	if code, out := f.as("u-owner", "cal_viewer", f.h.CreateFeed, http.MethodPost, "/", `{"name":"Late"}`); code != http.StatusForbidden {
		t.Fatalf("create with revoked session = %d %s", code, out)
	}
	if code, out := f.as("u-owner", "cal_viewer", f.h.RegenerateFeed, http.MethodPost, "/", "", "id", id); code != http.StatusForbidden {
		t.Fatalf("regenerate with revoked session = %d %s", code, out)
	}
	if code, out := f.as("u-owner", "cal_viewer", f.h.UpdateFeed, http.MethodPatch, "/", `{"name":"Renamed"}`, "id", id); code != http.StatusForbidden {
		t.Fatalf("rename with revoked session = %d %s", code, out)
	}
	var n int
	if err := f.d.RawQueryRow(context.Background(), `SELECT COUNT(*) FROM calendar_feeds WHERE user_id = 'u-owner'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("feeds = %d %v", n, err)
	}
}
