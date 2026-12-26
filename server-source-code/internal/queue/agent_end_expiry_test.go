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

func TestCleanupStopsWaitingForAnAgentThatNeverReportsTheEnd(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := hostctx.WithDB(context.Background(), d)
	runs, reboots := store.NewPatchRunsStore(d), store.NewHostRebootsStore(d)
	run := func(age, leave string) (hostID, runID string) {
		hostID, runID = uuid.NewString(), uuid.NewString()
		if _, err := d.Exec(ctx, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
			VALUES ($1, $1, 'Debian', '12', 'active', $1, $1, NOW(), NOW())`, hostID); err != nil {
			t.Fatal(err)
		}
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "running"}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(ctx, `UPDATE patch_runs SET started_at = NOW() - $2::interval, updated_at = NOW() - $2::interval WHERE id = $1`, runID, age); err != nil {
			t.Fatal(err)
		}
		var n int64
		var err error
		switch leave {
		case "cancelled":
			n, err = runs.Cancel(ctx, runID, "Cancelled by user")
		case "agent_disconnected":
			n, err = runs.MarkRunsAgentDisconnected(ctx, hostID, "gone")
		default:
			n = 1
		}
		if err != nil || n != 1 {
			t.Fatalf("%s: %d %v", leave, n, err)
		}
		return hostID, runID
	}
	type want struct {
		hostID, runID string
		waiting       bool
	}
	cases := map[string]want{}
	add := func(name, age, leave string, waiting bool) {
		h, r := run(age, leave)
		cases[name] = want{h, r, waiting}
	}
	add("cancelled 5 hours in", "5 hours", "cancelled", true)
	add("cancelled, started over 6 hours ago", "6 hours 1 minute", "cancelled", false)
	add("disconnected 5 hours in", "5 hours", "agent_disconnected", true)
	add("disconnected, started over 6 hours ago", "6 hours 1 minute", "agent_disconnected", false)
	add("silent for over 30 minutes", "31 minutes", "", true)
	add("silent, started over 6 hours ago", "6 hours 1 minute", "", false)

	if err := NewPatchRunCleanupHandler(d, nil, slog.Default(), func() int { return 30 }).cleanupDB(ctx, d, 30, ""); err != nil {
		t.Fatal(err)
	}
	for name, c := range cases {
		var flag bool
		if err := d.RawQueryRow(ctx, `SELECT agent_end_pending FROM patch_runs WHERE id = $1`, c.runID).Scan(&flag); err != nil || flag != c.waiting {
			t.Errorf("%s: flag = %v %v, want %v", name, flag, err, c.waiting)
		}
		if hold, err := reboots.PatchRunHold(ctx, c.hostID); err != nil || (hold != nil) != c.waiting {
			t.Errorf("%s: hold = %+v %v, want one: %v", name, hold, err, c.waiting)
		}
	}
}
