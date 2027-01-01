package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

type policiesFixture struct {
	t       *testing.T
	d       *database.DB
	h       *PoliciesHandler
	ctx     context.Context
	mu      sync.Mutex
	started [][]string
}

func newPoliciesFixture(t *testing.T) *policiesFixture {
	d := pgtest.OpenEmpty(t)
	ctx := context.WithValue(context.Background(), middleware.UserIDKey, "")
	f := &policiesFixture{t: t, d: d, ctx: hostctx.WithDB(context.WithValue(ctx, middleware.UserRoleKey, "superadmin"), d)}
	ps := store.NewPoliciesStore(d)
	f.h = NewPoliciesHandler(ps, policy.NewResolver(ps), store.NewAuditLogsStore(d)).WithPermissions(store.NewPermissionsStore(d))
	f.h.flips.SetQueue(&fakeScanQueue{f: f})
	return f
}

func (f *policiesFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
}

func (f *policiesFixture) host(id string) {
	f.t.Helper()
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key) VALUES ($1, $1 || '-name', 'linux', '1', NOW(), $1, $1)`, id)
}

func (f *policiesFixture) group(id string, hosts ...string) {
	f.t.Helper()
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ($1, $1 || '-name', NOW())`, id)
	for _, h := range hosts {
		f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ($1 || '-' || $2, $1, $2)`, h, id)
	}
}

func (f *policiesFixture) do(fn http.HandlerFunc, method, path, body string, params ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rc := chi.NewRouteContext()
	for i := 0; i+1 < len(params); i += 2 {
		rc.URLParams.Add(params[i], params[i+1])
	}
	req = req.WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	fn(rec, req)
	return rec
}

func (f *policiesFixture) create(body string) policyResponse {
	f.t.Helper()
	rec := f.do(f.h.Create, http.MethodPost, "/policies", body)
	if rec.Code != http.StatusCreated {
		f.t.Fatalf("create %s: %d %s", body, rec.Code, rec.Body.String())
	}
	var p policyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f *policiesFixture) assign(policyID, targetType, targetID string) *httptest.ResponseRecorder {
	return f.do(f.h.AddAssignment, http.MethodPost, "/", `{"target_type":"`+targetType+`","target_id":"`+targetID+`"}`, "policyId", policyID)
}

// fakeScanQueue stands in for the queue and the ee worker: it keeps the queued hosts whose scanning is on now.
type fakeScanQueue struct {
	f      *policiesFixture
	tasks  []queue.PolicyVulnScanPayload
	ctxErr error
}

func (q *fakeScanQueue) EnqueueContext(ctx context.Context, t *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	if t.Type() != queue.TypePolicyVulnScan {
		return nil, errors.New("unexpected task " + t.Type())
	}
	var p queue.PolicyVulnScanPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return nil, err
	}
	q.ctxErr = ctx.Err()
	q.tasks = append(q.tasks, p)
	on, err := q.f.h.resolver.VulnScanningEnabledFor(ctx, p.HostIDs)
	if err != nil {
		return nil, err
	}
	var now []string
	for _, id := range p.HostIDs {
		if on[id] {
			now = append(now, id)
		}
	}
	if len(now) > 0 {
		slices.Sort(now)
		q.f.mu.Lock()
		q.f.started = append(q.f.started, now)
		q.f.mu.Unlock()
	}
	return &asynq.TaskInfo{}, nil
}

func (f *policiesFixture) takeStarted() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.started
	f.started = nil
	return out
}

func (f *policiesFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return n
}

func (f *policiesFixture) text(sql string, args ...any) string {
	f.t.Helper()
	var s string
	if err := f.d.RawQueryRow(f.ctx, sql, args...).Scan(&s); err != nil {
		f.t.Fatalf("%s: %v", sql, err)
	}
	return s
}

func (f *policiesFixture) auditCount(event string) int {
	f.t.Helper()
	var n int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = $1`, event).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func TestPoliciesCRUDAndPriority(t *testing.T) {
	f := newPoliciesFixture(t)
	a := f.create(`{"name":"  Web  ","description":"web servers","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00"}}}`)
	b := f.create(`{"name":"DB"}`)
	c := f.create(`{"name":"Early","priority":5}`)
	d := f.create(`{"name":"Late"}`)
	if a.Name != "Web" || a.Priority != 10 || b.Priority != 20 || c.Priority != 5 || d.Priority != 30 {
		t.Fatalf("priorities a=%d b=%d c=%d d=%d name=%q", a.Priority, b.Priority, c.Priority, d.Priority, a.Name)
	}
	if string(b.Settings) != `{"version":1}` {
		t.Errorf("a policy created without settings stores %s", b.Settings)
	}
	if f.auditCount(auditEventPolicyCreated) != 4 {
		t.Errorf("create audits = %d", f.auditCount(auditEventPolicyCreated))
	}

	rec := f.do(f.h.List, http.MethodGet, "/policies", "")
	var list struct {
		Policies []policyResponse `json:"policies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range list.Policies {
		names = append(names, p.Name)
	}
	if strings.Join(names, ",") != "Early,Web,DB,Late,Default" {
		t.Errorf("list order %v", names)
	}

	rec = f.do(f.h.Update, http.MethodPut, "/", `{"name":"Web servers","priority":15,"settings":{"version":1,"reboot":{"reboot_policy":"if_required"}}}`, "policyId", a.ID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"reboot_policy":"if_required"`) || !strings.Contains(rec.Body.String(), `"priority":15`) {
		t.Fatalf("update: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", a.ID); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "recurring") {
		t.Errorf("update must replace settings: %s", rec.Body.String())
	}
	if rec := f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", b.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", b.ID); rec.Code != http.StatusNotFound {
		t.Errorf("deleted policy still readable: %d", rec.Code)
	}
	if rec := f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", b.ID); rec.Code != http.StatusNotFound {
		t.Errorf("second delete: %d", rec.Code)
	}
	if f.auditCount(auditEventPolicyUpdated) != 1 || f.auditCount(auditEventPolicyDeleted) != 1 {
		t.Errorf("update/delete audits = %d/%d", f.auditCount(auditEventPolicyUpdated), f.auditCount(auditEventPolicyDeleted))
	}
}

