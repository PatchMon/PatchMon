package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type clarityCaller struct {
	t    *testing.T
	d    *database.DB
	role string
	user string
}

func (c clarityCaller) call(h http.HandlerFunc, method, target string, params map[string]string, body string) (int, map[string]any) {
	c.t.Helper()
	rc := chi.NewRouteContext()
	for k, v := range params {
		rc.URLParams.Add(k, v)
	}
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), c.d), chi.RouteCtxKey, rc), middleware.UserRoleKey, c.role), middleware.UserIDKey, c.user)
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(ctx))
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func (c clarityCaller) getRun(h *PatchingHandler, id string) map[string]any {
	c.t.Helper()
	code, out := c.call(h.GetRun, http.MethodGet, "/patching/runs/"+id, map[string]string{"id": id}, "")
	if code != http.StatusOK {
		c.t.Fatalf("get run: %d %v", code, out)
	}
	return out
}

func clarityRun(t *testing.T, d *database.DB, hostID, patchType, status string, requester *string, dryRun bool, names []string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := store.NewPatchRunsStore(d).CreateRun(hostctx.WithDB(context.Background(), d), id, hostID, id, patchType, nil, names, requester, dryRun, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: status}); err != nil {
		t.Fatal(err)
	}
	return id
}

func clarityExec(t *testing.T, d *database.DB, sql string, args ...any) {
	t.Helper()
	if _, err := d.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func auditEvents(t *testing.T, d *database.DB, event, runID string) []map[string]any {
	t.Helper()
	rows, err := d.Raw(context.Background(), `SELECT details FROM audit_logs WHERE event = $1 AND details LIKE '%' || $2 || '%' ORDER BY created_at`, event, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var details string
		if err := rows.Scan(&details); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal([]byte(details), &m)
		out = append(out, m)
	}
	return out
}

func TestDeclineRun(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	run := clarityRun(t, d, host, "patch_all", "pending_approval", &alice, false, nil)
	decline := func(c clarityCaller, id, body string) (int, map[string]any) {
		return c.call(f.h.DeclineRun, http.MethodPost, "/patching/runs/"+id+"/decline", map[string]string{"id": id}, body)
	}

	for _, tc := range []struct{ body, code string }{
		{``, "reason_required"},
		{`{"reason":"   "}`, "reason_required"},
		{`{"reason":"` + strings.Repeat("é", 501) + `"}`, "reason_too_long"},
	} {
		if code, out := decline(asBob, run, tc.body); code != http.StatusBadRequest || out["code"] != tc.code {
			t.Fatalf("body %.20q: %d %v", tc.body, code, out)
		}
	}
	if code, _ := decline(asBob, "not-a-uuid", `{"reason":"x"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid id: %d", code)
	}
	if code, _ := decline(asBob, uuid.NewString(), `{"reason":"x"}`); code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", code)
	}

	if code, out := decline(asBob, run, `{"reason":"  `+strings.Repeat("é", 500)+`  "}`); code != http.StatusOK || out["status"] != "declined" || out["patch_run_id"] != run {
		t.Fatalf("decline: %d %v", code, out)
	}
	got := asBob.getRun(f.h, run)
	if got["status"] != "declined" || got["declined_by_username"] != bob || got["decline_reason"] != strings.Repeat("é", 500) || got["declined_at"] == "" || got["approval"] != nil {
		t.Fatalf("declined run: %v", got)
	}
	audits := auditEvents(t, d, auditEventPatchRunDeclined, run)
	if len(audits) != 1 || audits[0]["reason"] != strings.Repeat("é", 500) || audits[0]["requested_by"] != alice || audits[0]["requested_by_username"] != alice || audits[0]["host_id"] != host {
		t.Fatalf("audit: %v", audits)
	}

	if code, out := decline(asBob, run, `{"reason":"again"}`); code != http.StatusConflict || out["code"] != "not_awaiting_approval" {
		t.Fatalf("second decline: %d %v", code, out)
	}
	if code, _ := f.approve(d, run, bob); code == http.StatusOK {
		t.Fatal("a declined run was approved")
	}
	if status, _, _, _ := runStatus(t, d, run); status != "declined" {
		t.Fatalf("status after approve attempt: %s", status)
	}
	if n, err := store.NewPatchRunsStore(d).FailRunIfOpen(hostctx.WithDB(context.Background(), d), run, "late failure"); err != nil || n {
		t.Fatalf("a declined run was failed: %v %v", n, err)
	}
	if n, err := store.NewPatchRunsStore(d).Cancel(hostctx.WithDB(context.Background(), d), run, "late cancel"); err != nil || n != 0 {
		t.Fatalf("a declined run was cancelled: %v %v", n, err)
	}

	completed := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "completed", &alice, false, nil)
	if code, out := decline(asBob, completed, `{"reason":"x"}`); code != http.StatusConflict || out["code"] != "not_awaiting_approval" {
		t.Fatalf("declining a completed run: %d %v", code, out)
	}

	own := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	if code, out := decline(clarityCaller{t: t, d: d, role: "superadmin", user: alice}, own, `{"reason":"withdrawn"}`); code != http.StatusOK {
		t.Fatalf("the requester withdrawing their own run: %d %v", code, out)
	}
}

func TestDeclineRunRace(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	run := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	const n = 6
	codes := make([]int, n+1)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], _ = asBob.call(f.h.DeclineRun, http.MethodPost, "/patching/runs/"+run+"/decline", map[string]string{"id": run}, `{"reason":"no"}`)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		codes[n], _ = f.approve(d, run, bob)
	}()
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == http.StatusOK {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("exactly one decline or approval must win: %v", codes)
	}
	status, _, _, _ := runStatus(t, d, run)
	declines := len(auditEvents(t, d, auditEventPatchRunDeclined, run))
	if codes[n] == http.StatusOK {
		if status != "approved" || declines != 0 {
			t.Fatalf("approval won but status %s, %d decline audits", status, declines)
		}
	} else if status != "declined" || declines != 1 {
		t.Fatalf("a decline won but status %s, %d decline audits", status, declines)
	}
}

func TestRetryRun(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	retry := func(c clarityCaller, id string) (int, map[string]any) {
		return c.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+id+"/retry", map[string]string{"id": id}, "")
	}
	host := insertBulkTestHost(t, d, "apt")
	src := clarityRun(t, d, host, "patch_package", "failed", &alice, false, []string{"curl", "openssl"})

	code, out := retry(asBob, src)
	if code != http.StatusOK || out["retry_of"] != src || out["queued"] != true {
		t.Fatalf("retry: %d %v", code, out)
	}
	newID, _ := out["patch_run_id"].(string)
	var patchType, status string
	var by *string
	var names []byte
	if err := d.RawQueryRow(context.Background(), `SELECT patch_type, status, triggered_by_user_id, package_names FROM patch_runs WHERE id = $1`, newID).Scan(&patchType, &status, &by, &names); err != nil {
		t.Fatal(err)
	}
	if patchType != "patch_package" || status != "queued" || by == nil || *by != bob || string(names) != `["curl", "openssl"]` {
		t.Fatalf("retried run: %s %s %v %s", patchType, status, by, names)
	}
	if a := auditEvents(t, d, auditEventPatchRunRetried, newID); len(a) != 1 || a[0]["source_run_id"] != src {
		t.Fatalf("retry audit: %v", a)
	}
	if got := asBob.getRun(f.h, src)["retried_as_run_id"]; got != newID {
		t.Fatalf("source run retried_as_run_id = %v, want %s", got, newID)
	}
	if code, out := retry(asBob, src); code != http.StatusConflict || out["code"] != "already_retried" || out["patch_run_id"] != newID {
		t.Fatalf("retrying a run twice: %d %v", code, out)
	}
	other := clarityRun(t, d, host, "patch_all", "failed", &alice, false, nil)
	if code, out := retry(asBob, other); code != http.StatusConflict || out["error"] != activePatchRunMessage {
		t.Fatalf("retry while the host has an active run: %d %v", code, out)
	}
	if got := asBob.getRun(f.h, other)["retried_as_run_id"]; got != nil {
		t.Fatalf("a refused retry left a claim: %v", got)
	}

	completed := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "completed", &alice, false, nil)
	if code, out := retry(asBob, completed); code != http.StatusConflict || out["code"] != "not_retryable" {
		t.Fatalf("retrying a completed run: %d %v", code, out)
	}
	dry := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_package", "failed", &alice, true, []string{"curl"})
	if code, out := retry(asBob, dry); code != http.StatusBadRequest || out["code"] != "use_retry_validation" {
		t.Fatalf("retrying a dry run: %d %v", code, out)
	}

	strict := fourEyesDB(t, true, alice, bob)
	g := newFourEyesFixture(t, strict)
	strictSrc := clarityRun(t, strict, insertBulkTestHost(t, strict, "apt"), "patch_all", "timed_out", &alice, false, nil)
	code, out = clarityCaller{t: t, d: strict, role: "superadmin", user: bob}.call(g.h.RetryRun, http.MethodPost, "/patching/runs/"+strictSrc+"/retry", map[string]string{"id": strictSrc}, "")
	if code != http.StatusOK || out["status"] != "pending_approval" || out["four_eyes"] != fourEyesApprovalRequired {
		t.Fatalf("a retry under a four-eyes policy waits for someone else: %d %v", code, out)
	}
}

func TestRunApprovalView(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	clarityExec(t, d, `INSERT INTO role_permissions (id, role, can_view_hosts, updated_at) VALUES ($1, 'patch_viewer', true, NOW())`, uuid.NewString())
	host := insertBulkTestHost(t, d, "apt")
	run := clarityRun(t, d, host, "patch_all", "pending_approval", &alice, false, nil)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	viewer := clarityCaller{t: t, d: d, role: "patch_viewer", user: bob}

	want := func(who string, got any, can bool, reason any) {
		t.Helper()
		a, _ := got.(map[string]any)
		if a == nil || a["can_approve"] != can || a["reason"] != reason || a["second_person_required"] != true {
			t.Fatalf("%s: approval %v, want can_approve=%v reason=%v", who, got, can, reason)
		}
	}
	want("requester", asAlice.getRun(f.h, run)["approval"], false, "approver_is_requester")
	want("someone else", asBob.getRun(f.h, run)["approval"], true, nil)
	want("role without can_manage_patching", viewer.getRun(f.h, run)["approval"], false, "no_permission")

	code, list := asAlice.call(f.h.ListRuns, http.MethodGet, "/patching/runs", nil, "")
	rows, _ := list["runs"].([]any)
	if code != http.StatusOK || len(rows) != 1 {
		t.Fatalf("list: %d %v", code, list)
	}
	want("requester in the list", rows[0].(map[string]any)["approval"], false, "approver_is_requester")

	clarityExec(t, d, `UPDATE patch_runs SET dispatch_deadline = NOW() - INTERVAL '1 hour' WHERE id = $1`, run)
	want("window closed", asBob.getRun(f.h, run)["approval"], false, "window_closed")

	done := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "completed", &alice, false, nil)
	if a := asBob.getRun(f.h, done)["approval"]; a != nil {
		t.Fatalf("a completed run has no approval: %v", a)
	}
}

func TestListRunsStatusFilter(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	for _, s := range []string{"failed", "completed", "queued", "declined"} {
		clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", s, &alice, false, nil)
	}
	c := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	statuses := func(filter string) []string {
		t.Helper()
		code, out := c.call(f.h.ListRuns, http.MethodGet, "/patching/runs?sort_by=status&sort_dir=asc&status="+filter, nil, "")
		if code != http.StatusOK {
			t.Fatalf("list %q: %d %v", filter, code, out)
		}
		var got []string
		for _, r := range out["runs"].([]any) {
			got = append(got, r.(map[string]any)["status"].(string))
		}
		if p := out["pagination"].(map[string]any); int(p["total"].(float64)) != len(got) {
			t.Fatalf("list %q: total %v for %d rows", filter, p["total"], len(got))
		}
		return got
	}
	for filter, want := range map[string]string{
		"":                      "completed,declined,failed,queued",
		"failed,declined":       "declined,failed",
		"failed,%20declined":    "declined,failed",
		"active":                "queued",
		"active,failed":         "failed,queued",
		"failed,nonsense":       "failed",
		"nonsense":              "",
		"failed'%20OR%20'1'='1": "",
	} {
		if got := strings.Join(statuses(filter), ","); got != want {
			t.Fatalf("status=%s: got %q, want %q", filter, got, want)
		}
	}
}

func TestFailedAgentReportStoresCause(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, "never")
	body := `{"stage":"failed","error_message":"apt-get upgrade failed: exit status 100","output":"Reading package lists...\nE: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (unattended-upgr)\n"}`
	if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", body); code != http.StatusOK {
		t.Fatalf("output: %d", code)
	}
	var cause, evidence *string
	if err := f.d.RawQueryRow(f.ctx, `SELECT failure_cause, failure_evidence FROM patch_runs WHERE id = $1`, runID).Scan(&cause, &evidence); err != nil {
		t.Fatal(err)
	}
	wantEvidence := "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (unattended-upgr)"
	if cause == nil || *cause != "package_manager_locked" || evidence == nil || *evidence != wantEvidence {
		t.Fatalf("stored cause %v %v", cause, evidence)
	}
	clarityExec(t, f.d, `UPDATE patch_runs SET shell_output = 'No space left on device' WHERE id = $1`, runID)
	got := clarityCaller{t: t, d: f.d, role: "superadmin"}.getRun(f.h, runID)
	if fl, _ := got["failure"].(map[string]any); fl["cause"] != "package_manager_locked" || fl["evidence"] != wantEvidence {
		t.Fatalf("GetRun returns the stored cause: %v", got["failure"])
	}

	clarityExec(t, f.d, `UPDATE patch_runs SET failure_cause = 'unknown', failure_evidence = NULL, shell_output = 'E: Unable to locate package nosuch' WHERE id = $1`, runID)
	page := clarityCaller{t: t, d: f.d, role: "superadmin"}
	_, list := page.call(f.h.ListRuns, http.MethodGet, "/patching/runs?status=failed", nil, "")
	listed := list["runs"].([]any)[0].(map[string]any)["failure"].(map[string]any)
	if shown := page.getRun(f.h, runID)["failure"].(map[string]any); shown["cause"] != "unknown" || listed["cause"] != "unknown" {
		t.Fatalf("the page and the list show the stored cause: %v, %v", shown, listed)
	}

	old := f.runningRun(newAgentHost(t, f.d), "never")
	clarityExec(t, f.d, `UPDATE patch_runs SET status = 'timed_out', error_message = $2 WHERE id = $1`, old, store.WindowClosedMessage)
	if fl, _ := (clarityCaller{t: t, d: f.d, role: "superadmin"}).getRun(f.h, old)["failure"].(map[string]any); fl["cause"] != "window_closed" {
		t.Fatalf("a run without a stored cause is classified when read: %v", fl)
	}
	admin := clarityCaller{t: t, d: f.d, role: "superadmin"}
	if fl := admin.getRun(f.h, f.runningRun(newAgentHost(t, f.d), "never"))["failure"]; fl != nil {
		t.Fatalf("a running run has no failure: %v", fl)
	}
}

func TestRunFailedTextOfADryRun(t *testing.T) {
	if got := runFailedText("web-01", true); got != "The preview for web-01 failed. Nothing was installed." {
		t.Error(got)
	}
	if got := runFailedText("web-01", false); got != "Patch run failed on host web-01." {
		t.Error(got)
	}
}

func TestPreflight(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, true, alice)
	clarityExec(t, d, `UPDATE policies SET settings = settings || '{"reboot":{"reboot_policy":"if_required"}}'::jsonb WHERE is_default`)
	clarityExec(t, d, `INSERT INTO role_permissions (id, role, can_view_hosts, updated_at) VALUES ($1, 'patch_viewer', true, NOW())`, uuid.NewString())
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	clarityExec(t, d, `UPDATE hosts SET agent_permissions = '{"allow_reboot":true}' WHERE id = $1`, host)
	admin := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	preflight := func(c clarityCaller, hostID string) map[string]any {
		t.Helper()
		code, out := c.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id="+hostID, nil, "")
		if code != http.StatusOK {
			t.Fatalf("preflight: %d %v", code, out)
		}
		return out
	}

	out := preflight(admin, host)
	reboot := out["reboot"].(map[string]any)
	approval := out["approval"].(map[string]any)
	if out["can_patch"] != true || out["blocked"] != nil || out["active_run"] != nil || out["os_type"] != "Ubuntu" ||
		reboot["default_policy"] != "if_required" || reboot["source_policy_name"] != "Default" || reboot["can_reboot"] != true || reboot["host_allows"] != true ||
		approval["required"] != true || approval["policy_name"] != "Default" {
		t.Fatalf("preflight: %v", out)
	}
	if s := out["schedule"].(map[string]any); s["delayed"] != false || s["patch_delay_type"] != "immediate" {
		t.Fatalf("schedule: %v", s)
	}

	active := clarityRun(t, d, host, "patch_all", "queued", &alice, false, nil)
	out = preflight(admin, host)
	if ar, _ := out["active_run"].(map[string]any); ar["id"] != active || ar["status"] != "queued" || out["can_patch"] != false || out["blocked"].(map[string]any)["code"] != "active_run" {
		t.Fatalf("active run: %v", out)
	}
	if b := preflight(clarityCaller{t: t, d: d, role: "patch_viewer", user: alice}, host)["blocked"].(map[string]any); b["code"] != "no_permission" {
		t.Fatalf("viewer: %v", b)
	}

	locked := insertBulkTestHost(t, d, "apt")
	clarityExec(t, d, `UPDATE hosts SET agent_permissions = '{"allow_reboot":false}' WHERE id = $1`, locked)
	if r := preflight(admin, locked)["reboot"].(map[string]any); r["default_policy"] != "never" || r["host_allows"] != false || r["source_policy_name"] != nil {
		t.Fatalf("host that forbids reboots: %v", r)
	}
	if code, _ := admin.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id=x", nil, ""); code != http.StatusBadRequest {
		t.Fatalf("bad host id: %d", code)
	}
	if code, _ := admin.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id="+uuid.NewString(), nil, ""); code != http.StatusNotFound {
		t.Fatalf("unknown host: %d", code)
	}
}

func TestRetryRunRace(t *testing.T) {
	t.Run("second approver needed", func(t *testing.T) { retryRunRace(t, true) })
	t.Run("no second approver", func(t *testing.T) { retryRunRace(t, false) })
}

func retryRunRace(t *testing.T, mustDiffer bool) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, mustDiffer, alice, bob)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	src := clarityRun(t, d, host, "patch_all", "failed", &alice, false, nil)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	const n = 6
	codes := make([]int, n)
	outs := make([]map[string]any, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i], outs[i] = asBob.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+src+"/retry", map[string]string{"id": src}, "")
		}()
	}
	wg.Wait()
	var winner string
	for i, c := range codes {
		switch c {
		case http.StatusOK:
			if winner != "" {
				t.Fatalf("two retries won: %v", codes)
			}
			winner, _ = outs[i]["patch_run_id"].(string)
		case http.StatusConflict:
			if outs[i]["code"] != "already_retried" {
				t.Fatalf("loser: %v", outs[i])
			}
		default:
			t.Fatalf("unexpected status %d: %v", c, outs[i])
		}
	}
	if winner == "" {
		t.Fatalf("no retry won: %v", codes)
	}
	for i, c := range codes {
		if c == http.StatusConflict && outs[i]["patch_run_id"] != winner {
			t.Fatalf("loser %v does not name the winning run %s", outs[i], winner)
		}
	}
	var runs int
	if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id = $1 AND id <> $2`, host, src).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatalf("%d runs created by %d parallel retries, want 1", runs, n)
	}
}

