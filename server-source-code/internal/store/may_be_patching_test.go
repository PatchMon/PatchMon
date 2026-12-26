package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
)

func TestAPatchRunHoldsTheHostUntilTheAgentReportsTheEnd(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	ctx := context.Background()
	runs, reboots := NewPatchRunsStore(d), NewHostRebootsStore(d)

	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := d.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	newRun := func(t *testing.T, hostID, status string) string {
		t.Helper()
		id := uuid.NewString()
		if _, err := runs.CreateRun(ctx, id, hostID, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{InitialStatus: status}); err != nil {
			t.Fatal(err)
		}
		if status == "running" {
			exec(t, `UPDATE patch_runs SET started_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, id)
		}
		return id
	}
	cancel := func(t *testing.T, id string) {
		t.Helper()
		if n, err := runs.Cancel(ctx, id, "Cancelled by user"); err != nil || n != 1 {
			t.Fatalf("cancel: %d %v", n, err)
		}
	}
	disconnect := func(t *testing.T, hostID string) {
		t.Helper()
		if n, err := runs.MarkRunsAgentDisconnected(ctx, hostID, "gone"); err != nil || n != 1 {
			t.Fatalf("disconnect: %d %v", n, err)
		}
	}

	stall := func(t *testing.T, id string) {
		t.Helper()
		exec(t, `UPDATE patch_runs SET updated_at = NOW() - INTERVAL '31 minutes' WHERE id = $1`, id)
		rows, err := d.Queries.MarkPatchRunsTimedOut(ctx, db.MarkPatchRunsTimedOutParams{StaleBefore: pgtime.From(time.Now().Add(-30 * time.Minute))})
		if err != nil || len(rows) != 1 || rows[0].ID != id {
			t.Fatalf("stall sweep: %v %v", rows, err)
		}
	}

	for _, tc := range []struct {
		name string
		prep func(t *testing.T, hostID string)
		want bool
	}{
		{"no run", func(*testing.T, string) {}, false},
		{"queued", func(t *testing.T, h string) { newRun(t, h, "queued") }, true},
		{"running", func(t *testing.T, h string) { newRun(t, h, "running") }, true},
		{"cancelled before it was sent", func(t *testing.T, h string) { cancel(t, newRun(t, h, "queued")) }, false},
		{"cancelled while running", func(t *testing.T, h string) { cancel(t, newRun(t, h, "running")) }, true},
		{"cancelled, and the agent reported the end", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			cancel(t, id)
			if err := runs.MarkEndedByAgent(ctx, id); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"disconnected", func(t *testing.T, h string) { newRun(t, h, "running"); disconnect(t, h) }, true},
		{"disconnected, then stopped", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			disconnect(t, h)
			cancel(t, id)
		}, true},
		{"a disconnected dry run", func(t *testing.T, h string) {
			exec(t, `UPDATE patch_runs SET dry_run = true WHERE id = $1`, newRun(t, h, "running"))
			disconnect(t, h)
		}, false},
		{"disconnected, then completed", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			disconnect(t, h)
			if ended, err := runs.UpdateOutput(ctx, id, "ubuntu", "completed", "done", ""); err != nil || !ended {
				t.Fatalf("late report: %v %v", ended, err)
			}
		}, false},
		{"stalled", func(t *testing.T, h string) { stall(t, newRun(t, h, "running")) }, true},
		{"stalled, then completed", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			stall(t, id)
			if ended, err := runs.UpdateOutput(ctx, id, "ubuntu", "completed", "done", ""); err != nil || !ended {
				t.Fatalf("late report: %v %v", ended, err)
			}
		}, false},
		{"never sent, its window closed", func(t *testing.T, h string) {
			id := newRun(t, h, "queued")
			exec(t, `UPDATE patch_runs SET dispatch_deadline = NOW() - INTERVAL '1 minute' WHERE id = $1`, id)
			if row, err := runs.CloseWindow(ctx, id); err != nil || row == nil {
				t.Fatalf("close window: %v %v", row, err)
			}
		}, false},
		{"disconnected and older than 6 hours", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `UPDATE patch_runs SET started_at = NOW() - INTERVAL '6 hours 1 minute' WHERE id = $1`, id)
		}, false},
		{"cancelled without a reported start, older than 6 hours", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			exec(t, `UPDATE patch_runs SET started_at = NULL WHERE id = $1`, id)
			cancel(t, id)
			exec(t, `UPDATE patch_runs SET completed_at = NOW() - INTERVAL '6 hours 1 minute' WHERE id = $1`, id)
		}, false},
		{"host deleted and enrolled again", func(t *testing.T, h string) {
			newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `DELETE FROM hosts WHERE id = $1`, h)
			exec(t, `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
				VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, h)
		}, false},
		{"disconnected before it reported a start", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			exec(t, `UPDATE patch_runs SET started_at = NULL WHERE id = $1`, id)
			disconnect(t, h)
		}, true},
		{"disconnected on a host up since before the run", func(t *testing.T, h string) {
			newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `UPDATE hosts SET boot_time = NOW() - INTERVAL '3 days' WHERE id = $1`, h)
		}, true},
		{"disconnected, and the host has restarted since", func(t *testing.T, h string) {
			newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `UPDATE hosts SET boot_time = NOW() WHERE id = $1`, h)
		}, false},
		{"disconnected, and a later run completed", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `UPDATE patch_runs SET started_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, id)
			later := newRun(t, h, "running")
			if ended, err := runs.UpdateOutput(ctx, later, "ubuntu", "completed", "done", ""); err != nil || !ended {
				t.Fatalf("later run: %v %v", ended, err)
			}
		}, false},
		{"disconnected, and a later run failed", func(t *testing.T, h string) {
			id := newRun(t, h, "running")
			disconnect(t, h)
			exec(t, `UPDATE patch_runs SET started_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, id)
			later := newRun(t, h, "running")
			if ended, err := runs.UpdateOutput(ctx, later, "ubuntu", "failed", "", "dpkg is locked"); err != nil || !ended {
				t.Fatalf("later run: %v %v", ended, err)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostID := insertRebootTestHost(t, d)
			tc.prep(t, hostID)
			hold, err := reboots.PatchRunHold(ctx, hostID)
			if err != nil || (hold != nil) != tc.want {
				t.Fatalf("hold = %+v %v, want one: %v", hold, err, tc.want)
			}
			err = runs.Disrupt(ctx, hostID, func(tx DisruptionTx) error {
				hold, err := tx.PatchRunHold(ctx, hostID)
				if err == nil && (hold != nil) != tc.want {
					t.Errorf("the dispatch gate says %+v, want one: %v", hold, tc.want)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRunHoldMessage(t *testing.T) {
	start := time.Date(2026, 12, 26, 3, 12, 0, 0, time.UTC)
	until := start.Add(6 * time.Hour)
	for want, hold := range map[string]RunHold{
		"Wait for it to finish":                            {Status: "running", StartedAt: &start},
		"at 03:12 UTC on 26 Dec 2026 was stopped, ":        {Status: "cancelled", StartedAt: &start, Until: &until},
		"at 03:12 UTC on 26 Dec 2026 timed out, ":          {Status: "timed_out", StartedAt: &start, Until: &until},
		"The last patch run on this host lost its agent, ": {Status: "agent_disconnected", Until: &until},
	} {
		got := hold.Message()
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
		if hold.Until != nil && (!strings.Contains(got, "until 09:12 UTC at the latest") || !strings.Contains(got, "restart the host yourself, or complete another patch run")) {
			t.Errorf("%q does not say how long or what to do", got)
		}
	}
}