func TestPoliciesValidation(t *testing.T) {
	f := newPoliciesFixture(t)
	cases := []struct {
		body, field string
	}{
		{`{"settings":{"version":1}}`, "name"},
		{`{"name":"` + strings.Repeat("x", 101) + `"}`, "name"},
		{`{"name":"x","priority":-1}`, "priority"},
		{`{"name":"x","priority":1000001}`, "priority"},
		{`{"name":"x","settings":{"version":1,"schedule":{"trigger":"hourly"}}}`, "settings.schedule.trigger"},
		{`{"name":"x","settings":{"version":1,"integrations":{"docker_enabled":"yes"}}}`, "settings"},
		{`{"name":"x","settings":{"version":1,"agent":{}}}`, "settings"},
		{`{"name":"x","settings":null}`, "settings"},
		{`{"name":"x","settings":{"version":2}}`, "settings.version"},
	}
	for _, c := range cases {
		rec := f.do(f.h.Create, http.MethodPost, "/policies", c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", c.body, rec.Code)
			continue
		}
		var resp struct {
			Fields []policy.FieldError `json:"fields"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		found := false
		for _, fe := range resp.Fields {
			found = found || fe.Field == c.field
		}
		if !found {
			t.Errorf("%s: fields %+v do not name %q", c.body, resp.Fields, c.field)
		}
	}
	if rec := f.do(f.h.Create, http.MethodPost, "/policies", `{not json`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad JSON: %d", rec.Code)
	}
}

func TestDefaultPolicyIsProtected(t *testing.T) {
	f := newPoliciesFixture(t)
	p := f.create(`{"name":"P"}`)
	f.host("h1")
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"delete default":          f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", "policy-default"),
		"un-default":              f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","is_default":false,"settings":{"version":1}}`, "policyId", "policy-default"),
		"move default":            f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","priority":1,"settings":{"version":1}}`, "policyId", "policy-default"),
		"second default (create)": f.do(f.h.Create, http.MethodPost, "/", `{"name":"D2","is_default":true}`),
		"second default (update)": f.do(f.h.Update, http.MethodPut, "/", `{"name":"P","is_default":true,"settings":{"version":1}}`, "policyId", p.ID),
		"assign default":          f.assign("policy-default", "host", "h1"),
		"reorder default":         f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["policy-default","`+p.ID+`"]}`),
	} {
		if rec.Code != http.StatusConflict {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	for name, body := range map[string]string{
		"rename":          `{"name":"Everything else","description":"Applies to every host that no other policy covers.","settings":{"version":1}}`,
		"new description": `{"name":"Default","description":"Mine","settings":{"version":1}}`,
		"no description":  `{"name":"Default","settings":{"version":1}}`,
	} {
		if rec := f.do(f.h.Update, http.MethodPut, "/", body, "policyId", "policy-default"); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"default_policy_fixed_fields"`) {
			t.Errorf("%s of the default: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","priority":1000000,"settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`, "policyId", "policy-default")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"is_default":true`) || !strings.Contains(rec.Body.String(), `"vuln_scanning_enabled":false`) || !strings.Contains(rec.Body.String(), `"name":"Default"`) {
		t.Errorf("the default's unchanged name and description with new settings save: %d %s", rec.Code, rec.Body.String())
	}
}

func TestReorderPolicies(t *testing.T) {
	f := newPoliciesFixture(t)
	a, b, c := f.create(`{"name":"A"}`), f.create(`{"name":"B"}`), f.create(`{"name":"C"}`)
	if rec := f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+c.ID+`","`+a.ID+`"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("partial reorder: %d", rec.Code)
	}
	if rec := f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+c.ID+`","`+a.ID+`","`+a.ID+`"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate in reorder: %d", rec.Code)
	}
	if p, _ := store.NewPoliciesStore(f.d).GetPolicy(f.ctx, a.ID); p.Priority != 10 {
		t.Fatalf("a refused reorder changed priorities: %d", p.Priority)
	}
	rec := f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+c.ID+`","`+a.ID+`","`+b.ID+`"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("reorder: %d %s", rec.Code, rec.Body.String())
	}
	got := map[string]int32{}
	ps := store.NewPoliciesStore(f.d)
	for _, id := range []string{a.ID, b.ID, c.ID} {
		p, _ := ps.GetPolicy(f.ctx, id)
		got[p.Name] = p.Priority
	}
	if got["C"] != 10 || got["A"] != 20 || got["B"] != 30 {
		t.Errorf("priorities %v", got)
	}
	if f.auditCount(auditEventPoliciesReordered) != 1 {
		t.Error("reorder not audited")
	}
}

func TestPolicyAssignments(t *testing.T) {
	f := newPoliciesFixture(t)
	p := f.create(`{"name":"P"}`)
	f.host("h1")
	f.group("g1", "h1")
	if rec := f.assign(p.ID, "host", "nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown host: %d", rec.Code)
	}
	if rec := f.assign(p.ID, "group", "nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown group: %d", rec.Code)
	}
	if rec := f.assign("nope", "group", "g1"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown policy: %d", rec.Code)
	}
	if rec := f.assign(p.ID, "site", "g1"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad target type: %d", rec.Code)
	}
	first := f.assign(p.ID, "group", "g1")
	if first.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", first.Code, first.Body.String())
	}
	if again := f.assign(p.ID, "group", "g1"); again.Code != http.StatusOK {
		t.Errorf("repeat assign: %d", again.Code)
	}
	if rec := f.assign(p.ID, "host", "h1"); rec.Code != http.StatusCreated {
		t.Fatalf("assign host: %d", rec.Code)
	}
	rec := f.do(f.h.ListAssignments, http.MethodGet, "/", "", "policyId", p.ID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"target_name":"g1-name"`) || !strings.Contains(rec.Body.String(), `"target_name":"h1-name"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(first.Body.Bytes(), &created)
	if rec := f.do(f.h.RemoveAssignment, http.MethodDelete, "/", "", "policyId", p.ID, "assignmentId", created.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d", rec.Code)
	}
	if rec := f.do(f.h.RemoveAssignment, http.MethodDelete, "/", "", "policyId", p.ID, "assignmentId", created.ID); rec.Code != http.StatusNotFound {
		t.Errorf("remove twice: %d", rec.Code)
	}
	if f.auditCount(auditEventPolicyAssignmentAdded) != 2 || f.auditCount(auditEventPolicyAssignmentRemove) != 1 {
		t.Errorf("assignment audits %d/%d", f.auditCount(auditEventPolicyAssignmentAdded), f.auditCount(auditEventPolicyAssignmentRemove))
	}
}

func TestHostOverridesAndEffectivePolicy(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	params := []string{"hostId", "h1"}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"reboot":{"reboot_policy":"sometimes"}}}`, params...); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "settings.reboot.reboot_policy") {
		t.Errorf("invalid override: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{}`, params...); rec.Code != http.StatusBadRequest {
		t.Errorf("missing settings: %d", rec.Code)
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1}}`, "hostId", "nope"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown host: %d", rec.Code)
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"reboot":{"reboot_policy":"always"}}}`, params...); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.GetOverride, http.MethodGet, "/", "", params...); !strings.Contains(rec.Body.String(), `"reboot_policy":"always"`) {
		t.Errorf("get: %s", rec.Body.String())
	}
	rec := f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", params...)
	var e policy.Effective
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("effective: %d %s", rec.Code, rec.Body.String())
	}
	if e.Reboot.RebootPolicy != "always" || e.Sources["reboot.reboot_policy"].Kind != policy.SourceHost || e.Sources["schedule.trigger"].Kind != policy.SourceDefault {
		t.Errorf("effective %+v", e)
	}
	if rec := f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", "hostId", "nope"); rec.Code != http.StatusNotFound {
		t.Errorf("effective of unknown host: %d", rec.Code)
	}
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", params...); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", params...); rec.Code != http.StatusNotFound {
		t.Errorf("delete twice: %d", rec.Code)
	}
	if f.auditCount(auditEventHostOverrideSet) != 1 || f.auditCount(auditEventHostOverrideCleared) != 1 {
		t.Error("override changes not audited")
	}
}