func TestDeclineReasonIsCleaned(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	for _, tc := range []struct{ name, reason, want string }{
		{"NUL", "a\u0000b", "ab"},
		{"line breaks", "wait\r\nfor\n\tFriday", "wait for Friday"},
		{"bidi and zero-width", "ok\u202e\u200bay", "okay"},
		{"slack mention kept as text", "<!channel> look", "<!channel> look"},
		{"slack link kept as text", "<https://evil.example|Re-login>", "<https://evil.example|Re-login>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
			body, _ := json.Marshal(map[string]string{"reason": tc.reason})
			code, out := asBob.call(f.h.DeclineRun, http.MethodPost, "/patching/runs/"+run+"/decline", map[string]string{"id": run}, string(body))
			if code != http.StatusOK {
				t.Fatalf("decline: %d %v", code, out)
			}
			if got := asBob.getRun(f.h, run)["decline_reason"]; got != tc.want {
				t.Fatalf("stored reason %q, want %q", got, tc.want)
			}
		})
	}
	run := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	if code, out := asBob.call(f.h.DeclineRun, http.MethodPost, "/patching/runs/"+run+"/decline", map[string]string{"id": run}, `{"reason":"\u0000\u200b\n"}`); code != http.StatusBadRequest || out["code"] != "reason_required" {
		t.Fatalf("a reason that is only control characters: %d %v", code, out)
	}
}

