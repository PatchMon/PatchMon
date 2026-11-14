package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

const turnFourEyesOn = `UPDATE policies SET settings = settings || '{"approval":{"approver_must_differ":true}}'::jsonb WHERE is_default`

// flipAfterFirstRead turns four-eyes on right after the handler's first policy read, inside the window
// between deciding a run's approval and writing it.
type flipAfterFirstRead struct {
	t    *testing.T
	d    *database.DB
	real effectivePolicies
	once sync.Once
}

func (f *flipAfterFirstRead) ForHost(ctx context.Context, hostID string) (*policy.Effective, error) {
	eff, err := f.real.ForHost(ctx, hostID)
	f.once.Do(func() {
		if _, err := f.d.Exec(context.Background(), turnFourEyesOn); err != nil {
			f.t.Error(err)
		}
	})
	return eff, err
}

func runCount(t *testing.T, d *database.DB, hostID string) int {
	t.Helper()
	var n int
	if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id = $1`, hostID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestFourEyesTurnedOnMidTriggerRefusesTheRun(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	f.h.WithPolicies(&flipAfterFirstRead{t: t, d: d, real: f.h.policies})
	host := insertBulkTestHost(t, d, "apt")
	b, _ := json.Marshal(map[string]any{"host_id": host, "patch_type": "patch_all", "schedule_override": "immediate"})
	rec := httptest.NewRecorder()
	f.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"approval_rule_changed"`) {
		t.Fatalf("trigger while four-eyes was turned on: %d %s", rec.Code, rec.Body.String())
	}
	if n := runCount(t, d, host); n != 0 {
		t.Fatalf("%d runs were created without waiting for approval", n)
	}
}

func TestFourEyesTurnedOnMidApprovalRefusesTheRequester(t *testing.T) {
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	run := f.run(d, host, &alice)
	f.h.WithPolicies(&flipAfterFirstRead{t: t, d: d, real: f.h.policies})
	if code, body := f.approve(d, run, alice); code != http.StatusConflict || !strings.Contains(body, `"code":"approval_rule_changed"`) {
		t.Fatalf("requester approving while four-eyes was turned on: %d %s", code, body)
	}
	if status, _, _, _ := runStatus(t, d, run); status != "pending_approval" {
		t.Fatalf("run is %s, want pending_approval", status)
	}
	if code, body := f.approve(d, run, alice); code != http.StatusForbidden {
		t.Fatalf("requester retrying under four-eyes: %d %s", code, body)
	}
}

func TestRunCreationWaitsForAnInFlightPolicyWrite(t *testing.T) {
	ctx := context.Background()
	alice := uuid.NewString()
	d := fourEyesDB(t, false, alice)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")

	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('policies_write'))`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, turnFourEyesOn); err != nil {
		t.Fatal(err)
	}
	got := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		b, _ := json.Marshal(map[string]any{"host_id": host, "patch_type": "patch_all", "schedule_override": "immediate"})
		rec := httptest.NewRecorder()
		f.h.Trigger(rec, httptest.NewRequest(http.MethodPost, "/patching/trigger", strings.NewReader(string(b))).WithContext(fourEyesCtx(d, alice, nil)))
		got <- rec
	}()
	waitForAdvisoryWaiter(t, tx)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	rec := <-got
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"approval_rule_changed"`) {
		t.Fatalf("trigger racing a policy write: %d %s", rec.Code, rec.Body.String())
	}
	if n := runCount(t, d, host); n != 0 {
		t.Fatalf("%d runs were created", n)
	}
}