func TestUpgradeNotesRoutes(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.exec(`INSERT INTO policy_upgrade_notes (id, host_id, policy_name, kind) VALUES ('n1', 'h1', 'Nightly', 'multi_group')`)
	if rec := f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", ""); !strings.Contains(rec.Body.String(), `"id":"n1"`) {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", `{"ids":[]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("empty ack: %d", rec.Code)
	}
	if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", `{"ids":["n1"]}`); !strings.Contains(rec.Body.String(), `"acknowledged":1`) {
		t.Fatalf("ack: %s", rec.Body.String())
	}
	if rec := f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", ""); strings.Contains(rec.Body.String(), "n1") {
		t.Errorf("acknowledged note still listed: %s", rec.Body.String())
	}

	f.host("h2")
	f.host("h3")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings, legacy_copy) VALUES
		('h2', '{"version": 1, "integrations": {"docker_enabled": true}}', true),
		('h3', '{"version": 1, "integrations": {"docker_enabled": true}}', true)`)
	f.exec(`INSERT INTO policy_upgrade_notes (id, host_id, policy_name, kind) VALUES
		('n2', 'h2', '', 'legacy_integrations'), ('n3', 'h3', '', 'legacy_integrations'), ('n4', 'h3', 'Nightly', 'multi_group')`)
	for _, body := range []string{`{"kind":"other"}`, `{"kind":"legacy_integrations","ids":["n2"]}`} {
		if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", body, rec.Code)
		}
	}
	if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", `{"kind":"legacy_integrations"}`); !strings.Contains(rec.Body.String(), `"acknowledged":2`) {
		t.Fatalf("ack by kind: %s", rec.Body.String())
	}
	if rec := f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", ""); !strings.Contains(rec.Body.String(), `"id":"n4"`) || strings.Contains(rec.Body.String(), "legacy_integrations") {
		t.Errorf("ack by kind leaves the other kind: %s", rec.Body.String())
	}
	f.exec(`INSERT INTO policy_upgrade_notes (id, host_id, policy_name, kind) VALUES ('n5', 'h2', 'Nightly', 'patch_exclusion')`)
	if rec := f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", ""); !strings.Contains(rec.Body.String(), `"patch_exclusion":1`) {
		t.Errorf("excluded hosts are counted: %s", rec.Body.String())
	}
	if rec := f.do(f.h.AcknowledgeUpgradeNotes, http.MethodPost, "/", `{"kind":"patch_exclusion"}`); !strings.Contains(rec.Body.String(), `"acknowledged":1`) {
		t.Errorf("ack excluded hosts: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key)
		SELECT 'm' || n, 'many-' || n, 'linux', '1', NOW(), 'm' || n, 'm' || n FROM generate_series(1, 60) n`)
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings, legacy_copy)
		SELECT 'm' || n, '{"version": 1, "integrations": {"docker_enabled": true}}', true FROM generate_series(1, 60) n`)
	f.exec(`INSERT INTO policy_upgrade_notes (id, host_id, policy_name, kind)
		SELECT 'nm' || n, 'm' || n, '', 'legacy_integrations' FROM generate_series(1, 60) n`)
	rec := f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", "")
	var page struct {
		Notes []struct {
			Kind string `json:"kind"`
		} `json:"notes"`
		Counts map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	perKind := map[string]int{}
	for _, n := range page.Notes {
		perKind[n.Kind]++
	}
	if perKind["legacy_integrations"] != 50 || perKind["multi_group"] != 1 || page.Counts["legacy_integrations"] != 60 || page.Counts["multi_group"] != 1 {
		t.Errorf("at most 50 notes per kind, with full counts: %v %v", perKind, page.Counts)
	}
}

func TestDeletingHostsAndGroupsForgetsTheirPolicyTargets(t *testing.T) {
	f := newPoliciesFixture(t)
	p := f.create(`{"name":"P"}`)
	for _, h := range []string{"h1", "h2", "h3"} {
		f.host(h)
	}
	f.group("g1", "h1")
	for _, a := range [][2]string{{"host", "h1"}, {"host", "h2"}, {"host", "h3"}, {"group", "g1"}} {
		if rec := f.assign(p.ID, a[0], a[1]); rec.Code != http.StatusCreated {
			t.Fatalf("assign %v: %d", a, rec.Code)
		}
	}
	f.exec(`INSERT INTO coordination_rules (id, name, kind, limit_count) VALUES ('r1', 'One at a time', 'max_concurrent', 1)`)
	f.exec(`INSERT INTO coordination_rule_targets (rule_id, target_type, target_id) VALUES ('r1', 'host', 'h1'), ('r1', 'group', 'g1'), ('r1', 'host', 'h3')`)
	f.exec(`INSERT INTO policy_upgrade_notes (host_id, policy_name, kind) VALUES ('h1', 'P', 'multi_group')`)

	count := func(sql string) int {
		var n int
		if err := f.d.RawQueryRow(f.ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	hosts := store.NewHostsStore(f.d)
	if err := hosts.Delete(f.ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM policy_assignments WHERE target_id = 'h1'`) + count(`SELECT count(*) FROM coordination_rule_targets WHERE target_id = 'h1'`) + count(`SELECT count(*) FROM policy_upgrade_notes WHERE host_id = 'h1'`); n != 0 {
		t.Errorf("rows left for a deleted host: %d", n)
	}
	if _, err := hosts.DeleteMany(f.ctx, []string{"h2", "h3"}); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM policy_assignments WHERE target_type = 'host'`) + count(`SELECT count(*) FROM coordination_rule_targets WHERE target_type = 'host'`); n != 0 {
		t.Errorf("rows left after a bulk host delete: %d", n)
	}
	if err := store.NewHostGroupsStore(f.d).Delete(f.ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM policy_assignments`) + count(`SELECT count(*) FROM coordination_rule_targets`); n != 0 {
		t.Errorf("rows left after a group delete: %d", n)
	}
}

func TestTurningCVEScanningOnStartsScansOnlyForFlippedHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"h1", "h2", "h3", "h4", "h5", "h6"} {
		f.host(h)
	}
	f.group("g1", "h1", "h2")
	f.group("g2", "h4")
	on := f.create(`{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	expect := func(step string, want ...string) {
		t.Helper()
		got := f.takeStarted()
		if len(want) == 0 {
			if len(got) != 0 {
				t.Errorf("%s: started %v, want nothing", step, got)
			}
			return
		}
		if len(got) != 1 || strings.Join(got[0], ",") != strings.Join(want, ",") {
			t.Errorf("%s: started %v, want %v", step, got, want)
		}
	}

	f.assign(on.ID, "group", "g1")
	expect("assign a group", "h1", "h2")
	f.assign(on.ID, "host", "h3")
	expect("assign a host", "h3")
	f.do(f.h.Update, http.MethodPut, "/", `{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true},"reboot":{"reboot_policy":"never"}}}`, "policyId", on.ID)
	expect("true to true")
	f.do(f.h.Update, http.MethodPut, "/", `{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`, "policyId", on.ID)
	expect("true to false")
	f.do(f.h.Update, http.MethodPut, "/", `{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`, "policyId", on.ID)
	expect("false to true", "h1", "h2", "h3")

	f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`, "hostId", "h1")
	expect("override off")
	f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", "hostId", "h1")
	expect("override removed", "h1")
	f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`, "hostId", "h6")
	expect("override on", "h6")

	off := f.create(`{"name":"Off","settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`)
	f.assign(on.ID, "group", "g2")
	expect("g2 gets On", "h4")
	f.assign(off.ID, "group", "g2")
	expect("Off is assigned but ranks below On")
	f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+off.ID+`","`+on.ID+`"]}`)
	expect("Off moved first")
	f.do(f.h.Reorder, http.MethodPost, "/", `{"policy_ids":["`+on.ID+`","`+off.ID+`"]}`)
	expect("On moved back first", "h4")

	block := f.create(`{"name":"Block","priority":1,"settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`)
	f.assign(block.ID, "host", "h5")
	expect("h5 gets Block")
	f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`, "policyId", "policy-default")
	expect("default on: only hosts that inherit it flip")
	f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", block.ID)
	expect("Block deleted", "h5")
}

func TestPolicyWritesGoToTheRequestContext(t *testing.T) {
	home := pgtest.OpenEmpty(t)
	other := pgtest.OpenEmpty(t)
	resolver := &hostctx.DBResolver{Default: home}
	ps := store.NewPoliciesStore(resolver)
	h := NewPoliciesHandler(ps, policy.NewResolver(ps), store.NewAuditLogsStore(resolver))
	req := httptest.NewRequest(http.MethodPost, "/policies", strings.NewReader(`{"name":"Other context"}`))
	req = req.WithContext(hostctx.WithDB(req.Context(), other))
	rec := httptest.NewRecorder()
	h.Create(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	count := func(d *database.DB) (n int) {
		if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM policies WHERE name = 'Other context'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(other) != 1 || count(home) != 0 {
		t.Fatalf("policy landed in home=%d other=%d", count(home), count(other))
	}
	var audits int
	if err := other.RawQueryRow(context.Background(), `SELECT count(*) FROM audit_logs WHERE event = 'policy_created'`).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("audit row in the request's context: %d %v", audits, err)
	}
}

func TestGroupMembershipChangesStartScans(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("g1")
	f.group("g2")
	on := f.create(`{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	f.assign(on.ID, "group", "g1")
	f.takeStarted()
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), nil, nil, nil, nil, nil, f.d, nil).WithVulnScanFlips(f.h.flips)
	expect := func(step string, want ...string) {
		t.Helper()
		got := f.takeStarted()
		if len(want) == 0 {
			if len(got) != 0 {
				t.Errorf("%s: started %v, want nothing", step, got)
			}
			return
		}
		if len(got) != 1 || strings.Join(got[0], ",") != strings.Join(want, ",") {
			t.Errorf("%s: started %v, want %v", step, got, want)
		}
	}
	setGroups := func(host, body string) {
		t.Helper()
		if rec := f.do(hh.UpdateGroups, http.MethodPut, "/", body, "hostId", host); rec.Code != http.StatusOK {
			t.Fatalf("update groups: %d %s", rec.Code, rec.Body.String())
		}
	}
	bulk := func(body string) {
		t.Helper()
		if rec := f.do(hh.BulkUpdateGroups, http.MethodPut, "/", body); rec.Code != http.StatusOK {
			t.Fatalf("bulk groups: %d %s", rec.Code, rec.Body.String())
		}
	}

	setGroups("h1", `{"groupIds":["g1"]}`)
	expect("h1 joins g1", "h1")
	setGroups("h1", `{"groupIds":["g1","g2"]}`)
	expect("h1 also joins g2")
	setGroups("h1", `{"groupIds":[]}`)
	expect("h1 leaves every group")
	bulk(`{"hostIds":["h1","h2"],"groupIds":["g1"]}`)
	expect("bulk join", "h1", "h2")
	bulk(`{"hostIds":["h1","h2"],"groupIds":["g1"]}`)
	expect("bulk repeat")
}

func TestPolicySettingsNeedTheFeaturePermissions(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	perms := store.NewPermissionsStore(f.d)
	for _, r := range []models.RolePermission{
		{ID: "r-noreboot", Role: "pol_noreboot", CanViewHosts: true, CanManagePolicies: true, CanManageHosts: true},
		{ID: "r-nohosts", Role: "pol_nohosts", CanViewHosts: true, CanManagePolicies: true, CanRebootHosts: true},
		{ID: "r-patcher", Role: "pol_patcher", CanViewHosts: true, CanManagePolicies: true, CanRebootHosts: true, CanManagePatching: true},
	} {
		if err := perms.UpsertRole(f.ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	p := f.create(`{"name":"P","settings":{"version":1,"reboot":{"reboot_policy":"always"},"integrations":{"docker_enabled":true}}}`)
	as := func(role string, fn http.HandlerFunc, method, body string, params ...string) *httptest.ResponseRecorder {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
		defer func() { f.ctx = saved }()
		return f.do(fn, method, "/", body, params...)
	}
	code := func(rec *httptest.ResponseRecorder) string {
		var b struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &b)
		return b.Code
	}
	cases := []struct {
		name, role   string
		fn           http.HandlerFunc
		method, body string
		params       []string
		status       int
		code         string
	}{
		{"create with a reboot", "pol_noreboot", f.h.Create, http.MethodPost, `{"name":"R","settings":{"version":1,"reboot":{"reboot_policy":"if_required"}}}`, nil, 403, "reboot_permission_required"},
		{"create with never", "pol_noreboot", f.h.Create, http.MethodPost, `{"name":"N","settings":{"version":1,"reboot":{"reboot_policy":"never"}}}`, nil, 201, ""},
		{"rename keeps the stored reboot", "pol_noreboot", f.h.Update, http.MethodPut, `{"name":"P2","settings":{"version":1,"reboot":{"reboot_policy":"always"},"integrations":{"docker_enabled":true}}}`, []string{"policyId", p.ID}, 200, ""},
		{"change the reboot", "pol_noreboot", f.h.Update, http.MethodPut, `{"name":"P2","settings":{"version":1,"reboot":{"reboot_policy":"if_required"},"integrations":{"docker_enabled":true}}}`, []string{"policyId", p.ID}, 403, "reboot_permission_required"},
		{"create with integrations", "pol_nohosts", f.h.Create, http.MethodPost, `{"name":"I","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`, nil, 403, "integrations_permission_required"},
		{"automatic trigger needs patching", "pol_nohosts", f.h.Update, http.MethodPut, `{"name":"P2","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00"},"reboot":{"reboot_policy":"always"},"integrations":{"docker_enabled":true}}}`, []string{"policyId", p.ID}, 403, "patching_permission_required"},
		{"schedule edit keeps integrations", "pol_patcher", f.h.Update, http.MethodPut, `{"name":"P2","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00"},"reboot":{"reboot_policy":"always"},"integrations":{"docker_enabled":true}}}`, []string{"policyId", p.ID}, 200, ""},
		{"change integrations", "pol_nohosts", f.h.Update, http.MethodPut, `{"name":"P2","settings":{"version":1,"reboot":{"reboot_policy":"always"}}}`, []string{"policyId", p.ID}, 403, "integrations_permission_required"},
		{"override with integrations", "pol_nohosts", f.h.PutOverride, http.MethodPut, `{"settings":{"version":1,"integrations":{"docker_enabled":false}}}`, []string{"hostId", "h1"}, 403, "integrations_permission_required"},
		{"override with a reboot", "pol_noreboot", f.h.PutOverride, http.MethodPut, `{"settings":{"version":1,"reboot":{"reboot_policy":"always"}}}`, []string{"hostId", "h1"}, 403, "reboot_permission_required"},
		{"override with a schedule", "pol_nohosts", f.h.PutOverride, http.MethodPut, `{"settings":{"version":1,"schedule":{"scope":"security"}}}`, []string{"hostId", "h1"}, 200, ""},
		{"no role", "", f.h.Create, http.MethodPost, `{"name":"X","settings":{"version":1,"reboot":{"reboot_policy":"always"}}}`, nil, 403, "reboot_permission_required"},
	}
	for _, c := range cases {
		rec := as(c.role, c.fn, c.method, c.body, c.params...)
		if rec.Code != c.status || code(rec) != c.code {
			t.Errorf("%s: %d %s, want %d %q", c.name, rec.Code, rec.Body.String(), c.status, c.code)
		}
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"P3"}`, "policyId", p.ID); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"settings"`) {
		t.Errorf("PUT without settings: %d %s", rec.Code, rec.Body.String())
	}
	var details string
	if err := f.d.RawQueryRow(f.ctx, `SELECT details FROM audit_logs WHERE event = 'policy_updated' ORDER BY created_at DESC LIMIT 1`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, "settings_before") || !strings.Contains(details, `"trigger":"recurring"`) {
		t.Errorf("policy_updated audit lacks the before and after settings: %s", details)
	}
}

func TestDeletingAGroupStartsScansForItsMembers(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("g1", "h1")
	f.group("g2", "h2")
	off := f.create(`{"name":"Off","settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`)
	f.assign(off.ID, "group", "g1")
	f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`, "policyId", "policy-default")
	f.takeStarted()
	gh := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d)).WithVulnScanFlips(f.h.flips)
	if rec := f.do(gh.Delete, http.MethodDelete, "/", "", "id", "g1"); rec.Code != http.StatusOK {
		t.Fatalf("delete group: %d %s", rec.Code, rec.Body.String())
	}
	if got := f.takeStarted(); len(got) != 1 || strings.Join(got[0], ",") != "h1" {
		t.Errorf("started %v, want [[h1]]", got)
	}
	if rec := f.do(gh.Delete, http.MethodDelete, "/", "", "id", "g2"); rec.Code != http.StatusOK {
		t.Fatalf("delete group: %d", rec.Code)
	}
	if got := f.takeStarted(); len(got) != 0 {
		t.Errorf("h2 already scanned through the default; started %v", got)
	}
}

func TestFlipsSurviveTheRequestBeingCancelled(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	on := f.create(`{"name":"On","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	ctx, cancel := context.WithCancel(f.ctx)
	saved := f.ctx
	f.ctx = ctx
	before := f.h.flips.Before(ctx, []string{"h1"})
	if _, _, err := f.h.store.AddAssignment(ctx, on.ID, "host", "h1", nil); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)
	cancel()
	f.h.flips.After(req, before)
	f.ctx = saved
	if got := f.takeStarted(); len(got) != 1 || got[0][0] != "h1" {
		t.Errorf("started %v after the client went away, want [[h1]]", got)
	}
	if q := f.h.flips.queue.(*fakeScanQueue); q.ctxErr != nil {
		t.Errorf("the task was queued on the cancelled request context: %v", q.ctxErr)
	}
}

func TestVulnSettingDecidesWhetherToLook(t *testing.T) {
	for raw, want := range map[string]string{
		`{"version":1}`: "",
		`{"version":1,"integrations":{"docker_enabled":true}}`:         "",
		`{"version":1,"integrations":{"vuln_scanning_enabled":true}}`:  "true",
		`{"version":1,"integrations":{"vuln_scanning_enabled":false}}`: "false",
	} {
		if got := vulnSetting([]byte(raw)); got != want {
			t.Errorf("%s: %q, want %q", raw, got, want)
		}
	}
	f := newPoliciesFixture(t)
	a := f.create(`{"name":"A","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	b := f.create(`{"name":"B","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`)
	c := f.create(`{"name":"C"}`)
	if f.h.reorderMayChangeVuln(f.ctx, []string{b.ID, a.ID}) {
		t.Error("two policies with the same value cannot change anything by swapping")
	}
	if !f.h.reorderMayChangeVuln(f.ctx, []string{c.ID, a.ID}) {
		t.Error("an inheriting policy and an explicit one can")
	}
}

func TestScanTasksAreChunkedAndCarryTheContext(t *testing.T) {
	f := newPoliciesFixture(t)
	ids := make([]string, 1203)
	for i := range ids {
		ids[i] = "h" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + "-" + itoa(i)
	}
	before := map[string]bool{"on-already": true}
	for _, id := range ids {
		before[id] = false
	}
	ctx := hostctx.WithEntry(f.ctx, &hostctx.Entry{Host: "a.example.com"})
	ctx = context.WithValue(ctx, middleware.UserIDKey, "user-1")
	req := httptest.NewRequest(http.MethodPut, "/", nil).WithContext(ctx)
	f.h.flips.After(req, before)
	q := f.h.flips.queue.(*fakeScanQueue)
	if len(q.tasks) != 3 || len(q.tasks[0].HostIDs) != queue.PolicyVulnScanChunk || len(q.tasks[2].HostIDs) != 203 {
		t.Fatalf("tasks %d, sizes %d/%d", len(q.tasks), len(q.tasks[0].HostIDs), len(q.tasks[len(q.tasks)-1].HostIDs))
	}
	for _, p := range q.tasks {
		if p.Host != "a.example.com" || p.ActorID != "user-1" || slices.Contains(p.HostIDs, "on-already") {
			t.Errorf("payload %+v", p)
		}
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestPolicyWritesCheckWhatTheyLeaveHostsWith(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"h1", "h2", "h3"} {
		f.host(h)
	}
	f.group("g1", "h1")
	f.group("g2")
	f.group("g3", "h3")
	perms := store.NewPermissionsStore(f.d)
	for _, r := range []models.RolePermission{
		{ID: "r-noreboot", Role: "g_noreboot", CanViewHosts: true, CanManageHosts: true, CanManagePolicies: true, CanManagePatching: true},
		{ID: "r-nopatch", Role: "g_nopatch", CanViewHosts: true, CanManageHosts: true, CanManagePolicies: true, CanRebootHosts: true},
	} {
		if err := perms.UpsertRole(f.ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	auto := f.create(`{"name":"Auto","settings":{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}}`)
	manual := f.create(`{"name":"Manual","settings":{"version":1,"schedule":{"trigger":"manual"}}}`)
	f.assign(manual.ID, "group", "g3")
	as := func(role string, fn http.HandlerFunc, method, body string, params ...string) *httptest.ResponseRecorder {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
		defer func() { f.ctx = saved }()
		return f.do(fn, method, "/", body, params...)
	}
	want := func(name string, rec *httptest.ResponseRecorder, status int, code string) {
		t.Helper()
		if rec.Code != status || (code != "" && !strings.Contains(rec.Body.String(), code)) {
			t.Errorf("%s: %d %s, want %d %s", name, rec.Code, rec.Body.String(), status, code)
		}
	}
	assignBody := `{"target_type":"group","target_id":"g1"}`
	want("assign without reboot", as("g_noreboot", f.h.AddAssignment, http.MethodPost, assignBody, "policyId", auto.ID), 403, "reboot_permission_required")
	want("assign without patching", as("g_nopatch", f.h.AddAssignment, http.MethodPost, assignBody, "policyId", auto.ID), 403, "patching_permission_required")
	if n := f.count(`SELECT count(*) FROM policy_assignments WHERE policy_id = $1`, auto.ID); n != 0 {
		t.Fatalf("a refused assignment was kept: %d", n)
	}
	want("assign with both", as("superadmin", f.h.AddAssignment, http.MethodPost, assignBody, "policyId", auto.ID), 201, "")
	want("rename keeps what hosts have", as("g_noreboot", f.h.Update, http.MethodPut, `{"name":"Auto 2","settings":{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}}`, "policyId", auto.ID), 200, "")
	want("schedule change on rebooting hosts", as("g_noreboot", f.h.Update, http.MethodPut, `{"name":"Auto 2","settings":{"version":1,"schedule":{"trigger":"on_available_delay","delay_minutes":5},"reboot":{"reboot_policy":"always"}}}`, "policyId", auto.ID), 403, "reboot_permission_required")
	want("override that stops reboots", as("g_noreboot", f.h.PutOverride, http.MethodPut, `{"settings":{"version":1,"reboot":{"reboot_policy":"never"}}}`, "hostId", "h1"), 200, "")
	want("clearing that override", as("g_noreboot", f.h.DeleteOverride, http.MethodDelete, "", "hostId", "h1"), 403, "reboot_permission_required")

	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).WithPolicyGuard(NewPolicyGuard(perms))
	want("joining a rebooting group", as("g_noreboot", hh.UpdateGroups, http.MethodPut, `{"groupIds":["g1"]}`, "hostId", "h2"), 403, "reboot_permission_required")
	want("bulk join", as("g_noreboot", hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["h2","h3"],"groupIds":["g1"]}`), 403, "reboot_permission_required")
	if n := f.count(`SELECT count(*) FROM host_group_memberships WHERE host_id IN ('h2', 'h3') AND host_group_id = 'g1'`); n != 0 {
		t.Errorf("refused group changes were kept: %d", n)
	}
	want("join with permission", as("superadmin", hh.UpdateGroups, http.MethodPut, `{"groupIds":["g1"]}`, "hostId", "h2"), 200, "")
	daily := f.create(`{"name":"Daily","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","approval":"approve_first"}}}`)
	free := f.create(`{"name":"Free","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","approval":"auto"}}}`)
	f.exec(`INSERT INTO host_groups (id, name, updated_at) VALUES ('gd', 'gd', NOW()), ('gf', 'gf', NOW())`)
	f.assign(daily.ID, "group", "gd")
	f.assign(free.ID, "group", "gf")
	f.host("moved")
	want("join automatic runs", as("superadmin", hh.UpdateGroups, http.MethodPut, `{"groupIds":["gd"]}`, "hostId", "moved"), 200, "")
	want("from approval to none without patching", as("g_nopatch", hh.UpdateGroups, http.MethodPut, `{"groupIds":["gf"]}`, "hostId", "moved"), 403, "Manage Patching")
	want("bulk, without patching", as("g_nopatch", hh.BulkUpdateGroups, http.MethodPut, `{"hostIds":["moved"],"groupIds":["gf"]}`), 403, "patching_permission_required")
	want("another schedule without patching", as("g_nopatch", f.h.Update, http.MethodPut, `{"name":"Daily","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"03:00","approval":"approve_first"}}}`, "policyId", daily.ID), 403, "patching_permission_required")
	want("a rename without patching", as("g_nopatch", f.h.Update, http.MethodPut, `{"name":"Daily 2","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"02:00","approval":"approve_first"}}}`, "policyId", daily.ID), 200, "")
	want("to manual runs without patching", as("g_nopatch", hh.UpdateGroups, http.MethodPut, `{"groupIds":["g3"]}`, "hostId", "moved"), 200, "")
	want("back with patching", as("g_noreboot", hh.UpdateGroups, http.MethodPut, `{"groupIds":["gd"]}`, "hostId", "moved"), 200, "")
	want("from approval to none with patching", as("g_noreboot", hh.UpdateGroups, http.MethodPut, `{"groupIds":["gf"]}`, "hostId", "moved"), 200, "")
	f.exec(`DELETE FROM policies WHERE id IN ($1, $2)`, daily.ID, free.ID)
	want("create into a rebooting group", as("g_noreboot", hh.Create, http.MethodPost, `{"friendly_name":"new-1","hostGroupIds":["g1"]}`), 403, "reboot_permission_required")
	want("create into a scheduled group", as("g_nopatch", hh.Create, http.MethodPost, `{"friendly_name":"new-2","hostGroupIds":["g1"]}`), 403, "patching_permission_required")
	if n := f.count(`SELECT count(*) FROM hosts WHERE friendly_name IN ('new-1', 'new-2')`); n != 0 {
		t.Errorf("a host whose groups were refused was kept: %d", n)
	}
	want("create with permission", as("superadmin", hh.Create, http.MethodPost, `{"friendly_name":"new-3","hostGroupIds":["g1"]}`), 201, "")
	want("create into a group that does not exist", as("superadmin", hh.Create, http.MethodPost, `{"friendly_name":"new-4","hostGroupIds":["nope"]}`), 400, "")
	if n := f.count(`SELECT count(*) FROM hosts WHERE friendly_name = 'new-4'`); n != 0 {
		t.Errorf("a host with an unknown group was kept")
	}

	ah := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d), store.NewSettingsStore(f.d),
		nil, slog.Default(), &config.Config{}).WithPolicyGuard(NewPolicyGuard(perms))
	tokenBody := `{"token_name":"t","default_host_group_id":"g1"}`
	want("token into a rebooting group", as("g_noreboot", ah.Create, http.MethodPost, tokenBody), 403, "reboot_permission_required")
	want("token into a scheduled group", as("g_nopatch", ah.Create, http.MethodPost, tokenBody), 403, "patching_permission_required")
	want("token with no group", as("g_noreboot", ah.Create, http.MethodPost, `{"token_name":"plain"}`), 201, "")
	want("token with permission", as("superadmin", ah.Create, http.MethodPost, tokenBody), 201, "")
	var tokenID string
	if err := f.d.RawQueryRow(f.ctx, `SELECT id FROM auto_enrollment_tokens WHERE token_name = 'plain'`).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	want("moving a token into a rebooting group", as("g_noreboot", ah.Update, http.MethodPatch, `{"default_host_group_id":"g1"}`, "tokenId", tokenID), 403, "reboot_permission_required")
	want("override with batch settings", as("superadmin", f.h.PutOverride, http.MethodPut, `{"settings":{"version":1,"schedule":{"max_concurrent":3}}}`, "hostId", "h3"), 400, "settings.schedule.max_concurrent")

	f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"if_required"}}}`, "policyId", "policy-default")
	gh := NewHostGroupsHandler(store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d)).WithPolicyGuard(NewPolicyGuard(perms))
	want("deleting a group drops h3 to a rebooting default", as("g_noreboot", gh.Delete, http.MethodDelete, "", "id", "g3"), 403, "reboot_permission_required")
	if n := f.count(`SELECT count(*) FROM host_groups WHERE id = 'g3'`); n != 1 {
		t.Errorf("a refused group delete was kept")
	}
	want("deleting the manual policy", as("g_noreboot", f.h.Delete, http.MethodDelete, "", "policyId", manual.ID), 403, "reboot_permission_required")
	f.assign(manual.ID, "group", "g1")
	want("reorder that stops reboots", as("g_noreboot", f.h.Reorder, http.MethodPost, `{"policy_ids":["`+manual.ID+`","`+auto.ID+`"]}`), 200, "")
	want("reorder that starts them again", as("g_noreboot", f.h.Reorder, http.MethodPost, `{"policy_ids":["`+auto.ID+`","`+manual.ID+`"]}`), 403, "reboot_permission_required")
}

func TestRingWritesCheckWhatTheyLeaveHostsWith(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	perms := store.NewPermissionsStore(f.d)
	for _, r := range []models.RolePermission{
		{ID: "r-noreboot", Role: "rg_noreboot", CanViewHosts: true, CanManagePolicies: true, CanManagePatching: true},
		{ID: "r-nopatch", Role: "rg_nopatch", CanViewHosts: true, CanManagePolicies: true, CanRebootHosts: true},
	} {
		if err := perms.UpsertRole(f.ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	p := f.create(`{"name":"Auto","settings":{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}}`)
	f.assign(p.ID, "host", "h1")
	f.assign(p.ID, "host", "h2")
	as := func(role string, fn http.HandlerFunc, method, body string, params ...string) *httptest.ResponseRecorder {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
		defer func() { f.ctx = saved }()
		return f.do(fn, method, "/", body, params...)
	}
	one := `{"rings":[{"targets":[{"type":"host","id":"h1"}],"soak_minutes":60}]}`
	both := `{"rings":[{"targets":[{"type":"host","id":"h1"}]},{"targets":[{"type":"host","id":"h2"}],"wait_minutes":30}]}`
	if rec := as("superadmin", f.h.PutRings, http.MethodPut, one, "policyId", p.ID); rec.Code != http.StatusOK {
		t.Fatalf("rings: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range []struct {
		role, body string
		status     int
		code       string
	}{
		{"rg_noreboot", both, 403, "reboot_permission_required"},
		{"rg_nopatch", both, 403, "patching_permission_required"},
		{"superadmin", both, 200, ""},
		{"rg_noreboot", one, 200, ""},
		{"superadmin", `{"rings":[{"targets":[{"type":"host","id":"nope"}]}]}`, 404, ""},
		{"superadmin", `{"rings":[{"targets":[{"type":"shelf","id":"h1"}]}]}`, 400, ""},
		{"superadmin", `{"rings":[{"targets":[{"type":"host","id":"h1"}],"wait_minutes":0}]}`, 400, ""},
	} {
		rec := as(c.role, f.h.PutRings, http.MethodPut, c.body, "policyId", p.ID)
		if rec.Code != c.status || (c.code != "" && !strings.Contains(rec.Body.String(), c.code)) {
			t.Errorf("%s %s: %d %s", c.role, c.body, rec.Code, rec.Body.String())
		}
	}
	if n := f.count(`SELECT count(*) FROM rollout_rings WHERE policy_id = $1`, p.ID); n != 1 {
		t.Errorf("rings after the refused and accepted writes: %d", n)
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = 'policy_rings_replaced'`); n != 3 {
		t.Errorf("ring audit rows %d", n)
	}
	f.exec(`INSERT INTO rollouts (id, policy_id, policy_name, status, current_ring) VALUES ('ro1', $1, 'Auto', 'halted', 1)`, p.ID)
	if rec := as("rg_nopatch", f.h.OverrideRollout, http.MethodPost, `{"from_ring":1}`, "rolloutId", "ro1"); rec.Code != http.StatusForbidden {
		t.Errorf("override without can_manage_patching: %d", rec.Code)
	}
	if rec := as("superadmin", f.h.OverrideRollout, http.MethodPost, `{"from_ring":1}`, "rolloutId", "ro1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"completed"`) {
		t.Errorf("override: %d %s", rec.Code, rec.Body.String())
	}
	if rec := as("superadmin", f.h.ResumeRollout, http.MethodPost, `{"from_ring":1}`, "rolloutId", "ro1"); rec.Code != http.StatusConflict {
		t.Errorf("resume of a completed rollout: %d", rec.Code)
	}
	if rec := as("superadmin", f.h.GetRollout, http.MethodGet, "", "rolloutId", "missing"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown rollout: %d", rec.Code)
	}
}