type failingPolicies struct{}

func (failingPolicies) ForHost(context.Context, string) (*policy.Effective, error) {
	return nil, errors.New("policy store down")
}

func TestRunApprovalViewWhenThePolicyLookupFails(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	f.h.WithPolicies(failingPolicies{})
	run := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	a, _ := clarityCaller{t: t, d: d, role: "superadmin", user: bob}.getRun(f.h, run)["approval"].(map[string]any)
	if a == nil || a["can_approve"] != false || a["reason"] != "unknown" {
		t.Fatalf("approval when the policy lookup fails: %v", a)
	}
}

func TestRetryRunOnWindowsAndMacOSAndPolicyRuns(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	retry := func(id string) (int, map[string]any) {
		return asBob.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+id+"/retry", map[string]string{"id": id}, "")
	}
	newHost := func(osType, pm string) string {
		id := uuid.NewString()
		clarityExec(t, d, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, package_manager, agent_version, created_at, updated_at)
			VALUES ($1, $1, $2, '1', 'active', $1, $1, $3, '9.9.9', NOW(), NOW())`, id, osType, pm)
		return id
	}
	winPackage := func(host, name string, pending bool) {
		pkg := uuid.NewString()
		clarityExec(t, d, `INSERT INTO packages (id, name, updated_at) VALUES ($1, $2, NOW())`, pkg, name)
		clarityExec(t, d, `INSERT INTO host_packages (id, host_id, package_id, current_version, needs_update, wua_guid) VALUES ($1, $2, $3, '1', $4, $5)`,
			uuid.NewString(), host, pkg, pending, uuid.NewString())
	}

	win := newHost("Windows 11", "windows")
	winPackage(win, "KB1 update", false)
	winPackage(win, "KB2 update", true)
	partly := clarityRun(t, d, win, "patch_package", "failed", &alice, false, []string{"KB1 update", "KB2 update"})
	code, out := retry(partly)
	if code != http.StatusOK {
		t.Fatalf("retrying a partly installed Windows run: %d %v", code, out)
	}
	var names []byte
	if err := d.RawQueryRow(context.Background(), `SELECT package_names FROM patch_runs WHERE id = $1`, out["patch_run_id"]).Scan(&names); err != nil {
		t.Fatal(err)
	}
	if string(names) != `["KB2 update"]` {
		t.Fatalf("the Windows retry should install only what is still pending, got %s", names)
	}

	done := newHost("Windows 11", "windows")
	winPackage(done, "KB3 update", false)
	allIn := clarityRun(t, d, done, "patch_package", "failed", &alice, false, []string{"KB3 update"})
	if code, out := retry(allIn); code != http.StatusConflict || out["code"] != "nothing_to_install" {
		t.Fatalf("retrying a Windows run whose updates are all installed: %d %v", code, out)
	}

	prevMacOS := macOS
	macOS.Refusal = func(context.Context) map[string]any { return nil }
	t.Cleanup(func() { macOS = prevMacOS })
	mac := newHost("macOS", "macos")
	macSrc := uuid.NewString()
	if _, err := store.NewPatchRunsStore(d).CreateRun(hostctx.WithDB(context.Background(), d), macSrc, mac, macSrc, "patch_all", nil, nil, &alice, false, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: "failed", MacOSScope: []byte(`{"formulae":true,"casks":false,"app_store":false,"system_updates":true}`)}); err != nil {
		t.Fatal(err)
	}
	code, out = retry(macSrc)
	if code != http.StatusOK {
		t.Fatalf("retrying a macOS run: %d %v", code, out)
	}
	var scope []byte
	if err := d.RawQueryRow(context.Background(), `SELECT macos_scope FROM patch_runs WHERE id = $1`, out["patch_run_id"]).Scan(&scope); err != nil {
		t.Fatal(err)
	}
	var got map[string]bool
	if err := json.Unmarshal(scope, &got); err != nil || got["casks"] || got["app_store"] || !got["formulae"] || !got["system_updates"] {
		t.Fatalf("the macOS retry should keep the scope, got %s", scope)
	}

	policyRun := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "failed", nil, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET policy_snapshot = '{"source":"policy","policy_id":"p1","name":"Weekly"}'::jsonb WHERE id = $1`, policyRun)
	if code, out := retry(policyRun); code != http.StatusConflict || out["code"] != "policy_run" {
		t.Fatalf("retrying a policy run: %d %v", code, out)
	}
}

