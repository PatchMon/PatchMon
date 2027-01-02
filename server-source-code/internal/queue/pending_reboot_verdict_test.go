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

func TestCleanupRecordsFalseWhenNoPostPatchReport(t *testing.T) {
	d := pgtest.Open(t)
	ctx := hostctx.WithDB(context.Background(), d)
	runs := store.NewPatchRunsStore(&hostctx.DBResolver{Default: d})
	hostID := uuid.NewString()
	if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Debian', '12', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
		t.Fatal(err)
	}
	newRun := func(completedAgo string) string {
		id := uuid.NewString()
		if _, err := runs.CreateRun(ctx, id, hostID, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
			&store.CreateRunOpts{InitialStatus: "completed", RebootPolicy: store.RebootPolicyIfRequired}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE patch_runs SET completed_at = NOW() - $2::interval, reboot_required = NULL WHERE id = $1`, id, completedAgo); err != nil {
			t.Fatal(err)
		}
		return id
	}
	stale, fresh := newRun("11 minutes"), newRun("2 minutes")

	h := NewPatchRunCleanupHandler(d, nil, slog.Default(), func() int { return 30 })
	if err := h.cleanupDB(ctx, d, 30, ""); err != nil {
		t.Fatal(err)
	}
	verdict := func(id string) *bool {
		run, err := runs.GetByID(ctx, id)
		if err != nil || run == nil {
			t.Fatalf("run %s: %v", id, err)
		}
		return run.RebootRequired
	}
	if v := verdict(stale); v == nil || *v {
		t.Fatalf("no report within 10 minutes must record false, got %v", v)
	}
	if v := verdict(fresh); v != nil {
		t.Fatalf("a run still inside the 10 minute window must stay pending, got %v", *v)
	}
	var reboots int
	if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM host_reboots WHERE host_id = $1`, hostID).Scan(&reboots); err != nil || reboots != 0 {
		t.Fatalf("the sweep must not queue a reboot: %d %v", reboots, err)
	}
}