func TestRolloutActionsNeedWhatTheNextRingDoes(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	perms := store.NewPermissionsStore(f.d)
	for _, r := range []models.RolePermission{
		{ID: "r-pol", Role: "ro_policies", CanViewHosts: true, CanManagePolicies: true},
		{ID: "r-noreboot", Role: "ro_noreboot", CanViewHosts: true, CanManagePolicies: true, CanManagePatching: true},
	} {
		if err := perms.UpsertRole(f.ctx, &r); err != nil {
			t.Fatal(err)
		}
	}
	p := f.create(`{"name":"Auto","settings":{"version":1,"schedule":{"trigger":"on_available"},"reboot":{"reboot_policy":"always"}}}`)
	f.assign(p.ID, "host", "h1")
	f.assign(p.ID, "host", "h2")
	f.exec(`INSERT INTO rollout_rings (id, policy_id, ordinal, targets) VALUES ('rg1', $1, 1, '[{"type":"host","id":"h1"}]'), ('rg2', $1, 2, '[{"type":"host","id":"h2"}]')`, p.ID)
	f.exec(`INSERT INTO rollouts (id, policy_id, policy_name, status, current_ring) VALUES ('ro', $1, 'Auto', 'halted', 1)`, p.ID)
	f.exec(`INSERT INTO rollout_ring_hosts (id, rollout_id, ring_ordinal, host_id, status) VALUES ('rh1', 'ro', 1, 'h1', 'failed'), ('rh2', 'ro', 2, 'h2', 'pending')`)
	as := func(role string, fn http.HandlerFunc, body string) *httptest.ResponseRecorder {
		t.Helper()
		saved := f.ctx
		f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, role)
		defer func() { f.ctx = saved }()
		return f.do(fn, http.MethodPost, "/", body, "rolloutId", "ro")
	}
	actions := map[string]http.HandlerFunc{"resume": f.h.ResumeRollout, "skip-host": f.h.SkipRolloutHost, "override": f.h.OverrideRollout, "cancel": f.h.CancelRollout}
	for name, fn := range actions {
		for role, code := range map[string]string{"ro_policies": "patching_permission_required", "ro_noreboot": "reboot_permission_required"} {
			if name == "cancel" && role == "ro_noreboot" {
				continue
			}
			if rec := as(role, fn, `{"from_ring":1,"host_id":"h1"}`); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), code) {
				t.Errorf("%s as %s: %d %s", name, role, rec.Code, rec.Body.String())
			}
		}
		if rec := as("superadmin", fn, `{"host_id":"h1"}`); rec.Code != http.StatusBadRequest {
			t.Errorf("%s without from_ring: %d", name, rec.Code)
		}
		if rec := as("superadmin", fn, `{"from_ring":2,"host_id":"h1"}`); rec.Code != http.StatusConflict {
			t.Errorf("%s for a ring the rollout is not on: %d", name, rec.Code)
		}
	}
	if st := f.count(`SELECT count(*) FROM rollout_ring_hosts WHERE status = 'failed' AND id = 'rh1'`); st != 1 {
		t.Fatal("a refused skip changed the host")
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event IN ('rollout_resumed', 'rollout_host_skipped', 'rollout_overridden', 'rollout_cancelled') AND success = false`); n != 11 {
		t.Errorf("refused attempts audited: %d, want 11", n)
	}
	if rec := as("superadmin", f.h.SkipRolloutHost, `{"from_ring":1,"host_id":"h1"}`); rec.Code != http.StatusOK {
		t.Fatalf("skip: %d %s", rec.Code, rec.Body.String())
	}
	if n := f.count(`SELECT count(*) FROM rollouts WHERE id = 'ro' AND status = 'running' AND halted_reason IS NULL`); n != 1 {
		t.Fatal("skipping the only failed host lifts the halt")
	}
	codes := make(chan int, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			codes <- f.do(f.h.OverrideRollout, http.MethodPost, "/", `{"from_ring":1}`, "rolloutId", "ro").Code
		})
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[http.StatusOK] != 1 || got[http.StatusConflict] != 7 {
		t.Errorf("concurrent overrides from ring 1: %v", got)
	}
	if ring := f.count(`SELECT current_ring FROM rollouts WHERE id = 'ro'`); ring != 2 {
		t.Errorf("ring after the overrides: %d", ring)
	}
	f.exec(`UPDATE rollouts SET package_set = '{"apt|ubuntu|24.04":{"openssl":"3","curl":"8"}}' WHERE id = 'ro'`)
	rec := f.do(f.h.GetRollout, http.MethodGet, "/", "", "rolloutId", "ro")
	if body := rec.Body.String(); strings.Contains(body, `"package_set":`) || !strings.Contains(body, `"package_set_counts":{"apt|ubuntu|24.04":2}`) {
		t.Errorf("default rollout read: %s", body)
	}
	if body := f.do(f.h.GetRollout, http.MethodGet, "/?include=package_set", "", "rolloutId", "ro").Body.String(); !strings.Contains(body, `"openssl":"3"`) {
		t.Errorf("include=package_set: %s", body)
	}
	if body := f.do(f.h.ListRollouts, http.MethodGet, "/", "", "policyId", p.ID).Body.String(); strings.Contains(body, `"package_set"`) || strings.Contains(body, `openssl`) {
		t.Errorf("the list must not carry package sets: %s", body)
	}
	if rec := as("ro_noreboot", f.h.CancelRollout, `{"from_ring":2}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel needs only can_manage_patching: %d %s", rec.Code, rec.Body.String())
	}
	if st := f.count(`SELECT count(*) FROM rollout_ring_hosts WHERE id = 'rh2' AND status = 'skipped'`); st != 1 {
		t.Error("cancel leaves the next ring's hosts pending")
	}
	f.exec(`INSERT INTO rollouts (id, policy_id, policy_name, status, current_ring) VALUES ('ro-next', $1, 'Auto', 'running', 1)`, p.ID)
	for i := range 130 {
		f.exec(`INSERT INTO rollout_events (id, rollout_id, event) VALUES ($1, 'ro', 'note')`, fmt.Sprint("ev", i))
	}
	rec = f.do(f.h.GetRollout, http.MethodGet, "/?limit=50&offset=60", "", "rolloutId", "ro")
	var page struct {
		Events []map[string]any `json:"events"`
		Total  int              `json:"events_total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Events) != 50 || page.Total < 130 {
		t.Errorf("events page: %d events of %d, %v", len(page.Events), page.Total, err)
	}
	if rec := f.do(f.h.GetRollout, http.MethodGet, "/?limit=5000", "", "rolloutId", "ro"); rec.Code != http.StatusBadRequest {
		t.Errorf("limit over 500: %d", rec.Code)
	}
}

func TestPolicyHostsAreThoseItWins(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"a", "b", "c", "d"} {
		f.host(h)
	}
	f.group("web", "a", "b")
	f.group("db", "b")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('pw', 'web', 20, '{"version":1}'), ('pd', 'db', 10, '{"version":1}'), ('ph', 'pinned', 30, '{"version":1}');
		INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pw', 'group', 'web'), ('pd', 'group', 'db'), ('ph', 'host', 'a');
		INSERT INTO host_pending_config (host_id, docker_enabled, apply_requested_at) VALUES ('c', true, NOW()), ('d', true, NULL)`)
	hosts := func(id string, q string) map[string]any {
		t.Helper()
		rec := f.do(f.h.Hosts, http.MethodGet, "/?"+q, "", "policyId", id)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", id, rec.Code, rec.Body.String())
		}
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return m
	}
	ids := func(m map[string]any) []string {
		var out []string
		for _, h := range m["hosts"].([]any) {
			out = append(out, h.(map[string]any)["id"].(string)+":"+h.(map[string]any)["reason"].(string))
		}
		return out
	}
	if got := ids(hosts("pw", "")); strings.Join(got, ",") != "" {
		t.Errorf("web wins no host: a is pinned by a host assignment and b by the higher-priority db policy: %v", got)
	}
	if got := ids(hosts("pd", "")); strings.Join(got, ",") != "b:group db-name" {
		t.Errorf("db: %v", got)
	}
	if got := ids(hosts("ph", "")); strings.Join(got, ",") != "a:host assignment" {
		t.Errorf("pinned: %v", got)
	}
	def := hosts("policy-default", "limit=1")
	if got := ids(def); def["total"] != float64(2) || len(got) != 1 || got[0] != "c:default policy" || def["pending_hosts"] != float64(2) || def["pending_requested"] != float64(1) {
		t.Errorf("default governs c and d, a page of one: %v", def)
	}
	if next := ids(hosts("policy-default", "limit=1&offset=1")); len(next) != 1 || next[0] != "d:default policy" {
		t.Errorf("second page: %v", next)
	}
	rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", "policy-default")
	if !strings.Contains(rec.Body.String(), `"host_count":2`) || !strings.Contains(rec.Body.String(), `"pending_hosts":2`) || !strings.Contains(rec.Body.String(), `"pending_requested":1`) {
		t.Errorf("GET /policies/{id} carries the Apply bar counts: %s", rec.Body.String())
	}
}