func TestRunGroupCountsMatchTheGroupFilter(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	for _, r := range []struct {
		status string
		dryRun bool
	}{
		{"completed", false}, {"cancelled", false}, {"skipped", false}, {"declined", false},
		{"declined", true}, {"approved", true}, {"dry_run_completed", true},
		{"failed", false}, {"failed", true}, {"timed_out", false},
		{"queued", false}, {"scheduled", false}, {"pending_approval", false}, {"validated", true},
	} {
		clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", r.status, &alice, r.dryRun, nil)
	}
	c := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	code, dash := c.call(f.h.Dashboard, http.MethodGet, "/patching/dashboard", nil, "")
	if code != http.StatusOK {
		t.Fatalf("dashboard: %d %v", code, dash)
	}
	counts, _ := dash["run_groups"].(map[string]any)
	for group, want := range map[string]int{"done": 7, "failed": 3, "running": 1, "scheduled": 1, "approval": 2} {
		code, out := c.call(f.h.ListRuns, http.MethodGet, "/patching/runs?status=group:"+group, nil, "")
		if code != http.StatusOK {
			t.Fatalf("list %s: %d %v", group, code, out)
		}
		listed := int(out["pagination"].(map[string]any)["total"].(float64))
		counted, _ := counts[group].(float64)
		if listed != want || int(counted) != want {
			t.Errorf("group %s: chip count %v, list total %d, want %d", group, counts[group], listed, want)
		}
	}
	if code, out := c.call(f.h.ListRuns, http.MethodGet, "/patching/runs?status=group:nope", nil, ""); code != http.StatusOK || len(out["runs"].([]any)) != 0 {
		t.Fatalf("unknown group: %d %v", code, out)
	}
}

