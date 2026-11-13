package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
)

func TestCoordinationRulesRefuseLoops(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.host("b")
	f.host("c")
	f.group("g", "a", "b")
	h := NewCoordinationHandler(store.NewCoordinationStore(f.d), store.NewAuditLogsStore(f.d), store.NewPermissionsStore(f.d))
	post := func(body string) (int, string) {
		t.Helper()
		rec := f.do(h.Create, http.MethodPost, "/", body)
		return rec.Code, rec.Body.String()
	}
	for _, bad := range []string{
		`{"name":"G after G","kind":"after","targets":[{"type":"group","id":"g"},{"type":"group","id":"g","role":"predecessor"}]}`,
		`{"name":"A after A","kind":"after","targets":[{"type":"host","id":"a","role":"predecessor"},{"type":"host","id":"a"}]}`,
		"{\"name\":\"bad\\u0007name\",\"kind\":\"mutually_exclusive\",\"targets\":[{\"type\":\"host\",\"id\":\"a\"}]}",
		"{\"name\":\"bad\\u200ename\",\"kind\":\"mutually_exclusive\",\"targets\":[{\"type\":\"host\",\"id\":\"a\"}]}",
	} {
		if code, body := post(bad); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, code, body)
		}
	}
	if code, body := post(`{"name":"A after B","kind":"after","targets":[{"type":"host","id":"a"},{"type":"host","id":"b","role":"predecessor"}]}`); code != http.StatusCreated {
		t.Fatalf("first rule: %d %s", code, body)
	}
	if code, body := post(`{"name":"B after C","kind":"after","targets":[{"type":"host","id":"b"},{"type":"host","id":"c","role":"predecessor"}]}`); code != http.StatusCreated {
		t.Fatalf("a chain is fine: %d %s", code, body)
	}
	code, body := post(`{"name":"C after A","kind":"after","targets":[{"type":"host","id":"c"},{"type":"host","id":"a","role":"predecessor"}]}`)
	if code != http.StatusBadRequest || !strings.Contains(body, `"code":"coordination_cycle"`) || !strings.Contains(body, "C after A") || !strings.Contains(body, "A after B") || !strings.Contains(body, "B after C") {
		t.Fatalf("a three-rule loop: %d %s", code, body)
	}
	if code, body := post(`{"name":"C after A, off","kind":"after","enabled":false,"targets":[{"type":"host","id":"c"},{"type":"host","id":"a","role":"predecessor"}]}`); code != http.StatusCreated {
		t.Fatalf("a disabled rule closes no loop: %d %s", code, body)
	}
	if code, body := post(`{"name":"G overlaps","kind":"after","targets":[{"type":"group","id":"g"},{"type":"host","id":"a","role":"predecessor"}]}`); code != http.StatusCreated {
		t.Fatalf("a predecessor that is also a member never waits on itself: %d %s", code, body)
	}
}

func TestAnApprovalThatCouldNotBeQueuedIsAudited(t *testing.T) {
	f := newPostPatchFixture(t)
	f.h.WithAudit(store.NewAuditLogsStore(f.d))
	host := insertBulkTestHost(t, f.d, "apt")
	id, err := f.h.CreatePolicyRun(f.ctx, policysched.Run{HostID: host, PolicyID: "p1", PolicyName: "Nightly", Trigger: "on_available", RebootPolicy: "never", PendingApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	dead := asynq.NewClient(asynq.RedisClientOpt{Addr: "127.0.0.1:1"})
	t.Cleanup(func() { _ = dead.Close() })
	f.h.queueClient = dead
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+id+"/approve", nil)
	f.h.ApproveRun(rec, r.WithContext(context.WithValue(context.WithValue(f.ctx, chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin")))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("approve with the queue down: %d %s", rec.Code, rec.Body.String())
	}
	var details string
	var success bool
	t.Cleanup(func() {
		_, _ = f.d.Exec(context.Background(), `DELETE FROM audit_logs WHERE event = 'patch_run_approved' AND details LIKE '%' || $1 || '%'`, id)
	})
	if err := f.d.RawQueryRow(f.ctx, `SELECT details, success FROM audit_logs WHERE event = 'patch_run_approved' AND details LIKE '%' || $1 || '%' AND NOT success`, id).Scan(&details, &success); err != nil {
		t.Fatal(err)
	}
	var committed int
	if err := f.d.RawQueryRow(f.ctx, `SELECT count(*) FROM audit_logs WHERE event = 'patch_run_approved' AND details LIKE '%' || $1 || '%' AND success`, id).Scan(&committed); err != nil || committed != 1 {
		t.Errorf("the approval itself is recorded with the run it created: %d %v", committed, err)
	}
	if success || !strings.Contains(details, "could not be queued") || !strings.Contains(details, id) || !strings.Contains(details, `"run_outcome":"cancelled"`) {
		t.Errorf("audit %v %s", success, details)
	}
}

func TestALoopClosedByMembershipIsWarnedAndAudited(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, h := range []string{"a", "b", "c"} {
		f.host(h)
	}
	f.group("g3")
	cs := store.NewCoordinationStore(f.d)
	audit := store.NewAuditLogsStore(f.d)
	h := NewCoordinationHandler(cs, audit, store.NewPermissionsStore(f.d))
	for _, body := range []string{
		`{"name":"r1","kind":"after","targets":[{"type":"host","id":"a"},{"type":"host","id":"b","role":"predecessor"}]}`,
		`{"name":"r2","kind":"after","targets":[{"type":"host","id":"b"},{"type":"host","id":"c","role":"predecessor"}]}`,
		`{"name":"r3","kind":"after","targets":[{"type":"group","id":"g3"},{"type":"host","id":"a","role":"predecessor"}]}`,
	} {
		if rec := f.do(h.Create, http.MethodPost, "/", body); rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if body := f.do(h.List, http.MethodGet, "/", "").Body.String(); strings.Contains(body, `"cycle_warning":true`) {
		t.Fatalf("no loop yet: %s", body)
	}
	f.exec(`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', 'c', 'g3')`)
	n := NewCoordinationLoopNotifier(cs, audit)
	n.Note(f.ctx, store.AuditEntry{ActorUserID: ""}, []string{"c"}, []string{"g3"})
	if got := f.auditCount("coordination_loop_detected"); got != 1 {
		t.Fatalf("coordination_loop_detected rows %d", got)
	}
	n.Note(f.ctx, store.AuditEntry{}, []string{"a"}, []string{"unruled"})
	if got := f.auditCount("coordination_loop_detected"); got != 1 {
		t.Fatal("a group no after rule targets never loads the graph")
	}
	if body := f.do(h.List, http.MethodGet, "/", "").Body.String(); strings.Count(body, `"cycle_warning":true`) != 3 {
		t.Fatalf("every rule of the loop is warned: %s", body)
	}
}

func TestCoordinationLimitsAreRefusedWithTheirCodes(t *testing.T) {
	for err, code := range map[error]string{store.ErrCoordinationGraphTooLarge: "coordination_graph_too_large", store.ErrCoordinationRuleLimit: "coordination_rule_limit"} {
		rec := httptest.NewRecorder()
		(&CoordinationHandler{}).writeError(rec, err)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
			t.Errorf("%v: %d %s", err, rec.Code, rec.Body.String())
		}
	}
}
