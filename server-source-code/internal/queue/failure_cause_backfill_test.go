package queue

import (
	"context"
	"log/slog"
	"testing"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

func TestCleanupStoresTheCauseOfEarlierFailedRuns(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	hostID := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Debian', '12', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if _, err := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d}).CreateRun(ctx, id, hostID, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&store.CreateRunOpts{InitialStatus: "failed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET shell_output = 'E: dpkg was interrupted, you must manually run ''dpkg --configure -a''', failure_cause = NULL WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if err := NewPatchRunCleanupHandler(d, nil, slog.Default(), func() int { return 30 }).cleanupDB(ctx, d, 30, ""); err != nil {
		t.Fatal(err)
	}
	var cause string
	if err := d.RawQueryRow(ctx, `SELECT COALESCE(failure_cause, '') FROM patch_runs WHERE id = $1`, id).Scan(&cause); err != nil {
		t.Fatal(err)
	}
	if cause != "dpkg_interrupted" {
		t.Fatalf("cause after the sweep: %q", cause)
	}
}
