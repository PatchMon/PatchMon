package handler

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type postPatchFixture struct {
	t       *testing.T
	d       *database.DB
	ctx     context.Context
	runs    *store.PatchRunsStore
	reboots *store.HostRebootsStore
	h       *PatchingHandler
	install *InstallHandler
}

func newPostPatchFixture(t *testing.T) *postPatchFixture {
	d := pgtest.OpenEmpty(t)
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	runs := store.NewPatchRunsStore(d)
	reboots := store.NewHostRebootsStore(d)
	hosts := store.NewHostsStore(d)
	rh := NewHostRebootsHandler(reboots, hosts, client, nil, slog.Default()).WithAgents(&fakeRebootAgents{connected: true})
	h := NewPatchingHandler(runs, store.NewPatchPoliciesStore(d), store.NewPatchPolicyAssignmentsStore(d), store.NewPatchPolicyExclusionsStore(d),
		hosts, store.NewSettingsStore(d), &config.Config{}, client, inspector, nil, slog.Default()).WithReboots(rh)
	install := NewInstallHandler(hosts, store.NewSettingsStore(d), nil, store.NewReportStore(d), slog.Default()).WithReboots(rh).WithPostPatch(h)
	return &postPatchFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d), runs: runs, reboots: reboots, h: h, install: install}
}

func (f *postPatchFixture) report(hostID string, needsReboot bool) {
	f.t.Helper()
	f.reportCollectedOver(hostID, needsReboot, 0)
}

func (f *postPatchFixture) reportCollectedOver(hostID string, needsReboot bool, seconds float64) {
	f.t.Helper()
	f.reportWith(hostID, needsReboot, seconds, "")
}

func (f *postPatchFixture) reportWith(hostID string, needsReboot bool, seconds float64, extra string) {
	f.t.Helper()
	body := `{"packages":[{"name":"linux-image-amd64","currentVersion":"6.1.0-54"}],"repositories":[],"osType":"debian","osVersion":"12",` +
		`"hostname":"deb-01","agentVersion":"2.2.0","executionTime":` + strconv.FormatFloat(seconds, 'f', -1, 64) +
		`,"needsReboot":` + strconv.FormatBool(needsReboot) + extra + `}`
	r := httptest.NewRequest(http.MethodPost, "/api/v1/hosts/update", strings.NewReader(body)).WithContext(f.ctx)
	r.Header.Set("X-API-ID", hostID)
	r.Header.Set("X-API-KEY", hostID)
	rec := httptest.NewRecorder()
	f.install.ServeUpdate(rec, r)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
}

func (f *postPatchFixture) runningRun(hostID, policy string) string {
	f.t.Helper()
	id := uuid.NewString()
	if _, err := f.runs.CreateRun(f.ctx, id, hostID, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: "running", RebootPolicy: policy}); err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *postPatchFixture) complete(hostID, runID, body string) {
	f.t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/patching/runs/"+runID+"/output", bytes.NewReader([]byte(body)))
	r.Header.Set("X-API-ID", hostID)
	r.Header.Set("X-API-KEY", hostID)
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", runID)
	r = r.WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc))
	rec := httptest.NewRecorder()
	f.h.ServePatchOutput(rec, r)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("output: %d %s", rec.Code, rec.Body.String())
	}
}

func (f *postPatchFixture) verdict(runID string) *bool {
	f.t.Helper()
	run, err := f.runs.GetByID(f.ctx, runID)
	if err != nil || run == nil {
		f.t.Fatalf("run %s: %v", runID, err)
	}
	return run.RebootRequired
}

func (f *postPatchFixture) rebootRows(hostID string) int {
	f.t.Helper()
	rows, err := f.reboots.ListForHost(f.ctx, hostID, 5)
	if err != nil {
		f.t.Fatal(err)
	}
	return len(rows)
}

func TestPostPatchReportSuppliesMissingVerdict(t *testing.T) {
	for _, tc := range []struct {
		name        string
		needsReboot bool
		wantRows    int
	}{
		{"report needs a reboot", true, 1},
		{"report needs no reboot", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPostPatchFixture(t)
			hostID := newAgentHost(t, f.d)
			runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
			f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
			if v := f.verdict(runID); v != nil {
				t.Fatalf("an if_required run without a verdict must wait for the report, got %v", *v)
			}
			if n := f.rebootRows(hostID); n != 0 {
				t.Fatalf("no reboot before the report, got %d", n)
			}

			f.report(hostID, tc.needsReboot)
			if v := f.verdict(runID); v == nil || *v != tc.needsReboot {
				t.Fatalf("verdict %v, want %v", v, tc.needsReboot)
			}
			if n := f.rebootRows(hostID); n != tc.wantRows {
				t.Fatalf("reboot rows %d, want %d", n, tc.wantRows)
			}

			f.report(hostID, !tc.needsReboot)
			if v := f.verdict(runID); v == nil || *v != tc.needsReboot {
				t.Fatalf("a second report must not change the verdict, got %v", v)
			}
			if n := f.rebootRows(hostID); n != tc.wantRows {
				t.Fatalf("a second report must not add a reboot, got %d", n)
			}
		})
	}
}