func TestRetryOfARunDeletedMeanwhileIsNotFound(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	ctx := hostctx.WithDB(context.Background(), d)
	hostID := insertBulkTestHost(t, d, "apt")
	host, err := f.h.hosts.GetByID(ctx, hostID)
	if err != nil || host == nil {
		t.Fatalf("host: %v %v", host, err)
	}
	gone := uuid.NewString()
	_, e := f.h.createRun(ctx, host, &triggerBody{HostID: hostID, PatchType: "patch_all", retryOf: &gone}, nil, 0, runOrigin{by: &alice})
	if e == nil || e.Status != http.StatusNotFound || e.Body["code"] != nil {
		t.Fatalf("retry of a deleted run: %+v", e)
	}
	var runs int
	if err := d.RawQueryRow(ctx, `SELECT count(*) FROM patch_runs WHERE host_id = $1`, hostID).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 0 {
		t.Fatalf("%d runs left behind", runs)
	}
}

type onFirstPolicyRead struct {
	real effectivePolicies
	fn   func()
	once sync.Once
}

func (o *onFirstPolicyRead) ForHost(ctx context.Context, hostID string) (*policy.Effective, error) {
	o.once.Do(o.fn)
	return o.real.ForHost(ctx, hostID)
}

func TestRetryOfARunThatFinishedMeanwhileIsRefused(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	host := insertBulkTestHost(t, d, "apt")
	src := clarityRun(t, d, host, "patch_all", "timed_out", &alice, false, nil)
	f.h.WithPolicies(&onFirstPolicyRead{real: f.h.policies, fn: func() {
		clarityExec(t, d, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, src)
	}})

	code, out := asBob.call(f.h.RetryRun, http.MethodPost, "/patching/runs/"+src+"/retry", map[string]string{"id": src}, "")
	if code != http.StatusConflict || out["code"] != "not_retryable" {
		t.Fatalf("retry of a run that completed after it was read: %d %v", code, out)
	}
	if n := runCount(t, d, host); n != 1 {
		t.Fatalf("%d runs on the host, want only the source", n)
	}
	if got := asBob.getRun(f.h, src)["retried_as_run_id"]; got != nil {
		t.Fatalf("the refused retry left a claim: %v", got)
	}

	completed := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "completed", &alice, false, nil)
	_, err := store.NewPatchRunsStore(d).CreateRun(hostctx.WithDB(context.Background(), d), uuid.NewString(), host, uuid.NewString(), "patch_all", nil, nil, &bob, false, nil, nil, nil, nil,
		&store.CreateRunOpts{RetryOf: &completed})
	if !errors.Is(err, store.ErrRunNotRetryable) {
		t.Fatalf("store retry of a completed run: %v", err)
	}
}

func waitForRunWriteToBlock(t *testing.T, d *database.DB) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the run write never waited on the host delete")
}

func TestRunWritesWaitForAHostDeleteInsteadOfDeadlocking(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	ctx := hostctx.WithDB(context.Background(), d)
	runs := store.NewPatchRunsStore(d)

	for _, tc := range []struct {
		name   string
		status string
		write  func(host, src string) error
		want   error
	}{
		{"retry", "failed", func(host, src string) error {
			_, err := runs.CreateRun(ctx, uuid.NewString(), host, uuid.NewString(), "patch_all", nil, nil, &alice, false, nil, nil, nil, nil, &store.CreateRunOpts{RetryOf: &src})
			return err
		}, store.ErrRetrySourceNotFound},
		{"approve", "pending_approval", func(host, src string) error {
			return runs.ApproveAndCreateRun(ctx, src, &alice, uuid.NewString(), host, uuid.NewString(), "patch_all", nil, nil, &alice, nil, nil, nil, nil, nil)
		}, store.ErrPatchRunHostNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := insertBulkTestHost(t, d, "apt")
			src := clarityRun(t, d, host, "patch_all", tc.status, &alice, false, nil)
			del, err := d.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = del.Rollback(context.Background()) }()
			if _, err := del.Exec(context.Background(), `SELECT 1 FROM hosts WHERE id = $1 FOR UPDATE`, host); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- tc.write(host, src) }()
			waitForRunWriteToBlock(t, d)
			if _, err := del.Exec(context.Background(), `DELETE FROM hosts WHERE id = $1`, host); err != nil {
				t.Fatalf("host delete: %v", err)
			}
			if err := del.Commit(context.Background()); err != nil {
				t.Fatalf("host delete commit: %v", err)
			}
			if err := <-done; !errors.Is(err, tc.want) {
				t.Fatalf("run write after the host was deleted: %v, want %v", err, tc.want)
			}
		})
	}
}

func TestRetryWhoseRunCouldNotBeQueuedCanBeRetriedAgain(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	p := &hostctx.DBResolver{Default: d}
	h := NewPatchingHandler(store.NewPatchRunsStore(p), store.NewPatchPoliciesStore(p), store.NewPatchPolicyAssignmentsStore(p), store.NewPatchPolicyExclusionsStore(p),
		store.NewHostsStore(p), store.NewSettingsStore(p), &config.Config{}, client, inspector, nil, slog.Default()).
		WithPermissions(store.NewPermissionsStore(p)).WithAudit(store.NewAuditLogsStore(p)).WithPolicies(policy.NewResolver(store.NewPoliciesStore(p)))
	asBob := clarityCaller{t: t, d: d, role: "superadmin", user: bob}
	host := insertBulkTestHost(t, d, "apt")
	source := clarityRun(t, d, host, "patch_all", "failed", &alice, false, nil)
	call := func() (int, map[string]any) {
		return asBob.call(h.RetryRun, http.MethodPost, "/patching/runs/"+source+"/retry", map[string]string{"id": source}, "")
	}

	mr.Close()
	if code, out := call(); code != http.StatusInternalServerError {
		t.Fatalf("retry with the queue down: %d %v", code, out)
	}
	var orphan string
	var status string
	if err := d.RawQueryRow(context.Background(), `SELECT id, status FROM patch_runs WHERE host_id = $1 AND id <> $2`, host, source).Scan(&orphan, &status); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("orphaned retry status %s, want cancelled", status)
	}
	if got := asBob.getRun(h, source)["retried_as_run_id"]; got != nil {
		t.Fatalf("the source still points at the cancelled retry: %v", got)
	}

	if err := mr.Restart(); err != nil {
		t.Fatal(err)
	}
	code, out := call()
	if code != http.StatusOK || out["patch_run_id"] == orphan {
		t.Fatalf("second retry after the queue came back: %d %v", code, out)
	}
	if got := asBob.getRun(h, source)["retried_as_run_id"]; got != out["patch_run_id"] {
		t.Fatalf("source retried_as_run_id = %v, want %v", got, out["patch_run_id"])
	}
}