func TestOverridesListAndWinningPolicy(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.host("b")
	f.group("web", "b")
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('pw', 'web', 20, '{"version":1}');
		INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('pw', 'group', 'web');
		INSERT INTO host_policy_overrides (host_id, settings) VALUES ('a', '{"version":1,"schedule":{"trigger":"manual"},"approval":{"approver_must_differ":true}}');
		INSERT INTO policy_upgrade_notes (host_id, policy_id, policy_name, kind) VALUES ('b', 'pw', 'web', 'multi_group')`)
	rec := f.do(f.h.Overrides, http.MethodGet, "/", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"sections":["approval","schedule"]`) || !strings.Contains(rec.Body.String(), `"friendly_name":"a-name"`) ||
		!strings.Contains(rec.Body.String(), `"total":1`) {
		t.Fatalf("overrides: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", "hostId", "b")
	if !strings.Contains(rec.Body.String(), `"winning_policy":{"id":"pw","name":"web","via":"group","group_id":"web","group_name":"web-name"}`) {
		t.Fatalf("a group policy that sets nothing still wins: %s", rec.Body.String())
	}
	rec = f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", "hostId", "a")
	if !strings.Contains(rec.Body.String(), `"winning_policy":{"id":"policy-default"`) || !strings.Contains(rec.Body.String(), `"via":"default"`) {
		t.Fatalf("the default policy: %s", rec.Body.String())
	}
	rec = f.do(f.h.ListUpgradeNotes, http.MethodGet, "/", "")
	if !strings.Contains(rec.Body.String(), `"friendly_name":"b-name"`) {
		t.Fatalf("upgrade notes name the host: %s", rec.Body.String())
	}
}

