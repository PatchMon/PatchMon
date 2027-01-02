package handler

import (
	"net/http"
	"testing"
)

func TestAgentFinalReportsOnlyMoveRunsFromValidStates(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	allowed := map[string]map[string]bool{
		"completed":         {"queued": true, "running": true, "agent_disconnected": true, "timed_out": true},
		"failed":            {"queued": true, "running": true, "pending_validation": true, "agent_disconnected": true, "timed_out": true},
		"cancelled":         {"queued": true, "running": true, "pending_validation": true, "agent_disconnected": true, "timed_out": true},
		"dry_run_completed": {"pending_validation": true, "running": true, "agent_disconnected": true, "timed_out": true},
		"interrupted":       {"running": true, "agent_disconnected": true, "timed_out": true},
	}
	want := map[string]string{"completed": "completed", "failed": "failed", "cancelled": "cancelled", "dry_run_completed": "validated", "interrupted": "failed"}
	statuses := []string{"scheduled", "queued", "running", "pending_validation", "pending_approval", "approved", "validated",
		"completed", "failed", "cancelled", "timed_out", "agent_disconnected", "skipped"}
	for stage, from := range allowed {
		for _, dry := range []bool{false, true} {
			for _, status := range statuses {
				runID := f.runningRun(hostID, "never")
				if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = $2, dry_run = $3 WHERE id = $1`, runID, status, dry); err != nil {
					t.Fatal(err)
				}
				if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"`+stage+`","output":"Setting up forgedpkg (1.0) ..."}`); code != http.StatusOK {
					t.Errorf("%s on %s: a refused late report is still acknowledged quietly, got %d", stage, status, code)
				}
				var got string
				var affected *string
				if err := f.d.RawQueryRow(f.ctx, `SELECT status, packages_affected::text FROM patch_runs WHERE id = $1`, runID).Scan(&got, &affected); err != nil {
					t.Fatal(err)
				}
				expect := status
				dryOnly, realOnly := stage == "dry_run_completed", stage == "completed"
				if from[status] && (!dryOnly || dry) && (!realOnly || !dry) {
					expect = want[stage]
				}
				if got == status && stage == "completed" && affected != nil && *affected != "" {
					t.Errorf("a refused completed report leaves packages_affected alone on a %s run: %s", status, *affected)
				}
				if stage == "cancelled" && status == "cancelled" {
					expect = "cancelled"
				}
				if got != expect {
					t.Errorf("%s on a %s run (dry run %v): status %s, want %s", stage, status, dry, got, expect)
				}
				if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, runID); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestProgressOnlyAppendsToOpenRuns(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	for _, tc := range []struct {
		status string
		open   bool
	}{{"queued", true}, {"running", true}, {"pending_validation", true}, {"validated", false}, {"completed", false}, {"approved", false}, {"scheduled", false}} {
		runID := f.runningRun(hostID, "never")
		if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = $2, shell_output = 'kept' WHERE id = $1`, runID, tc.status); err != nil {
			t.Fatal(err)
		}
		if code := f.post(f.h.ServePatchOutput, hostID, runID, "/output", `{"stage":"progress","output":"+more"}`); code != http.StatusOK {
			t.Errorf("%s: %d", tc.status, code)
		}
		var out string
		if err := f.d.RawQueryRow(f.ctx, `SELECT shell_output FROM patch_runs WHERE id = $1`, runID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		if (out == "kept+more") != tc.open {
			t.Errorf("progress on a %s run: output %q", tc.status, out)
		}
		if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, runID); err != nil {
			t.Fatal(err)
		}
	}
}