func TestFailedRunsWithoutAStoredCause(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	as := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	ctx := context.Background()
	host := insertBulkTestHost(t, d, "apt")
	legacy := clarityRun(t, d, host, "patch_all", "failed", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET shell_output = $2, error_message = 'exit status 100', failure_cause = NULL, failure_evidence = NULL,
		updated_at = '2026-01-02 03:04:05' WHERE id = $1`, legacy, "E: Could not get lock /var/lib/dpkg/lock-frontend\n"+strings.Repeat("Reading package lists...\n", 50))
	named := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "failed", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET error_message = 'E: You don''t have enough free space in /var/cache/apt/archives/.', failure_cause = NULL WHERE id = $1`, named)

	listed := func() map[string]any {
		t.Helper()
		code, out := as.call(f.h.ListRuns, http.MethodGet, "/patching/runs?status=failed", nil, "")
		if code != http.StatusOK {
			t.Fatalf("list: %d %v", code, out)
		}
		byID := map[string]any{}
		for _, r := range out["runs"].([]any) {
			m := r.(map[string]any)
			byID[m["id"].(string)] = m["failure"]
		}
		return byID
	}
	cause := func(v any) any {
		m, _ := v.(map[string]any)
		return m["cause"]
	}
	before := listed()
	if before[legacy] != nil || cause(before[named]) != "disk_full" {
		t.Fatalf("list before the sweep: legacy %v, named %v", before[legacy], before[named])
	}
	if got := cause(as.getRun(f.h, legacy)["failure"]); got != "package_manager_locked" {
		t.Fatalf("run page before the sweep: %v", got)
	}

	if n, err := store.BackfillFailureCauses(ctx, d.Queries, 10, 1<<20); err != nil || n != 2 {
		t.Fatalf("backfill: %d %v", n, err)
	}
	var storedCause, evidence, updated string
	if err := d.RawQueryRow(ctx, `SELECT failure_cause, failure_evidence, updated_at::text FROM patch_runs WHERE id = $1`, legacy).Scan(&storedCause, &evidence, &updated); err != nil {
		t.Fatal(err)
	}
	if storedCause != "package_manager_locked" || evidence != "E: Could not get lock /var/lib/dpkg/lock-frontend" || updated != "2026-01-02 03:04:05" {
		t.Fatalf("stored: %q %q, updated_at %s", storedCause, evidence, updated)
	}
	if after := listed(); cause(after[legacy]) != "package_manager_locked" || cause(after[named]) != "disk_full" {
		t.Fatalf("list after the sweep: %v", after)
	}
	if n, err := store.BackfillFailureCauses(ctx, d.Queries, 10, 1<<20); err != nil || n != 0 {
		t.Fatalf("second backfill: %d %v", n, err)
	}

	for range 2 {
		id := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "failed", &alice, false, nil)
		clarityExec(t, d, `UPDATE patch_runs SET shell_output = repeat('x', 1000), failure_cause = NULL WHERE id = $1`, id)
	}
	for i, want := range []int{1, 1, 0} {
		if n, err := store.BackfillFailureCauses(ctx, d.Queries, 10, 1500); err != nil || n != want {
			t.Fatalf("budgeted backfill %d: %d %v, want %d", i, n, err, want)
		}
	}
}

type countingPolicies struct {
	real                  *policy.Resolver
	fail                  bool
	single, batch, hostsN int
}

func (c *countingPolicies) ForHost(ctx context.Context, hostID string) (*policy.Effective, error) {
	c.single++
	return c.real.ForHost(ctx, hostID)
}

func (c *countingPolicies) ApproverMustDifferFor(ctx context.Context, hostIDs []string) (map[string]bool, error) {
	c.batch++
	c.hostsN += len(hostIDs)
	if c.fail {
		return nil, errors.New("policy store down")
	}
	return c.real.ApproverMustDifferFor(ctx, hostIDs)
}