func TestLegacyPatchPolicyWritesAreGone(t *testing.T) {
	rec := httptest.NewRecorder()
	LegacyPatchPoliciesReadOnly(rec, httptest.NewRequest(http.MethodPost, "/patching/policies", nil))
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), `"code":"legacy_patch_policies_read_only"`) || !strings.Contains(rec.Body.String(), "moved to Host Policies") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestADefaultWithNoDescriptionSavesWithoutOne(t *testing.T) {
	for stored, set := range map[string]string{"NULL": `UPDATE policies SET description = NULL WHERE is_default`, "empty": `UPDATE policies SET description = '' WHERE is_default`} {
		f := newPoliciesFixture(t)
		f.exec(set)
		for name, body := range map[string]string{
			"omitted": `{"name":"Default","settings":{"version":1,"integrations":{"vuln_scanning_enabled":false}}}`,
			"empty":   `{"name":"Default","description":"","settings":{"version":1,"integrations":{"vuln_scanning_enabled":true}}}`,
		} {
			if rec := f.do(f.h.Update, http.MethodPut, "/", body, "policyId", "policy-default"); rec.Code != http.StatusOK {
				t.Errorf("stored %s, description %s: %d %s", stored, name, rec.Code, rec.Body.String())
			}
		}
		if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Default","description":"New","settings":{"version":1}}`, "policyId", "policy-default"); rec.Code != http.StatusBadRequest {
			t.Errorf("stored %s, adding a description is a change: %d", stored, rec.Code)
		}
	}
}

