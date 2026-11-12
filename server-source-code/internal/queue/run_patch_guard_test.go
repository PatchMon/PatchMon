package queue

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func TestRunPatchRefusedByTheLicenceAtDispatch(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	hostID, runID := uuid.NewString(), uuid.NewString()
	tx, err := d.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'macOS', '15', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, created_at, updated_at)
		VALUES ($1, $2, $1, 'patch_all', 'queued', NOW(), NOW())`, runID, hostID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	var guarded string
	h := NewRunPatchHandler(nil, runs, nil, nil, slog.Default()).WithGuard(func(_ context.Context, id string) string {
		guarded = id
		return "Refused by the licence: macOS agents need a licence with the macOS module"
	})
	payload, _ := json.Marshal(RunPatchPayload{HostID: hostID, ApiID: hostID, PatchRunID: runID, PatchType: "patch_all"})
	if err := h.ProcessTask(ctx, asynq.NewTask(TypeRunPatch, payload)); err != nil {
		t.Fatal(err)
	}
	run, err := runs.GetByID(ctx, runID)
	if err != nil || run == nil {
		t.Fatalf("run %v %v", run, err)
	}
	if guarded != hostID || run.Status != "cancelled" || run.ErrorMessage == nil || *run.ErrorMessage == "" {
		t.Fatalf("guarded=%q status=%s error=%v", guarded, run.Status, run.ErrorMessage)
	}
}