func TestListRunsResolvesApprovalOncePerPage(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	counted := &countingPolicies{real: policy.NewResolver(store.NewPoliciesStore(d))}
	f.h.WithPolicies(counted)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	hosts := []string{insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")}
	mine := clarityRun(t, d, hosts[0], "patch_all", "pending_approval", &alice, false, nil)
	theirs := clarityRun(t, d, hosts[1], "patch_all", "pending_approval", &bob, false, nil)
	pinned := clarityRun(t, d, hosts[2], "patch_all", "pending_approval", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET approval_required_by_policy = true WHERE id = $1`, pinned)
	clarityExec(t, d, `UPDATE patch_runs SET approval_required_by_policy = false WHERE id <> $1`, pinned)
	clarityRun(t, d, hosts[1], "patch_all", "completed", &alice, false, nil)

	approvals := func() map[string]map[string]any {
		t.Helper()
		code, out := asAlice.call(f.h.ListRuns, http.MethodGet, "/patching/runs", nil, "")
		if code != http.StatusOK {
			t.Fatalf("list: %d %v", code, out)
		}
		got := map[string]map[string]any{}
		for _, r := range out["runs"].([]any) {
			m := r.(map[string]any)
			a, _ := m["approval"].(map[string]any)
			got[m["id"].(string)] = a
		}
		return got
	}
	got := approvals()
	if counted.single != 0 || counted.batch != 1 || counted.hostsN != 2 {
		t.Fatalf("policy reads for one page: %d single, %d batch over %d hosts", counted.single, counted.batch, counted.hostsN)
	}
	for id, want := range map[string]any{mine: "approver_is_requester", theirs: nil, pinned: "approver_is_requester"} {
		if got[id]["reason"] != want || got[id]["can_approve"] != (want == nil) {
			t.Errorf("run %s: %v, want reason %v", id, got[id], want)
		}
	}

	broken := insertBulkTestHost(t, d, "apt")
	clarityExec(t, d, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"approval":{"approver_must_differ":"yes"}}')`, broken)
	brokenRun := clarityRun(t, d, broken, "patch_all", "pending_approval", &bob, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET approval_required_by_policy = false WHERE id = $1`, brokenRun)
	got = approvals()
	if got[brokenRun]["reason"] != "unknown" || got[theirs]["can_approve"] != true || got[mine]["reason"] != "approver_is_requester" {
		t.Fatalf("one unreadable host policy marks only its own run unknown: %v", got)
	}
	if counted.single != 1 {
		t.Fatalf("only the unreadable host is resolved on its own: %d single reads", counted.single)
	}
	clarityExec(t, d, `DELETE FROM hosts WHERE id = $1`, broken)

	counted.fail = true
	for id, a := range approvals() {
		if want := map[string]any{mine: "unknown", theirs: "unknown", pinned: "approver_is_requester"}[id]; a != nil && a["reason"] != want {
			t.Errorf("run %s when the batch fails: %v, want reason %v", id, a, want)
		}
	}
}

func TestRunsNeedingYou(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	clarityExec(t, d, `INSERT INTO role_permissions (id, role, can_view_hosts, updated_at) VALUES ($1, 'patch_viewer', true, NOW())`, uuid.NewString())
	needs := func(c clarityCaller) map[string]any {
		t.Helper()
		code, out := c.call(f.h.RunsNeedingYou, http.MethodGet, "/patching/runs/needs-you", nil, "")
		if code != http.StatusOK {
			t.Fatalf("needs you: %d %v", code, out)
		}
		return out
	}
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	strictHost := insertBulkTestHost(t, d, "apt")
	clarityExec(t, d, `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"approval":{"approver_must_differ":true}}')`, strictHost)

	clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &bob, false, nil)
	clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "validated", nil, true, nil)
	clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	clarityRun(t, d, strictHost, "patch_all", "pending_approval", &alice, false, nil)
	pinned := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET approval_required_by_policy = true WHERE id = $1`, pinned)
	closed := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "pending_approval", &bob, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET dispatch_deadline = NOW() - INTERVAL '1 hour' WHERE id = $1`, closed)
	for _, st := range []string{"failed", "timed_out", "agent_disconnected", "cancelled", "completed"} {
		clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", st, &alice, false, nil)
	}
	old := clarityRun(t, d, insertBulkTestHost(t, d, "apt"), "patch_all", "failed", &alice, false, nil)
	clarityExec(t, d, `UPDATE patch_runs SET completed_at = NOW() - INTERVAL '2 days' WHERE id = $1`, old)

	if got := needs(asAlice); got["approve"] != float64(3) || got["failed"] != float64(3) {
		t.Fatalf("alice: %v, want 3 to approve (bob's, the unrequested dry run, her own on a host without four-eyes) and 3 failed", got)
	}
	code, list := asAlice.call(f.h.ListRuns, http.MethodGet, "/patching/runs?status=group:approval&limit=200", nil, "")
	listed := 0
	for _, r := range list["runs"].([]any) {
		if a, _ := r.(map[string]any)["approval"].(map[string]any); a != nil && a["can_approve"] == true {
			listed++
		}
	}
	if code != http.StatusOK || listed != 3 {
		t.Fatalf("the approval list shows %d runs alice can approve, the count says 3", listed)
	}
	if got := needs(clarityCaller{t: t, d: d, role: "patch_viewer", user: alice}); got["approve"] != float64(0) || got["failed"] != float64(3) {
		t.Fatalf("role without can_manage_patching: %v", got)
	}
}