func TestAClearedIntegrationsNoteDoesNotComeBack(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"h1", "h2", "h3"} {
		f.host(h)
	}
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings, legacy_copy) VALUES
		('h1', '{"version": 1, "integrations": {"docker_enabled": true}}', true),
		('h2', '{"version": 1, "integrations": {"docker_enabled": true}}', true),
		('h3', '{"version": 1, "integrations": {"docker_enabled": true}}', true)`)
	f.exec(`INSERT INTO policy_upgrade_notes (id, host_id, policy_name, kind) VALUES
		('n1', 'h1', '', 'legacy_integrations'), ('n2', 'h2', '', 'legacy_integrations'), ('n3', 'h3', '', 'legacy_integrations')`)
	open := func() string {
		t.Helper()
		var ids string
		if err := f.d.RawQueryRow(f.ctx, `SELECT COALESCE(string_agg(id, ',' ORDER BY id), '') FROM policy_upgrade_notes WHERE acknowledged_at IS NULL`).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}

	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"scope":"security"}}}`, "hostId", "h1"); rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", "hostId", "h2"); rec.Code >= 300 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if got := open(); got != "n3" {
		t.Errorf("clearing or removing an override acknowledges its note: open %q", got)
	}
	f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"docker_enabled":false}}}`, "hostId", "h1")
	if got := open(); got != "n3" {
		t.Errorf("setting integrations again later does not bring the note back: open %q", got)
	}
	f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"docker_enabled":false}}}`, "hostId", "h3")
	if got := open(); got != "n3" {
		t.Errorf("an override that still sets integrations keeps its note: open %q", got)
	}
}

func TestReconnectScanTaskIDIsNewEveryHour(t *testing.T) {
	at := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	id := reconnectScanTaskID("ctx-a.example.com", "h", at)
	if again := reconnectScanTaskID("ctx-a.example.com", "h", at.Add(59*time.Minute)); again != id {
		t.Errorf("same hour: %q and %q", id, again)
	}
	if later := reconnectScanTaskID("ctx-a.example.com", "h", at.Add(time.Hour)); later == id {
		t.Errorf("the next hour reuses %q", id)
	}
	if other := reconnectScanTaskID("ctx-b.example.com", "h", at); other == id {
		t.Errorf("two contexts share %q", id)
	}
}