func TestPatchRunVerdictRecordedAtCompletion(t *testing.T) {
	f := newPostPatchFixture(t)

	sent := newAgentHost(t, f.d)
	runID := f.runningRun(sent, store.RebootPolicyIfRequired)
	f.complete(sent, runID, `{"stage":"completed","output":"done","reboot_required":true}`)
	if v := f.verdict(runID); v == nil || !*v {
		t.Fatalf("agent verdict true: got %v", v)
	}
	if n := f.rebootRows(sent); n != 1 {
		t.Fatalf("agent verdict true must queue a reboot, got %d", n)
	}

	for _, policy := range []string{store.RebootPolicyNever, store.RebootPolicyAlways} {
		hostID := newAgentHost(t, f.d)
		runID := f.runningRun(hostID, policy)
		f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
		if v := f.verdict(runID); v == nil || *v {
			t.Fatalf("%s without a verdict must record false, got %v", policy, v)
		}
	}
}

func TestBatchCountsPendingVerdictAsOpen(t *testing.T) {
	f := newPostPatchFixture(t)
	batchID := uuid.NewString()
	if err := f.runs.CreateBatch(f.ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET batch_id = $2 WHERE id = $1`, runID, batchID); err != nil {
		t.Fatal(err)
	}
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
	n, err := f.d.Queries.CountBatchDisruptions(f.ctx, &batchID)
	if err != nil || n != 1 {
		t.Fatalf("pending verdict must hold the batch slot: %d %v", n, err)
	}
	if open, err := f.runs.BatchHasOpenWork(f.ctx, batchID); err != nil || !open {
		t.Fatalf("pending verdict must keep the batch open: %v %v", open, err)
	}
	f.report(hostID, false)
	n, err = f.d.Queries.CountBatchDisruptions(f.ctx, &batchID)
	if err != nil || n != 0 {
		t.Fatalf("resolved verdict must free the slot: %d %v", n, err)
	}
}

func TestReportCollectedBeforeCompletionIsNotThePostPatchReport(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)

	f.reportCollectedOver(hostID, false, 30)
	if v := f.verdict(runID); v != nil {
		t.Fatalf("a report collected before the run completed must be ignored, got %v", *v)
	}
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID == nil || *host.AwaitingPostPatchReportRunID != runID {
		t.Fatalf("the run must still await its post-patch report, got %v", host.AwaitingPostPatchReportRunID)
	}

	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET completed_at = NOW() - INTERVAL '5 seconds' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	f.reportCollectedOver(hostID, true, 2)
	if v := f.verdict(runID); v == nil || !*v {
		t.Fatalf("the real post-patch report must decide, got %v", v)
	}
	if n := f.rebootRows(hostID); n != 1 {
		t.Fatalf("reboot rows %d, want 1", n)
	}
}

func TestFirstReportAfterAgentUpgradeUsesItsPermissions(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := insertBulkTestHost(t, f.d, "apt")
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)

	f.reportWith(hostID, true, 0, `,"host_permissions":{"mode":"full","allow_reboot":true}`)
	rows, err := f.reboots.ListForHost(f.ctx, hostID, 5)
	if err != nil || len(rows) != 1 {
		t.Fatalf("reboot rows %+v %v", rows, err)
	}
	if rows[0].Status != store.RebootStatusQueued {
		t.Fatalf("the permissions in this report must allow the reboot, got %s %v", rows[0].Status, rows[0].ErrorMessage)
	}
}

func TestPartialReportLeavesTheVerdictToAFullReport(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)

	if _, err := f.d.Exec(f.ctx, `UPDATE hosts SET needs_reboot = true WHERE id = $1`, hostID); err != nil {
		t.Fatal(err)
	}
	f.reportWith(hostID, true, 0, `,"sections":["packages"]`)
	if v := f.verdict(runID); v != nil {
		t.Fatalf("a partial report must not decide the verdict, got %v", *v)
	}
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID == nil || *host.AwaitingPostPatchReportRunID != runID {
		t.Fatalf("the run must still await a full report, got %v", host.AwaitingPostPatchReportRunID)
	}
	if n := f.rebootRows(hostID); n != 0 {
		t.Fatalf("reboot rows %d after a partial report", n)
	}

	f.report(hostID, false)
	if v := f.verdict(runID); v == nil || *v {
		t.Fatalf("the full report must decide, got %v", v)
	}
	if n := f.rebootRows(hostID); n != 0 {
		t.Fatalf("reboot rows %d, want 0", n)
	}
}

func TestKeepAwaitingSkipsARunAlreadyResolved(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
	f.report(hostID, false)
	if v := f.verdict(runID); v == nil || *v {
		t.Fatalf("verdict %v, want false", v)
	}
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID != nil {
		t.Fatalf("the full report must clear the marker, got %v", *host.AwaitingPostPatchReportRunID)
	}

	f.h.keepAwaitingPostPatchReport(f.ctx, hostID, runID)
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID != nil {
		t.Fatalf("a resolved run's marker must not come back, got %v", *host.AwaitingPostPatchReportRunID)
	}
}

func TestKeepAwaitingNeverReplacesAnotherRunsMarker(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	runA := f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runA, `{"stage":"completed","output":"done"}`)
	runB := uuid.NewString()
	if _, err := f.runs.CreateRun(f.ctx, runB, hostID, runB, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: "completed", RebootPolicy: store.RebootPolicyIfRequired}); err != nil {
		t.Fatal(err)
	}
	hosts := store.NewHostsStore(f.d)
	if err := hosts.SetAwaitingPostPatchReport(f.ctx, hostID, &runB); err != nil {
		t.Fatal(err)
	}

	f.h.keepAwaitingPostPatchReport(f.ctx, hostID, runA)
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID == nil || *host.AwaitingPostPatchReportRunID != runB {
		t.Fatalf("run B's marker was replaced: %v", host.AwaitingPostPatchReportRunID)
	}

	if err := hosts.SetAwaitingPostPatchReport(f.ctx, hostID, nil); err != nil {
		t.Fatal(err)
	}
	f.h.keepAwaitingPostPatchReport(f.ctx, hostID, runA)
	if host := mustHost(t, f.d, hostID); host.AwaitingPostPatchReportRunID == nil || *host.AwaitingPostPatchReportRunID != runA {
		t.Fatalf("a cleared marker must be restored for run A, got %v", host.AwaitingPostPatchReportRunID)
	}
}

func TestALateReportBlockedByANewerRolloutRunIsAcknowledged(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	snap := `{"source":"policy","policy_id":"p","rollout_id":"ro1"}`
	old, retry := uuid.NewString(), uuid.NewString()
	for id, status := range map[string]string{old: "agent_disconnected", retry: "queued"} {
		if _, err := f.d.Exec(f.ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, policy_snapshot, updated_at) VALUES ($1, $2, $1, 'patch_all', $3, $4::jsonb, NOW())`, id, hostID, status, snap); err != nil {
			t.Fatal(err)
		}
	}
	f.complete(hostID, old, `{"stage":"completed","output":"late"}`)
	run, err := f.runs.GetByID(f.ctx, retry)
	if err != nil || run == nil || run.Status != "queued" {
		t.Errorf("the newer run is unaffected: %+v %v", run, err)
	}
}

