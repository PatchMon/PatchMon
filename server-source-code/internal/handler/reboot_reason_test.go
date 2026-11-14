package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestParseRebootReason(t *testing.T) {
	if got, e := parseRebootReason(nil); got != nil || e != nil {
		t.Fatalf("nil: %v %v", got, e)
	}
	if got, e := parseRebootReason(new("  \t ")); got != nil || e != nil {
		t.Fatalf("blank: %v %v", got, e)
	}
	got, e := parseRebootReason(new(" Kernel\x00 update\u200b\r\n "))
	if e != nil || got == nil || *got != "Kernel update" {
		t.Fatalf("control and format characters must be stripped: %q %v", deref(got), e)
	}
	if got, e := parseRebootReason(new(strings.Repeat("é", 500))); e != nil || got == nil {
		t.Fatalf("500 characters is allowed: %v", e)
	}
	if _, e := parseRebootReason(new(strings.Repeat("a", 501))); e == nil || e.Status != http.StatusBadRequest {
		t.Fatalf("501 characters must be refused: %v", e)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

func TestPatchRunRebootReason(t *testing.T) {
	why := "Kernel 6.8.0-50 installed"
	host := &models.Host{RebootReason: &why}
	snap := []byte(`{"source":"policy","name":"Nightly","rollout_id":"r1","ring":1}`)
	if got := patchRunRebootReason(host, snap, store.RebootPolicyIfRequired, true); deref(got) != "policy Nightly: if_required" {
		t.Fatalf("policy run: %q", deref(got))
	}
	if got := patchRunRebootReason(host, nil, store.RebootPolicyIfRequired, true); deref(got) != why {
		t.Fatalf("manual run uses the host's reboot reason: %q", deref(got))
	}
	if got := patchRunRebootReason(host, []byte(`{"source":"patch_policy","name":"x"}`), store.RebootPolicyAlways, true); deref(got) != why {
		t.Fatalf("a legacy patch policy snapshot is not a host policy: %q", deref(got))
	}
	if got := patchRunRebootReason(&models.Host{}, nil, store.RebootPolicyIfRequired, true); got != nil {
		t.Fatalf("no reason known: %q", deref(got))
	}
	if got := patchRunRebootReason(host, nil, store.RebootPolicyAlways, false); deref(got) != "reboot_policy: always" {
		t.Fatalf("always with no restart needed does not borrow a stale host reason: %q", deref(got))
	}
	if got := patchRunRebootReason(host, []byte(`{"source":"policy","name":""}`), store.RebootPolicyAlways, false); deref(got) != "policy: always" {
		t.Fatalf("a policy with no name: %q", deref(got))
	}
	long := strings.Repeat("x", 900)
	if got := patchRunRebootReason(&models.Host{RebootReason: &long}, nil, store.RebootPolicyAlways, true); got == nil || len(*got) != store.MaxRebootReasonRunes {
		t.Fatalf("an agent-reported reason is capped: %d", len(deref(got)))
	}
}

type fakeRebootPresence map[string]agentregistry.ConnectionInfo

func (f fakeRebootPresence) GetBulk(ids []string) map[string]agentregistry.ConnectionInfo {
	out := make(map[string]agentregistry.ConnectionInfo, len(ids))
	for _, id := range ids {
		out[id] = f[id]
	}
	return out
}

func TestRebootAvailabilityAnnotate(t *testing.T) {
	allowed := []byte(`{"mode":"full","allow_reboot":true}`)
	forbidden := []byte(`{"mode":"security-only","allow_reboot":false}`)
	conn := map[string]agentregistry.ConnectionInfo{
		"on":    {Connected: true, Scope: "ctx-a"},
		"other": {Connected: true, Scope: "ctx-b"},
		"off":   {Connected: false, Scope: "ctx-a"},
	}
	base := rebootView{enabled: true, envEnabled: true, canReboot: true, scope: "ctx-a", conn: conn}
	cases := []struct {
		name   string
		view   rebootView
		apiID  string
		perms  []byte
		os     string
		reason string
		fix    string
	}{
		{"available", base, "on", allowed, "Ubuntu", "", ""},
		{"server off by setting", rebootView{envEnabled: true, canReboot: true, scope: "ctx-a", conn: conn}, "on", allowed, "Ubuntu", RebootUnavailableDisabled, "Settings > Environment"},
		{"server off by env", rebootView{canReboot: true, scope: "ctx-a", conn: conn}, "on", allowed, "Ubuntu", RebootUnavailableDisabled, "Contact the administrator"},
		{"no permission", rebootView{enabled: true, envEnabled: true, scope: "ctx-a", conn: conn}, "on", allowed, "Ubuntu", RebootUnavailableNoPermission, "Reboot hosts permission"},
		{"no permission comes before a server that is off", rebootView{scope: "ctx-a", conn: conn}, "on", allowed, "Ubuntu", RebootUnavailableNoPermission, "Reboot hosts permission"},
		{"policy forbids linux", base, "on", forbidden, "Ubuntu", RebootUnavailablePolicyForbids, "PATCHMON_ALLOW_REBOOT=1"},
		{"policy forbids windows", base, "on", forbidden, "Windows", RebootUnavailablePolicyForbids, `%ProgramData%\PatchMon\policy.yaml`},
		{"old agent", base, "on", nil, "Ubuntu", RebootUnavailableAgentUpdate, "Update the agent"},
		{"offline", base, "off", allowed, "Ubuntu", RebootUnavailableOffline, "back online"},
		{"connected in another context", base, "other", allowed, "Ubuntu", RebootUnavailableOffline, "back online"},
		{"unknown agent", base, "missing", allowed, "Ubuntu", RebootUnavailableOffline, "back online"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]interface{}{}
			v := tc.view
			v.annotate(m, tc.apiID, tc.perms, tc.os)
			if m["reboot_available"] != (tc.reason == "") {
				t.Fatalf("reboot_available %v: %v", m["reboot_available"], m)
			}
			if m["reboot_schedulable"] != (tc.reason == "" || tc.reason == RebootUnavailableOffline) {
				t.Fatalf("reboot_schedulable %v for %q: an offline host can still take a scheduled reboot", m["reboot_schedulable"], tc.reason)
			}
			if tc.reason == "" {
				if m["reboot_unavailable_reason"] != nil || m["reboot_unavailable_message"] != nil || m["reboot_unavailable_fix"] != nil {
					t.Fatalf("an available host carries no reason: %v", m)
				}
				return
			}
			if m["reboot_unavailable_reason"] != tc.reason {
				t.Fatalf("reason %v, want %s", m["reboot_unavailable_reason"], tc.reason)
			}
			if msg, _ := m["reboot_unavailable_message"].(string); msg == "" {
				t.Fatalf("no message: %v", m)
			}
			if fix, _ := m["reboot_unavailable_fix"].(string); !strings.Contains(fix, tc.fix) {
				t.Fatalf("fix %q lacks %q", fix, tc.fix)
			}
		})
	}
	m := map[string]interface{}{}
	base.annotate(m, "on", forbidden, "Ubuntu")
	if a, ok := m["host_allows_reboot"].(*bool); !ok || a == nil || *a {
		t.Fatalf("host_allows_reboot must read false from agent_permissions: %v", m["host_allows_reboot"])
	}
	m = map[string]interface{}{}
	base.annotate(m, "on", nil, "Ubuntu")
	if a, _ := m["host_allows_reboot"].(*bool); a != nil {
		t.Fatal("host_allows_reboot is null until the agent reports permissions")
	}
	(*rebootView)(nil).annotate(m, "on", allowed, "Ubuntu")
}

