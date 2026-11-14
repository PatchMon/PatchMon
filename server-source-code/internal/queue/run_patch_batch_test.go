package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestRunPatchWaitsForABatchSlot(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	batchID := uuid.NewString()
	if err := runs.CreateBatch(ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	var hostIDs, runIDs []string
	for range 2 {
		hostID, runID := uuid.NewString(), uuid.NewString()
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{BatchID: &batchID}); err != nil {
			t.Fatal(err)
		}
		hostIDs, runIDs = append(hostIDs, hostID), append(runIDs, runID)
	}
	var first bool
	if err := runs.Disrupt(ctx, hostIDs[0], func(tx store.DisruptionTx) error {
		var err error
		first, err = tx.ClaimRun(ctx, runIDs[0], &batchID)
		return err
	}); err != nil || !first {
		t.Fatalf("claim first = %v %v", first, err)
	}

	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	reg := agentregistry.New()
	reg.Register(hostIDs[1], false, "")

	h := NewRunPatchHandler(reg, runs, nil, client, slog.Default())
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostIDs[1], ApiID: hostIDs[1], PatchRunID: runIDs[1], PatchType: "patch_all"})
	if err := h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	run, err := runs.GetByID(ctx, runIDs[1])
	if err != nil || run.Status != "queued" {
		t.Fatalf("run at the batch limit = %+v %v, want still queued", run, err)
	}
	info, err := inspector.GetTaskInfo(QueuePatching, RunPatchRetryTaskIDs(runIDs[1])[0])
	if err != nil || info.State != asynq.TaskStateScheduled {
		t.Fatalf("batch retry = %+v %v, want a scheduled retry", info, err)
	}
}

func TestRunPatchWaitsWhileTheHostReboots(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	hostID, runID := uuid.NewString(), uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `INSERT INTO host_reboots (id, host_id, status, source, sent_at) VALUES ($1, $2, 'rebooting', 'manual', NOW())`, uuid.NewString(), hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client := asynq.NewClient(opt)
	inspector := asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	reg := agentregistry.New()
	reg.Register(hostID, false, "")

	h := NewRunPatchHandler(reg, runs, nil, client, slog.Default())
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	if run, err := runs.GetByID(ctx, runID); err != nil || run.Status != "queued" {
		t.Fatalf("run during a reboot = %+v %v, want still queued", run, err)
	}
	if _, err := inspector.GetTaskInfo(QueuePatching, RunPatchRetryTaskIDs(runID)[0]); err != nil {
		t.Fatalf("no held-back retry: %v", err)
	}
}
