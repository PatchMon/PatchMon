package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type fourEyesFixture struct {
	t *testing.T
	h *PatchingHandler
}

func newFourEyesFixture(t *testing.T, defaultDB *database.DB) *fourEyesFixture {
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	p := &hostctx.DBResolver{Default: defaultDB}
	h := NewPatchingHandler(store.NewPatchRunsStore(p), store.NewPatchPoliciesStore(p), store.NewPatchPolicyAssignmentsStore(p), store.NewPatchPolicyExclusionsStore(p),
		store.NewHostsStore(p), store.NewSettingsStore(p), &config.Config{}, client, inspector, nil, slog.Default()).
		WithPermissions(store.NewPermissionsStore(p)).WithAudit(store.NewAuditLogsStore(p)).WithPolicies(policy.NewResolver(store.NewPoliciesStore(p)))
	return &fourEyesFixture{t: t, h: h}
}

func fourEyesDB(t *testing.T, mustDiffer bool, users ...string) *database.DB {
	t.Helper()
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	for _, u := range users {
		if _, err := d.Exec(ctx, `INSERT INTO users (id, username, email, role, updated_at) VALUES ($1, $1, $1 || '@example.test', 'admin', NOW())`, u); err != nil {
			t.Fatal(err)
		}
	}
	if mustDiffer {
		if _, err := d.Exec(ctx, `UPDATE policies SET settings = settings || '{"approval":{"approver_must_differ":true}}'::jsonb WHERE is_default`); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func (f *fourEyesFixture) run(d *database.DB, hostID string, requester *string) string {
	f.t.Helper()
	id := uuid.NewString()
	if _, err := store.NewPatchRunsStore(d).CreateRun(hostctx.WithDB(context.Background(), d), id, hostID, id, "patch_all", nil, nil, requester, false, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: "pending_approval"}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *fourEyesFixture) approve(d *database.DB, runID, user string) (int, string) {
	f.t.Helper()
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), d), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, user)
	rec := httptest.NewRecorder()
	f.h.ApproveRun(rec, httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/approve", nil).WithContext(ctx))
	return rec.Code, rec.Body.String()
}

func auditRows(t *testing.T, d *database.DB, runID string) []map[string]any {
	t.Helper()
	rows, err := d.Raw(context.Background(), `SELECT details, success FROM audit_logs WHERE event = 'patch_run_approved' AND details LIKE '%' || $1 || '%' ORDER BY created_at`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var details string
		var success bool
		if err := rows.Scan(&details, &success); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		_ = json.Unmarshal([]byte(details), &m)
		m["success"] = success
		out = append(out, m)
	}
	return out
}

