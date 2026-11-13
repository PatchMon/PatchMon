package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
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
	if rows := auditRows(t, on, same); len(rows) != 1 || rows[0]["success"] != false || rows[0]["four_eyes"] != "refused" {
		t.Fatalf("the refusal is audited: %+v", rows)
	}
	if code, body := f.approve(on, same, bob); code != http.StatusOK {
		t.Fatalf("someone else approving: %d %s", code, body)
	}
	if rows := auditRows(t, on, same); len(rows) != 2 || rows[1]["success"] != true || rows[1]["four_eyes"] != "passed" || rows[1]["requested_by"] != alice {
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