func TestAgentStartedStagePublishesTheStartedEvent(t *testing.T) {
	f := newPostPatchFixture(t)
	hub := patchstream.NewHub()
	f.h.SetStreamDependencies(hub, nil)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	events, unsubscribe := hub.Subscribe(runID)
	defer unsubscribe()
	f.complete(hostID, runID, `{"stage":"started"}`)
	select {
	case ev := <-events:
		if ev.Type != patchstream.EventStarted {
			t.Fatalf("event = %v, want started", ev.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the agent's started stage published no started event")
	}
}

func TestStartedOnlyPublishesForTheFirstRealStart(t *testing.T) {
	f := newPostPatchFixture(t)
	hub := patchstream.NewHub()
	f.h.SetStreamDependencies(hub, nil)
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
	events, unsubscribe := hub.Subscribe(runID)
	defer unsubscribe()
	f.complete(hostID, runID, `{"stage":"started"}`)
	<-events
	f.complete(hostID, runID, `{"stage":"started"}`)

	otherHost := newAgentHost(t, f.d)
	cancelled := f.runningRun(otherHost, store.RebootPolicyIfRequired)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'cancelled' WHERE id = $1`, cancelled); err != nil {
		t.Fatal(err)
	}
	late, unsubscribeLate := hub.Subscribe(cancelled)
	defer unsubscribeLate()
	f.complete(otherHost, cancelled, `{"stage":"started"}`)

	select {
	case ev := <-events:
		t.Fatalf("a repeated started report published %v", ev.Type)
	case ev := <-late:
		t.Fatalf("a started report on a cancelled run published %v", ev.Type)
	case <-time.After(time.Second):
	}
	var status string
	if err := f.d.RawQueryRow(f.ctx, `SELECT status FROM patch_runs WHERE id = $1`, cancelled).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("cancelled run status = %q %v", status, err)
	}
}
