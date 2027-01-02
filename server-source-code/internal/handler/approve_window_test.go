package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func approveWith(h *PatchingHandler, d *database.DB, runID, user, body string) (int, string) {
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	ctx := context.WithValue(context.WithValue(context.WithValue(hostctx.WithDB(context.Background(), d), chi.RouteCtxKey, rc), middleware.UserRoleKey, "superadmin"), middleware.UserIDKey, user)
	rec := httptest.NewRecorder()
	h.ApproveRun(rec, httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/approve", strings.NewReader(body)).WithContext(ctx))
	return rec.Code, rec.Body.String()
}

func pendingRunWithDeadline(t *testing.T, d *database.DB, host, requester string, deadline time.Time, snapshot []byte) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := store.NewPatchRunsStore(d).CreateRun(hostctx.WithDB(context.Background(), d), id, host, id, "patch_all", nil, nil, &requester, false, nil, nil, nil, snapshot,
		&store.CreateRunOpts{InitialStatus: "pending_approval", DispatchDeadline: &deadline}); err != nil {
		t.Fatal(err)
	}
	return id
}

func countRuns(t *testing.T, d *database.DB, host string) int {
	t.Helper()
	var n int
	if err := d.RawQueryRow(context.Background(), `SELECT count(*) FROM patch_runs WHERE host_id=$1`, host).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestApproveRefusesARunThePatchDelayWouldStartAfterItsWindow(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	ctx := context.Background()
	timingAssign(t, d, timingPolicy(t, d, "Two hours later", 500, `{"patch_delay_type":"delayed","delay_minutes":120}`), "host", host)
	run := pendingRunWithDeadline(t, d, host, alice, time.Now().Add(30*time.Minute), nil)
	before := countRuns(t, d, host)
	code, body := approveWith(f.h, d, run, bob, `{}`)
	if code != http.StatusConflict || !strings.Contains(body, `"code":"window_ends_first"`) || !strings.Contains(body, "Immediate") {
		t.Fatalf("approval past the window: %d %s", code, body)
	}
	if n := countRuns(t, d, host); n != before {
		t.Fatalf("a refused approval created a run: %d -> %d", before, n)
	}
	var status string
	if err := d.RawQueryRow(ctx, `SELECT status FROM patch_runs WHERE id=$1`, run).Scan(&status); err != nil || status != "pending_approval" {
		t.Fatalf("refused run status %q %v", status, err)
	}
	if code, body := approveWith(f.h, d, run, bob, `{"schedule_override":"immediate"}`); code != http.StatusOK {
		t.Fatalf("immediate approval inside the window: %d %s", code, body)
	}
}

func TestApproveAfterTheWindowSaysWhetherTheRunComesBack(t *testing.T) {
	alice, bob := uuid.NewString(), uuid.NewString()
	d := fourEyesDB(t, false, alice, bob)
	f := newFourEyesFixture(t, d)
	host := insertBulkTestHost(t, d, "apt")
	past := time.Now().Add(-time.Minute)
	manual := pendingRunWithDeadline(t, d, host, alice, past, nil)
	if code, body := approveWith(f.h, d, manual, bob, `{}`); code != http.StatusConflict || !strings.Contains(body, "not retried") || strings.Contains(body, "next window") {
		t.Fatalf("closed window on a one-off run: %d %s", code, body)
	}
	other := insertBulkTestHost(t, d, "apt")
	fromPolicy := pendingRunWithDeadline(t, d, other, alice, past, []byte(`{"source":"policy"}`))
	if code, body := approveWith(f.h, d, fromPolicy, bob, `{}`); code != http.StatusConflict || !strings.Contains(body, "next window") {
		t.Fatalf("closed window on a policy run: %d %s", code, body)
	}
}

func TestLateRefusalNamesAFixedTimeInItsZone(t *testing.T) {
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Skip(err)
	}
	w := &selectedWindow{policyName: "Night shift", loc: loc, end: time.Date(2026, 7, 1, 2, 0, 0, 0, time.UTC)}
	msg := w.lateRefusal(time.Date(2026, 7, 1, 3, 0, 0, 0, time.UTC), []byte(`{"name":"Early","patch_delay_type":"fixed_time","fixed_time_utc":"04:00","schedule_timezone":"Europe/London","timing_source":{"kind":"group","policy_id":"p1","policy_name":"Early"}}`))
	if !strings.Contains(msg, "a fixed time of 04:00 (Europe/London)") || strings.Contains(msg, "UTC") || !strings.Contains(msg, "Policy that sets it: Early") || !strings.Contains(msg, "window: Night shift") {
		t.Fatalf("message: %s", msg)
	}
	if msg = w.lateRefusal(time.Now(), []byte(`{"name":"Early","patch_delay_type":"delayed","delay_minutes":90,"timing_source":{"kind":"host"}}`)); !strings.Contains(msg, "a delay of 90 minutes") || !strings.Contains(msg, "set on the host itself") || strings.Contains(msg, "Early") {
		t.Fatalf("message for a host's own setting: %s", msg)
	}
}