func TestAnnotateRebootItemsReadsListShapes(t *testing.T) {
	v := &rebootView{enabled: true, envEnabled: true, canReboot: true, conn: map[string]agentregistry.ConnectionInfo{"a": {Connected: true}}}
	items := []map[string]interface{}{
		{"api_id": "a", "os_type": "Ubuntu", "agent_permissions": models.JSON(`{"allow_reboot":true}`)},
		{"api_id": "a", "os_type": "Ubuntu", "agent_permissions": models.JSON(`{"allow_reboot":false}`)},
		{"api_id": "b", "os_type": "Ubuntu", "agent_permissions": models.JSON(`{"allow_reboot":true}`)},
	}
	annotateRebootItems(v, items)
	if items[0]["reboot_available"] != true || items[1]["reboot_unavailable_reason"] != RebootUnavailablePolicyForbids || items[2]["reboot_unavailable_reason"] != RebootUnavailableOffline {
		t.Fatalf("items %v", items)
	}
}

func TestRebootAvailabilityOnHostDetail(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	host := newAgentHost(t, d)
	h := NewDashboardHandler(store.NewDashboardStore(d), store.NewHostsStore(d), nil, nil, nil, store.NewAgentActivityStore(d), nil).
		WithRebootAvailability(NewRebootAvailability(store.NewPermissionsStore(d), func(context.Context) bool { return true },
			fakeRebootPresence{host: {Connected: true}}))
	get := func(role string) map[string]interface{} {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", host)
		c := context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, role)
		rec := httptest.NewRecorder()
		h.HostDetail(rec, httptest.NewRequest(http.MethodGet, "/dashboard/hosts/"+host, nil).WithContext(c))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body.String())
		}
		var m map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := get("superadmin"); m["reboot_available"] != true || m["host_allows_reboot"] != true {
		t.Fatalf("superadmin on a connected host: %v %v", m["reboot_available"], m["host_allows_reboot"])
	}
	if m := get("readonly"); m["reboot_available"] != false || m["reboot_unavailable_reason"] != RebootUnavailableNoPermission {
		t.Fatalf("readonly: %v %v", m["reboot_available"], m["reboot_unavailable_reason"])
	}
}