func TestFourEyesApproval(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	on := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, on)
	host := insertBulkTestHost(t, on, "apt")

	same := f.run(on, host, &alice)
	if code, body := f.approve(on, same, alice); code != http.StatusForbidden || !strings.Contains(body, `"code":"approver_is_requester"`) {
		t.Fatalf("the requester approving their own run: %d %s", code, body)
	}
	if rows := auditRows(t, on, same); len(rows) != 1 || rows[0]["success"] != false || rows[0]["four_eyes"] != "refused" ||
		rows[0]["policy_id"] != nil || rows[0]["four_eyes_policy_id"] != "policy-default" || rows[0]["four_eyes_policy_name"] != "Default" {
		t.Fatalf("the refusal is audited: %+v", rows)
	}
	if code, body := f.approve(on, same, bob); code != http.StatusOK || !strings.Contains(body, `"four_eyes":"passed"`) {
		t.Fatalf("someone else approving: %d %s", code, body)
	}
	if rows := auditRows(t, on, same); len(rows) != 2 || rows[1]["success"] != true || rows[1]["four_eyes"] != "passed" || rows[1]["requested_by"] != alice ||
		rows[1]["policy_id"] != "policy-default" || rows[1]["policy_name"] != "Default" || rows[1]["four_eyes_policy_id"] != "policy-default" {
		t.Fatalf("the approval records the check: %+v", rows)
	}

	host2 := insertBulkTestHost(t, on, "apt")
	policyRun, err := f.h.CreatePolicyRun(hostctx.WithDB(context.Background(), on), policysched.Run{HostID: host2, PolicyID: "policy-default", PolicyName: "Default", Trigger: "on_available", RebootPolicy: "never", PendingApproval: true})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := f.approve(on, policyRun, alice); code != http.StatusOK {
		t.Fatalf("a run nobody requested can be approved by anyone: %d %s", code, body)
	}
	if rows := auditRows(t, on, policyRun); len(rows) != 1 || rows[0]["four_eyes"] != "no_human_requester" {
		t.Fatalf("policy run audit: %+v", rows)
	}

	var bulk []string
	for _, requester := range []string{alice, bob, alice} {
		bulk = append(bulk, f.run(on, insertBulkTestHost(t, on, "apt"), &requester))
	}
	var codes []int
	for _, id := range bulk {
		code, _ := f.approve(on, id, alice)
		codes = append(codes, code)
	}
	if codes[0] != http.StatusForbidden || codes[1] != http.StatusOK || codes[2] != http.StatusForbidden {
		t.Fatalf("approving a selection checks each run: %v", codes)
	}

	off := fourEyesDB(t, false, alice)
	g := newFourEyesFixture(t, off)
	own := g.run(off, insertBulkTestHost(t, off, "apt"), &alice)
	if code, body := g.approve(off, own, alice); code != http.StatusOK {
		t.Fatalf("with the setting off the requester may approve: %d %s", code, body)
	}
	if rows := auditRows(t, off, own); len(rows) != 1 || rows[0]["four_eyes"] != "not_required" {
		t.Fatalf("audit with the setting off: %+v", rows)
	}
}

func TestFourEyesFollowsTheRequestsContext(t *testing.T) {
	alice := uuid.NewString()
	strict := fourEyesDB(t, true, alice)
	relaxed := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, relaxed)
	hostStrict := insertBulkTestHost(t, strict, "apt")
	strictRun := f.run(strict, hostStrict, &alice)
	if code, body := f.approve(strict, strictRun, alice); code != http.StatusForbidden {
		t.Fatalf("the strict context's policy applies to its own runs: %d %s", code, body)
	}
	hostRelaxed := insertBulkTestHost(t, relaxed, "apt")
	relaxedRun := f.run(relaxed, hostRelaxed, &alice)
	if code, body := f.approve(relaxed, relaxedRun, alice); code != http.StatusOK {
		t.Fatalf("another context's policy must not apply: %d %s", code, body)
	}
}

func fourEyesCtx(d *database.DB, user string, params map[string]string) context.Context {
	rc := chi.NewRouteContext()
	for k, v := range params {
		rc.URLParams.Add(k, v)
	}
	return context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), d), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, user)
}

func runStatus(t *testing.T, d *database.DB, id string) (string, *bool, *string, *string) {
	t.Helper()
	var status string
	var pinned *bool
	var snapID, snapName *string
	if err := d.RawQueryRow(context.Background(), `SELECT status, approval_required_by_policy, requested_by_user_id_snapshot, requested_by_username_snapshot FROM patch_runs WHERE id = $1`, id).
		Scan(&status, &pinned, &snapID, &snapName); err != nil {
		t.Fatal(err)
	}
	return status, pinned, snapID, snapName
}

