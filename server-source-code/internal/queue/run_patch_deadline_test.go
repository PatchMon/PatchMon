package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

type deadlineFixture struct {
	t    *testing.T
	d    *database.DB
	ctx  context.Context
	runs *store.PatchRunsStore
	reg  *agentregistry.Registry
	h    *RunPatchHandler
}

func newDeadlineFixture(t *testing.T) *deadlineFixture {
	d := pgtest.Open(t)
	mr := miniredis.RunT(t)
	client := asynq.NewClient(asynq.RedisClientOpt{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	reg := agentregistry.New()
	return &deadlineFixture{t: t, d: d, ctx: hostctx.WithDB(context.Background(), d), runs: runs, reg: reg,
		h: NewRunPatchHandler(reg, runs, nil, client, slog.Default())}
}

func (f *deadlineFixture) run(batchID *string, deadline *time.Time) (string, string) {
	f.t.Helper()
	hostID, runID := uuid.NewString(), uuid.NewString()
	if _, err := f.d.Exec(f.ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.runs.CreateRun(f.ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{BatchID: batchID, DispatchDeadline: deadline}); err != nil {
		f.t.Fatal(err)
	}
	return hostID, runID
}

func (f *deadlineFixture) process(hostID, runID string) {
	f.t.Helper()
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := f.h.ProcessTask(f.ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		f.t.Fatal(err)
	}
}

func (f *deadlineFixture) status(runID string) (string, string) {
	f.t.Helper()
	run, err := f.runs.GetByID(f.ctx, runID)
	if err != nil || run == nil {
		f.t.Fatalf("run %s: %v", runID, err)
	}
	msg := ""
	if run.ErrorMessage != nil {
		msg = *run.ErrorMessage
	}
	return run.Status, msg
}

func (f *deadlineFixture) closeWindow(runID string) {
	f.t.Helper()
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET dispatch_deadline = LOCALTIMESTAMP - INTERVAL '1 minute' WHERE id = $1`, runID); err != nil {
		f.t.Fatal(err)
	}
}

func TestTheWindowClosesOnARunHeldByAFullBatch(t *testing.T) {
	f := newDeadlineFixture(t)
	batchID := uuid.NewString()
	if err := f.runs.CreateBatch(f.ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	firstHost, firstRun := f.run(&batchID, &later)
	if err := f.runs.Disrupt(f.ctx, firstHost, func(tx store.DisruptionTx) error {
		_, err := tx.ClaimRun(f.ctx, firstRun, &batchID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	hostID, runID := f.run(&batchID, &later)
	f.reg.Register(hostID, false, "")
	f.process(hostID, runID)
	if st, _ := f.status(runID); st != "queued" {
		t.Fatalf("held run: %s", st)
	}
	f.closeWindow(runID)
	if err := f.h.waitToDisrupt(f.ctx, RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PolicyBatch: true}, batchFullReason); err != nil {
		t.Fatal(err)
	}
	if st, msg := f.status(runID); st != "timed_out" || msg != store.WindowClosedMessage {
		t.Errorf("held past the deadline: %s %q", st, msg)
	}
	f.closeWindow(firstRun)
	f.process(firstHost, firstRun)
	if st, _ := f.status(firstRun); st != "running" {
		t.Errorf("a run that has started must be left alone: %s", st)
	}
}

func TestTheWindowClosesOnARunForAnOfflineHost(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	hostID, runID := f.run(nil, &later)
	f.process(hostID, runID)
	if st, _ := f.status(runID); st != "queued" {
		t.Fatalf("offline run before the deadline: %s", st)
	}
	f.closeWindow(runID)
	f.process(hostID, runID)
	if st, msg := f.status(runID); st != "timed_out" || msg != store.WindowClosedMessage {
		t.Errorf("offline past the deadline: %s %q", st, msg)
	}

	manualHost, manualRun := f.run(nil, nil)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET created_at = NOW() - INTERVAL '3 hours' WHERE id = $1`, manualRun); err != nil {
		t.Fatal(err)
	}
	f.process(manualHost, manualRun)
	if st, _ := f.status(manualRun); st != "queued" {
		t.Errorf("a manual run has no deadline: %s", st)
	}
}

func TestTheCleanupSweepClosesWindowsItMisses(t *testing.T) {
	f := newDeadlineFixture(t)
	later := time.Now().Add(time.Hour)
	_, runID := f.run(nil, &later)
	_, started := f.run(nil, &later)
	_, manual := f.run(nil, nil)
	f.closeWindow(runID)
	f.closeWindow(started)
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'running', started_at = NOW() WHERE id = $1`, started); err != nil {
		t.Fatal(err)
	}
	if err := NewPatchRunCleanupHandler(f.d, nil, slog.Default(), nil).cleanupDB(f.ctx, f.d, 30, ""); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{runID: "timed_out", started: "running", manual: "queued"} {
		if st, _ := f.status(id); st != want {
			t.Errorf("run %s: %s, want %s", id, st, want)
		}
	}
}