func TestRebootReasonsAndAgentActivity(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	reboots := store.NewHostRebootsStore(d)
	runs := store.NewPatchRunsStore(d)
	h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default())

	user := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES ($1, 'rebooter', 'rebooter@example.test', 'admin', NOW())`, user); err != nil {
		t.Fatal(err)
	}
	host := newAgentHost(t, d)
	post := func(body string) *httptest.ResponseRecorder {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", host)
		c := context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserIDKey, user)
		rec := httptest.NewRecorder()
		h.Reboot(rec, httptest.NewRequest(http.MethodPost, "/hosts/"+host+"/reboot", bytes.NewReader([]byte(body))).WithContext(c))
		return rec
	}
	if rec := post(`{"reason":"` + strings.Repeat("a", 501) + `"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("a 501-character reason: %d", rec.Code)
	}
	rec := post(`{"delay_seconds":120,"reason":"Kernel\u0007 update"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("manual reboot: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Reboot map[string]any `json:"reboot"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Reboot["reason"] != "Kernel update" {
		t.Fatalf("response reason: %s", rec.Body.String())
	}
	manualID, _ := resp.Reboot["id"].(string)
	if _, err := reboots.End(ctx, manualID, host, store.RebootStatusFailed, "boom"); err != nil {
		t.Fatal(err)
	}

	rollout := uuid.NewString()
	if _, err := runs.CreateRun(ctx, rollout, host, rollout, "patch_all", nil, nil, nil, false, nil, nil, nil,
		[]byte(`{"source":"policy","policy_id":"p1","name":"Weekly","rollout_id":"r1","ring":2}`), &store.CreateRunOpts{InitialStatus: "completed"}); err != nil {
		t.Fatal(err)
	}
	run, err := runs.GetByID(ctx, rollout)
	if err != nil || run == nil {
		t.Fatal(err)
	}
	h.AfterPatchRun(ctx, "", mustHost(t, d, host), rollout, store.RebootPolicyAlways, true, run.PolicySnapshot)
	rows, err := reboots.ListForHost(ctx, host, 5)
	if err != nil || len(rows) != 2 || rows[0].Status != store.RebootStatusQueued || deref(rows[0].Reason) != "policy Weekly: always" {
		t.Fatalf("ring reboot: %+v %v", rows, err)
	}

	listRec := httptest.NewRecorder()
	rc := chi.NewRouteContext()
	rc.URLParams.Add("hostId", host)
	h.List(listRec, httptest.NewRequest(http.MethodGet, "/hosts/"+host+"/reboots", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if !strings.Contains(listRec.Body.String(), `"reason":"policy Weekly: always"`) || !strings.Contains(listRec.Body.String(), `"reason":"Kernel update"`) {
		t.Fatalf("list reasons: %s", listRec.Body.String())
	}

	if _, err := d.Exec(ctx, `INSERT INTO update_history (id, host_id, packages_count, security_count, status, timestamp, report_type) VALUES ($1, $2, 0, 0, 'success', NOW(), 'ping')`, uuid.NewString(), host); err != nil {
		t.Fatal(err)
	}
	dash := NewDashboardHandler(store.NewDashboardStore(d), store.NewHostsStore(d), nil, nil, nil, store.NewAgentActivityStore(d), nil)
	activity := func(q string) (items []activityItem, total int) {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", host)
		rec := httptest.NewRecorder()
		dash.HostActivity(rec, httptest.NewRequest(http.MethodGet, "/dashboard/hosts/"+host+"/activity?"+q, nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", q, rec.Code, rec.Body.String())
		}
		var body struct {
			Items []activityItem `json:"items"`
			Total int            `json:"total"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Items, body.Total
	}
	all, total := activity("")
	if total != 3 || len(all) != 3 {
		t.Fatalf("all rows: %d %d", total, len(all))
	}
	items, total := activity("type=reboot")
	if total != 2 || len(items) != 2 {
		t.Fatalf("type=reboot: %d %+v", total, items)
	}
	byID := map[string]activityItem{}
	for _, it := range items {
		if it.Kind != "reboot" || it.Type != "reboot" || it.Reboot == nil {
			t.Fatalf("reboot row shape: %+v", it)
		}
		byID[it.ID] = it
	}
	man := byID[manualID]
	if man.Reboot.Source != store.RebootSourceManual || deref(man.Reboot.RequestedBy) != "rebooter" || man.Reboot.DelaySeconds != 120 ||
		deref(man.Reboot.Reason) != "Kernel update" || man.Status != store.RebootStatusFailed || deref(man.ErrorMessage) != "boom" || man.Reboot.Cancellable || man.CompletedAt == nil {
		t.Fatalf("manual reboot row: %+v %+v", man, man.Reboot)
	}
	ring := byID[rows[0].ID]
	if ring.Reboot.Source != "rollout" || deref(ring.Reboot.PatchRunID) != rollout || !ring.Reboot.Cancellable || ring.Reboot.RequestedBy != nil {
		t.Fatalf("ring reboot row: %+v %+v", ring, ring.Reboot)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET policy_snapshot = policy_snapshot - 'rollout_id' WHERE id = $1`, rollout); err != nil {
		t.Fatal(err)
	}
	if items, _ := activity("type=reboot&status=queued"); len(items) != 1 || items[0].Reboot.Source != "policy" {
		t.Fatalf("policy reboot row: %+v", items)
	}
	if _, total := activity("direction=in"); total != 1 {
		t.Fatalf("direction=in must leave reboots out: %d", total)
	}
	if _, total := activity("direction=out"); total != 2 {
		t.Fatalf("direction=out includes reboots: %d", total)
	}
	if items, total := activity("search=kernel"); total != 1 || len(items) != 1 || items[0].ID != manualID {
		t.Fatalf("search matches the reason: %d %+v", total, items)
	}
	if items, total := activity("type=reboot&limit=1&offset=1"); total != 2 || len(items) != 1 {
		t.Fatalf("paging keeps the total: %d %d", total, len(items))
	}
	if _, total := activity("type=ping"); total != 1 {
		t.Fatalf("a report type filter leaves reboots out: %d", total)
	}
}

func TestRebootAvailabilityOnGetHost(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	host := newAgentHost(t, d)
	hh := NewHostsHandler(store.NewHostsStore(d), store.NewHostGroupsStore(d), store.NewSettingsStore(d), nil, nil, nil, store.NewPendingConfigStore(d), d, nil).
		WithRebootAvailability(NewRebootAvailability(store.NewPermissionsStore(d), func(context.Context) bool { return true }, fakeRebootPresence{}))
	get := func(role string) map[string]interface{} {
		t.Helper()
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", host)
		rec := httptest.NewRecorder()
		hh.GetByID(rec, httptest.NewRequest(http.MethodGet, "/hosts/"+host, nil).WithContext(context.WithValue(context.WithValue(ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, role)))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", role, rec.Code, rec.Body.String())
		}
		var m map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := get("superadmin")
	if m["reboot_available"] != false || m["reboot_unavailable_reason"] != RebootUnavailableOffline || m["reboot_schedulable"] != true || m["host_allows_reboot"] != true {
		t.Fatalf("an offline host can still take a scheduled reboot: %v %v %v", m["reboot_available"], m["reboot_unavailable_reason"], m["reboot_schedulable"])
	}
	if m := get("readonly"); m["reboot_unavailable_reason"] != RebootUnavailableNoPermission || m["reboot_schedulable"] != false {
		t.Fatalf("readonly: %v %v", m["reboot_unavailable_reason"], m["reboot_schedulable"])
	}
}

func TestAPolicyYAMLRefusalNamesTheAvailabilityReason(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	h := NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default())
	host := newAgentHost(t, d)
	if _, err := d.Exec(ctx, `UPDATE hosts SET agent_permissions = '{"mode":"full","allow_reboot":false}' WHERE id = $1`, host); err != nil {
		t.Fatal(err)
	}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("hostId", host)
	rec := httptest.NewRecorder()
	h.Reboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"reboot_not_permitted"`) || !strings.Contains(rec.Body.String(), `"reboot_unavailable_reason":"policy_forbids"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	old := insertBulkTestHost(t, d, "apt")
	rc = chi.NewRouteContext()
	rc.URLParams.Add("hostId", old)
	rec = httptest.NewRecorder()
	h.Reboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if !strings.Contains(rec.Body.String(), `"reboot_unavailable_reason":"agent_update_required"`) {
		t.Fatalf("an old agent: %d %s", rec.Code, rec.Body.String())
	}
	off := h.WithRebootsEnabled(func(context.Context) bool { return false })
	rc = chi.NewRouteContext()
	rc.URLParams.Add("hostId", newAgentHost(t, d))
	rec = httptest.NewRecorder()
	off.Reboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if !strings.Contains(rec.Body.String(), `"reboot_unavailable_reason":"reboots_disabled"`) || !strings.Contains(rec.Body.String(), `Settings \u003e Environment`) {
		t.Fatalf("reboots turned off by the context's setting: %d %s", rec.Code, rec.Body.String())
	}
	t.Setenv("REBOOTS_ENABLED", "false")
	rc = chi.NewRouteContext()
	rc.URLParams.Add("hostId", newAgentHost(t, d))
	rec = httptest.NewRecorder()
	off.Reboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`)).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if !strings.Contains(rec.Body.String(), "Contact the administrator") {
		t.Fatalf("reboots turned off by the environment: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBulkRebootsCanBeScheduledAndCancelsAreRemembered(t *testing.T) {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	reboots := store.NewHostRebootsStore(d)
	agents := &fakeRebootAgents{connected: true}
	h := NewHostRebootsHandler(reboots, store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(agents)
	a, b := newAgentHost(t, d), newAgentHost(t, d)
	bulk := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(ctx))
		return rec.Code, rec.Body.String()
	}
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if code, body := bulk(`{"host_ids":["` + a + `"],"scheduled_at":"` + past + `"}`); code != http.StatusBadRequest || !strings.Contains(body, "scheduled_at_in_past") {
		t.Fatalf("a past time for a bulk reboot: %d %s", code, body)
	}
	at := time.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	if code, body := bulk(`{"host_ids":["` + a + `","` + b + `"],"scheduled_at":"` + at.Format(time.RFC3339) + `","stagger_seconds":60}`); code != http.StatusOK || strings.Count(body, "reboot_id") != 2 {
		t.Fatalf("a scheduled bulk reboot: %d %s", code, body)
	}
	rows, err := reboots.ListForHost(ctx, b, 1)
	if err != nil || len(rows) != 1 || !rows[0].ScheduledAt.Valid || !rows[0].ScheduledAt.Time.Equal(at.Add(time.Minute)) {
		t.Fatalf("each host gets its own staggered time: %+v %v", rows, err)
	}

	c := newAgentHost(t, d)
	row, err := reboots.Create(ctx, store.NewHostReboot{HostID: c, Source: store.RebootSourceManual})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reboots.MarkSent(ctx, row.ID, nil); err != nil {
		t.Fatal(err)
	}
	rc := chi.NewRouteContext()
	rc.URLParams.Add("rebootId", row.ID)
	rec := httptest.NewRecorder()
	h.Cancel(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("cancel a sent reboot: %d %s", rec.Code, rec.Body.String())
	}
	items, _, err := store.NewAgentActivityStore(d).List(ctx, store.ListAgentActivityParams{HostID: c, Types: []string{"reboot"}})
	if err != nil || len(items) != 1 || items[0].Reboot == nil || !items[0].Reboot.CancelRequested {
		t.Fatalf("Agent Activity remembers the cancel request: %+v %v", items, err)
	}
}

func TestRebootResponseShowsCancelRequestedOnlyWhileCancellable(t *testing.T) {
	at := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	for status, want := range map[string]bool{store.RebootStatusSent: true, store.RebootStatusRebooting: true, store.RebootStatusQueued: false, "completed": false, "cancelled": false} {
		if got := rebootToResponse(&db.HostReboot{Status: status, CancelRequestedAt: at})["cancel_requested"]; got != want {
			t.Errorf("%s: cancel_requested %v", status, got)
		}
	}
}

func TestBulkRebootSkipsCarryTheRefusalAndStaggerSetsDueAt(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	t.Cleanup(func() { _ = client.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	h := NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(&fakeRebootAgents{connected: true})
	a, b := newAgentHost(t, d), newAgentHost(t, d)
	if _, err := d.Exec(context.Background(), `UPDATE hosts SET agent_permissions = '{"mode":"full","allow_reboot":false}' WHERE id = $1`, b); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host_ids":["`+a+`","`+b+`"],"stagger_seconds":600}`)).WithContext(ctx))
	var resp struct {
		Created []map[string]string `json:"created"`
		Skipped []map[string]string `json:"skipped"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Created) != 1 || len(resp.Skipped) != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if s := resp.Skipped[0]; s["code"] != "reboot_not_permitted" || s["reboot_unavailable_reason"] != RebootUnavailablePolicyForbids || s["reboot_unavailable_fix"] == "" {
		t.Errorf("a skipped host carries the refusal: %v", s)
	}

	c0, c := newAgentHost(t, d), newAgentHost(t, d)
	rec = httptest.NewRecorder()
	h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host_ids":["`+c0+`","`+c+`"],"stagger_seconds":600}`)).WithContext(ctx))
	tasks, err := asynq.NewInspector(opt).ListScheduledTasks(queue.QueuePatching, asynq.PageSize(50))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ti := range tasks {
		var p queue.RebootHostPayload
		_ = json.Unmarshal(ti.Payload, &p)
		if p.HostID == c {
			found = true
			if due := time.Unix(p.DueAt, 0); time.Until(due) < 590*time.Second || time.Until(due) > 610*time.Second {
				t.Errorf("a staggered reboot is due at its own time: %v", due)
			}
		}
	}
	if !found {
		t.Errorf("the staggered reboot is scheduled: %d tasks", len(tasks))
	}
}