func TestAFourEyesHostNeverPatchesWithoutApproval(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, true, alice)
	f := newFourEyesFixture(t, d)
	trigger := func(body map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		f.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
		if rec.Code != http.StatusOK {
			t.Fatalf("trigger %v: %d %s", body, rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	for _, extra := range []map[string]any{{}, {"schedule_override": "immediate"}} {
		body := map[string]any{"host_id": insertBulkTestHost(t, d, "apt"), "patch_type": "patch_all"}
		for k, v := range extra {
			body[k] = v
		}
		out := trigger(body)
		id, _ := out["patch_run_id"].(string)
		status, pinned, snapID, snapName := runStatus(t, d, id)
		if status != "pending_approval" || out["four_eyes"] != "approval_required" || out["status"] != "pending_approval" || out["queued"] != false {
			t.Fatalf("%v: run %s, response %v", extra, status, out)
		}
		if pinned == nil || !*pinned || snapID == nil || *snapID != alice || snapName == nil || *snapName != alice {
			t.Fatalf("the requirement and requester are pinned on the run: %v %v %v", pinned, snapID, snapName)
		}
		if code, _ := f.approve(d, id, alice); code != http.StatusForbidden {
			t.Fatalf("the requester still cannot approve it: %d", code)
		}
	}
	dry := trigger(map[string]any{"host_id": insertBulkTestHost(t, d, "apt"), "patch_type": "patch_package", "package_name": "openssl", "dry_run": true})
	if dryID, _ := dry["patch_run_id"].(string); dry["four_eyes"] != nil {
		t.Fatalf("a dry run is unchanged: %v", dry)
	} else if status, pinned, _, _ := runStatus(t, d, dryID); status != "pending_validation" || pinned == nil || !*pinned {
		t.Fatalf("dry run %s pinned %v", status, pinned)
	}

	hosts := []string{insertBulkTestHost(t, d, "apt"), insertBulkTestHost(t, d, "apt")}
	b, _ := json.Marshal(map[string]any{"host_ids": hosts, "patch_type": "patch_all", "schedule_override": "immediate"})
	rec := httptest.NewRecorder()
	f.h.TriggerBulk(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger/bulk", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
	var bulk struct {
		Created []map[string]string `json:"created"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &bulk) != nil || len(bulk.Created) != 2 {
		t.Fatalf("bulk: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range bulk.Created {
		if status, _, _, _ := runStatus(t, d, c["patch_run_id"]); status != "pending_approval" || c["four_eyes"] != "approval_required" || c["status"] != "pending_approval" {
			t.Errorf("bulk run %v is %s", c, status)
		}
	}

	off := fourEyesDB(t, false, alice)
	g := newFourEyesFixture(t, off)
	b, _ = json.Marshal(map[string]any{"host_id": insertBulkTestHost(t, off, "apt"), "patch_type": "patch_all"})
	rec = httptest.NewRecorder()
	g.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(off, alice, nil)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued":true`) || strings.Contains(rec.Body.String(), "four_eyes") {
		t.Fatalf("without four-eyes a trigger queues as before: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLooseningFourEyesNeverReachesARunInFlight(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, true, alice)
	f := newFourEyesFixture(t, d)
	p := &hostctx.DBResolver{Default: d}
	ph := NewPoliciesHandler(store.NewPoliciesStore(p), policy.NewResolver(store.NewPoliciesStore(p)), store.NewAuditLogsStore(p)).WithPermissions(store.NewPermissionsStore(p))
	host := insertBulkTestHost(t, d, "apt")
	b, _ := json.Marshal(map[string]any{"host_id": host, "patch_type": "patch_all"})
	rec := httptest.NewRecorder()
	f.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	run, _ := out["patch_run_id"].(string)

	rec = httptest.NewRecorder()
	ph.PutOverride(rec, httptest.NewRequest(http.MethodPut, "/hosts/"+host+"/policy-override", strings.NewReader(`{"settings":{"version":1,"approval":{"approver_must_differ":false}}}`)).
		WithContext(fourEyesCtx(d, alice, map[string]string{"hostId": host})))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"override_cannot_loosen_approval"`) {
		t.Fatalf("an override turning four-eyes off: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	ph.PutOverride(rec, httptest.NewRequest(http.MethodPut, "/hosts/"+host+"/policy-override", strings.NewReader(`{"settings":{"version":1,"approval":{"approver_must_differ":true}}}`)).
		WithContext(fourEyesCtx(d, alice, map[string]string{"hostId": host})))
	if rec.Code != http.StatusOK {
		t.Fatalf("an override may tighten: %d %s", rec.Code, rec.Body.String())
	}

	if _, err := d.Exec(context.Background(), `UPDATE policies SET settings = settings || '{"approval":{"approver_must_differ":false}}'::jsonb WHERE is_default`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(context.Background(), `DELETE FROM host_policy_overrides WHERE host_id = $1`, host); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.approve(d, run, alice); code != http.StatusForbidden {
		t.Fatalf("turning four-eyes off later must not let the requester approve a run already waiting: %d", code)
	}
}

func TestADeletedRequesterIsStillTheRequester(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	run := f.run(d, insertBulkTestHost(t, d, "apt"), &alice)
	if _, err := d.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, alice); err != nil {
		t.Fatal(err)
	}
	if code, body := f.approve(d, run, bob); code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, body)
	}
	if rows := auditRows(t, d, run); len(rows) != 1 || rows[0]["four_eyes"] != "passed" || rows[0]["requested_by"] != alice {
		t.Fatalf("the snapshot keeps the run human-requested: %+v", rows)
	}
}

func TestParallelApprovalsCreateOneRunApprovedByTheSecondUser(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, true, alice, bob)
	f := newFourEyesFixture(t, d)
	run := f.run(d, insertBulkTestHost(t, d, "apt"), &alice)
	var wg sync.WaitGroup
	for i := range 20 {
		u := alice
		if i%2 == 1 {
			u = bob
		}
		wg.Go(func() { f.approve(d, run, u) })
	}
	wg.Wait()
	var created int
	var approvedBy *string
	if err := d.RawQueryRow(context.Background(), `SELECT (SELECT count(*) FROM patch_runs WHERE validation_run_id = $1), approved_by_user_id FROM patch_runs WHERE id = $1`, run).Scan(&created, &approvedBy); err != nil {
		t.Fatal(err)
	}
	if created != 1 || approvedBy == nil || *approvedBy != bob {
		t.Fatalf("created %d, approved by %v", created, approvedBy)
	}
	if n := len(auditRows(t, d, run)); n < 1 {
		t.Fatal("no audit")
	}
}

func TestAnUnreadableOverrideFailsClosed(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, true, alice)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	run := f.run(d, host, &alice)
	if _, err := d.Exec(context.Background(), `INSERT INTO host_policy_overrides (host_id, settings) VALUES ($1, '{"version":1,"approval":{"approver_must_differ":"no"}}')`, host); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.approve(d, run, alice); code == http.StatusOK {
		t.Fatal("an override that does not parse must not let the requester approve")
	}
}

func TestMovingTheHostOutOfAFourEyesGroupKeepsItsRunPinned(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO host_groups (id, name, updated_at) VALUES ('strict', 'strict', NOW())`,
		`INSERT INTO host_group_memberships (id, host_id, host_group_id) VALUES ('m', '` + host + `', 'strict')`,
		`INSERT INTO policies (id, name, settings) VALUES ('p-strict', 'strict', '{"version":1,"approval":{"approver_must_differ":true}}')`,
		`INSERT INTO policy_assignments (policy_id, target_type, target_id) VALUES ('p-strict', 'group', 'strict')`,
	} {
		if _, err := d.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(map[string]any{"host_id": host, "patch_type": "patch_all"})
	rec := httptest.NewRecorder()
	f.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	run, _ := out["patch_run_id"].(string)
	if out["four_eyes"] != "approval_required" {
		t.Fatalf("trigger in the strict group: %s", rec.Body.String())
	}
	if _, err := d.Exec(ctx, `DELETE FROM host_group_memberships WHERE host_id = $1`, host); err != nil {
		t.Fatal(err)
	}
	if code, _ := f.approve(d, run, alice); code != http.StatusForbidden {
		t.Fatalf("leaving the group must not let the requester approve: %d", code)
	}
}

func TestRunPolicyID(t *testing.T) {
	legacy := "legacy"
	if got := runPolicyID(&db.GetPatchRunByIDRow{PolicySnapshot: []byte(`{"source":"policy","policy_id":"p1"}`), PolicyID: &legacy}); got == nil || *got != "p1" {
		t.Errorf("a host policy run: %v", got)
	}
	if got := runPolicyID(&db.GetPatchRunByIDRow{PolicySnapshot: []byte(`{"name":"x"}`), PolicyID: &legacy}); got == nil || *got != "legacy" {
		t.Errorf("a legacy patch policy run: %v", got)
	}
	if got := runPolicyID(&db.GetPatchRunByIDRow{}); got != nil {
		t.Errorf("no policy: %v", *got)
	}
}