func TestApprovalWhenTheRequesterIsTheOnlyApprover(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	clarityExec(t, d, `UPDATE role_permissions SET can_view_hosts = true, can_manage_patching = true, can_reboot_hosts = true WHERE role = 'superadmin'`)
	clarityExec(t, d, `INSERT INTO role_permissions (id, role, can_view_hosts, can_manage_patching, updated_at) VALUES ($1, 'approver', true, true, NOW())`, uuid.NewString())
	clarityExec(t, d, `UPDATE users SET role = 'superadmin' WHERE id = $1`, alice)
	clarityExec(t, d, `UPDATE users SET role = 'approver' WHERE id = $1`, bob)
	asAlice := clarityCaller{t: t, d: d, role: "superadmin", user: alice}
	approval := func(hostID string) map[string]any {
		t.Helper()
		code, out := asAlice.call(f.h.Preflight, http.MethodGet, "/patching/preflight?host_id="+hostID, nil, "")
		if code != http.StatusOK {
			t.Fatalf("preflight: %d %v", code, out)
		}
		return out["approval"].(map[string]any)
	}
	trigger := func(hostID, reboot string) map[string]any {
		t.Helper()
		code, out := asAlice.call(f.h.Trigger, http.MethodPost, "/patching/trigger", nil,
			`{"host_id":"`+hostID+`","patch_type":"patch_all","pending_approval":true,"reboot_policy":"`+reboot+`"}`)
		if code != http.StatusOK {
			t.Fatalf("trigger: %d %v", code, out)
		}
		return out
	}
	approvedBy := func(runID string) (status string, by *string) {
		t.Helper()
		if err := d.RawQueryRow(context.Background(), `SELECT status, approved_by_user_id FROM patch_runs WHERE id = $1`, runID).Scan(&status, &by); err != nil {
			t.Fatal(err)
		}
		return status, by
	}

	host := insertBulkTestHost(t, d, "apt")
	if a := approval(host); a["required"] != false || a["others_can_approve"] != true || a["others_can_approve_reboot"] != false {
		t.Fatalf("preflight with bob able to approve runs that do not reboot: %v", a)
	}
	out := trigger(host, "never")
	waiting, _ := out["patch_run_id"].(string)
	if out["pending_approval"] != true || out["self_approved"] != nil || out["four_eyes"] != nil {
		t.Fatalf("someone else can approve, so the run waits: %v", out)
	}
	if status, by := approvedBy(waiting); status != "pending_approval" || by != nil {
		t.Fatalf("waiting run: %s %v", status, by)
	}

	rebootHost := insertBulkTestHost(t, d, "apt")
	out = trigger(rebootHost, "always")
	selfID, _ := out["patch_run_id"].(string)
	if out["pending_approval"] != nil || out["queued"] != true || out["self_approved"] != true || !strings.HasPrefix(out["message"].(string), "No one else can approve this run") {
		t.Fatalf("no one else may approve a run that reboots, so it runs: %v", out)
	}
	if status, by := approvedBy(selfID); status != "queued" || by == nil || *by != alice {
		t.Fatalf("self-approved run: %s %v", status, by)
	}
	audits := auditEvents(t, d, auditEventPatchRunApproved, selfID)
	if len(audits) != 1 || audits[0]["reason"] != selfApprovedReason || audits[0]["self_approved"] != true || audits[0]["requested_by"] != alice || audits[0]["four_eyes"] != fourEyesNotRequired {
		t.Fatalf("self-approval audit: %v", audits)
	}
	var actor string
	var success bool
	if err := d.RawQueryRow(context.Background(), `SELECT user_id, success FROM audit_logs WHERE event = $1 AND details LIKE '%' || $2 || '%'`, auditEventPatchRunApproved, selfID).Scan(&actor, &success); err != nil {
		t.Fatal(err)
	}
	if actor != alice || !success {
		t.Fatalf("audit actor %s success %v", actor, success)
	}

	clarityExec(t, d, `UPDATE users SET is_active = false WHERE id = $1`, bob)
	quiet := insertBulkTestHost(t, d, "apt")
	if a := approval(quiet); a["others_can_approve"] != false || a["others_can_approve_reboot"] != false {
		t.Fatalf("preflight with bob deactivated: %v", a)
	}
	clarityExec(t, d, `UPDATE users SET is_active = true WHERE id = $1`, bob)
	if out := trigger(quiet, "never"); out["pending_approval"] != true || out["self_approved"] != nil {
		t.Fatalf("bob was reactivated after the preflight, so the server makes the run wait: %v", out)
	}

	clarityExec(t, d, `UPDATE policies SET settings = settings || '{"approval":{"approver_must_differ":true}}'::jsonb WHERE is_default`)
	clarityExec(t, d, `UPDATE users SET is_active = false WHERE id = $1`, bob)
	strict := insertBulkTestHost(t, d, "apt")
	if a := approval(strict); a["required"] != true {
		t.Fatalf("four-eyes preflight: %v", a)
	}
	out = trigger(strict, "never")
	if out["pending_approval"] != true || out["four_eyes"] != fourEyesApprovalRequired || out["self_approved"] != nil {
		t.Fatalf("four-eyes still waits for another person, even with no one else to approve: %v", out)
	}
	clarityExec(t, d, `UPDATE policies SET settings = settings - 'approval' WHERE is_default`)

	bulkHosts := []string{insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")}
	code, bulk := asAlice.call(f.h.TriggerBulk, http.MethodPost, "/patching/trigger/bulk", nil,
		`{"host_ids":["`+bulkHosts[0]+`","`+bulkHosts[1]+`"],"patch_type":"patch_all","pending_approval":true}`)
	created, _ := bulk["created"].([]any)
	if code != http.StatusOK || len(created) != 2 {
		t.Fatalf("bulk: %d %v", code, bulk)
	}
	for _, c := range created {
		if row := c.(map[string]any); row["self_approved"] != true || row["status"] != "queued" {
			t.Fatalf("bulk row: %v", row)
		}
	}
}

func TestSelfApprovedRunThatCouldNotBeQueued(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	clarityExec(t, d, `UPDATE role_permissions SET can_view_hosts = true, can_manage_patching = true WHERE role = 'superadmin'`)
	clarityExec(t, d, `INSERT INTO role_permissions (id, role, can_view_hosts, updated_at) VALUES ($1, 'patch_viewer', true, NOW())`, uuid.NewString())
	clarityExec(t, d, `UPDATE users SET role = 'superadmin' WHERE id = $1`, alice)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	p := &hostctx.DBResolver{Default: d}
	h := NewPatchingHandler(store.NewPatchRunsStore(p), store.NewPatchPoliciesStore(p), store.NewPatchPolicyAssignmentsStore(p), store.NewPatchPolicyExclusionsStore(p),
		store.NewHostsStore(p), store.NewSettingsStore(p), &config.Config{}, client, inspector, nil, slog.Default()).
		WithPermissions(store.NewPermissionsStore(p)).WithAudit(store.NewAuditLogsStore(p)).WithPolicies(policy.NewResolver(store.NewPoliciesStore(p)))
	host := insertBulkTestHost(t, d, "apt")

	code, out := clarityCaller{t: t, d: d, role: "patch_viewer", user: alice}.call(h.Preflight, http.MethodGet, "/patching/preflight?host_id="+host, nil, "")
	if a, _ := out["approval"].(map[string]any); code != http.StatusOK || a["others_can_approve"] != nil || a["others_can_approve_reboot"] != nil {
		t.Fatalf("a role that cannot patch is not told who else could approve: %d %v", code, out)
	}

	mr.Close()
	code, out = clarityCaller{t: t, d: d, role: "superadmin", user: alice}.call(h.Trigger, http.MethodPost, "/patching/trigger", nil,
		`{"host_id":"`+host+`","patch_type":"patch_all","pending_approval":true}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("trigger with the queue down: %d %v", code, out)
	}
	var runID, status string
	if err := d.RawQueryRow(context.Background(), `SELECT id, status FROM patch_runs WHERE host_id = $1`, host).Scan(&runID, &status); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" {
		t.Fatalf("unqueued run status %s", status)
	}
	rows, err := d.Raw(context.Background(), `SELECT success, details FROM audit_logs WHERE event = $1 AND details LIKE '%' || $2 || '%' ORDER BY created_at, success DESC`, auditEventPatchRunApproved, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var success bool
		var details string
		if err := rows.Scan(&success, &details); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal([]byte(details), &m)
		got = append(got, fmt.Sprintf("%v %v %v", success, m["reason"], m["run_outcome"]))
	}
	if strings.Join(got, "; ") != "true only_approver <nil>; false only_approver cancelled" {
		t.Fatalf("audit rows: %v", got)
	}
}

func TestRunsNotAskedForDirectlyAreNeverApprovedByTheirRequester(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	ctx := hostctx.WithDB(context.Background(), d)
	hostID := insertBulkTestHost(t, d, "apt")
	host, err := f.h.hosts.GetByID(ctx, hostID)
	if err != nil || host == nil {
		t.Fatalf("host: %v %v", host, err)
	}
	out, e := f.h.createRun(ctx, host, &triggerBody{HostID: hostID, PatchType: "patch_all", PendingApproval: true, RebootPolicy: "never"}, nil, 0, runOrigin{by: &alice})
	if e != nil || !out.PendingApproval || out.SelfApproved || out.Status != "pending_approval" {
		t.Fatalf("a run started by a policy, rollout or MCP with approve_first waits: %+v %+v", out, e)
	}
}