type failingTaskRemover struct{ *asynq.Inspector }

func (failingTaskRemover) DeleteTask(string, string) error { return errors.New("redis down") }

func TestCancellingAQueuedRebootRemovesItsTask(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	insp := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = insp.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	h := NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(&fakeRebootAgents{connected: true}).WithTaskInspector(insp)
	at := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	schedule := func() string {
		host := newAgentHost(t, d)
		rec := httptest.NewRecorder()
		h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host_ids":["`+host+`"],"scheduled_at":"`+at+`"}`)).WithContext(ctx))
		var resp struct {
			Created []map[string]string `json:"created"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Created) != 1 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		return resp.Created[0]["reboot_id"]
	}
	cancel := func(h *HostRebootsHandler, id string) int {
		rc := chi.NewRouteContext()
		rc.URLParams.Add("rebootId", id)
		rec := httptest.NewRecorder()
		h.Cancel(rec, httptest.NewRequest(http.MethodPost, "/", nil).WithContext(context.WithValue(ctx, chi.RouteCtxKey, rc)))
		return rec.Code
	}
	scheduled := func(id string) []string {
		tasks, err := insp.ListScheduledTasks(queue.QueuePatching, asynq.PageSize(100))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, ti := range tasks {
			if strings.HasPrefix(ti.ID, queue.RebootHostTaskID(id, 0, 0)) {
				out = append(out, ti.ID)
			}
		}
		return out
	}

	first := schedule()
	if got := scheduled(first); len(got) != 1 {
		t.Fatalf("the reboot is scheduled: %v", got)
	}
	if code := cancel(h, first); code != http.StatusOK || len(scheduled(first)) != 0 {
		t.Errorf("cancelling removes the scheduled task: %d %v", code, scheduled(first))
	}

	held := schedule()
	if err := insp.DeleteTask(queue.QueuePatching, queue.RebootHostTaskID(held, 0, 0)); err != nil {
		t.Fatal(err)
	}
	retry, _ := queue.NewRebootHostTask(queue.RebootHostPayload{RebootID: held, Wait: 2})
	if _, err := client.Enqueue(retry, asynq.ProcessIn(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if code := cancel(h, held); code != http.StatusOK {
		t.Fatalf("cancel: %d", code)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(scheduled(held)) != 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := scheduled(held); len(got) != 0 {
		t.Errorf("a held-back task is removed too, in the background: %v", got)
	}

	third := schedule()
	if code := cancel(NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default()).WithTaskInspector(failingTaskRemover{insp}), third); code != http.StatusOK {
		t.Errorf("a failed task delete never fails the cancel: %d", code)
	}
}

func TestReconnectRunsAQueuedRebootsOfflineRetryNow(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	insp := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = insp.Close() })
	ctx := hostctx.WithDB(context.Background(), d)
	t.Setenv("REBOOTS_ENABLED", "true")
	h := NewHostRebootsHandler(store.NewHostRebootsStore(d), store.NewHostsStore(d), client, nil, slog.Default()).WithAgents(&fakeRebootAgents{connected: true}).WithTaskInspector(insp)
	at := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	queued := func(p queue.RebootHostPayload, due bool) (string, string) {
		host := newAgentHost(t, d)
		rec := httptest.NewRecorder()
		h.BulkReboot(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"host_ids":["`+host+`"],"scheduled_at":"`+at+`"}`)).WithContext(ctx))
		var resp struct {
			Created []map[string]string `json:"created"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &resp) != nil || len(resp.Created) != 1 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		id := resp.Created[0]["reboot_id"]
		if due {
			if _, err := d.Exec(context.Background(), `UPDATE host_reboots SET scheduled_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
		}
		if p.Attempt > 0 || p.Wait > 0 {
			if err := insp.DeleteTask(queue.QueuePatching, queue.RebootHostTaskID(id, 0, 0)); err != nil {
				t.Fatal(err)
			}
			p.RebootID = id
			task, _ := queue.NewRebootHostTask(p)
			if _, err := client.Enqueue(task, asynq.ProcessIn(time.Hour)); err != nil {
				t.Fatal(err)
			}
		}
		var apiID string
		if err := d.RawQueryRow(context.Background(), `SELECT api_id FROM hosts WHERE id = $1`, host).Scan(&apiID); err != nil {
			t.Fatal(err)
		}
		return id, apiID
	}
	state := func(taskID string) asynq.TaskState {
		info, err := insp.GetTaskInfo(queue.QueuePatching, taskID)
		if err != nil {
			t.Fatalf("%s: %v", taskID, err)
		}
		return info.State
	}
	waitPending := func(taskID string) asynq.TaskState {
		deadline := time.Now().Add(5 * time.Second)
		for state(taskID) != asynq.TaskStatePending && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		return state(taskID)
	}

	offline, offlineAPI := queued(queue.RebootHostPayload{Attempt: 2}, true)
	h.DeliverOnReconnect(ctx, offlineAPI)
	if got := waitPending(queue.RebootHostTaskID(offline, 2, 0)); got != asynq.TaskStatePending {
		t.Errorf("an offline retry runs as soon as the agent reconnects: %v", got)
	}

	afterHold, afterHoldAPI := queued(queue.RebootHostPayload{Attempt: 2, Wait: 1}, true)
	h.DeliverOnReconnect(ctx, afterHoldAPI)
	if got := waitPending(queue.RebootHostTaskID(afterHold, 2, 1)); got != asynq.TaskStatePending {
		t.Errorf("an offline retry of a reboot held earlier runs too: %v", got)
	}

	held, heldAPI := queued(queue.RebootHostPayload{Attempt: 1, Wait: 1, Held: true}, true)
	notYet, notYetAPI := queued(queue.RebootHostPayload{Attempt: 1}, false)
	h.DeliverOnReconnect(ctx, heldAPI)
	h.DeliverOnReconnect(ctx, notYetAPI)
	time.Sleep(200 * time.Millisecond)
	if got := state(queue.RebootHostTaskID(held, 1, 1)); got != asynq.TaskStateScheduled {
		t.Errorf("a retry held by the disruption gate keeps its wait: %v", got)
	}
	if got := state(queue.RebootHostTaskID(notYet, 1, 0)); got != asynq.TaskStateScheduled {
		t.Errorf("a reboot that is not yet due is left alone: %v", got)
	}
}
