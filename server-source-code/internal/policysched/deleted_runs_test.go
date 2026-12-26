package policysched_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policysched"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (f *fixture) deleteRun(runID, hostID string) {
	f.t.Helper()
	if err := store.NewPatchRunsStore(f.d).Delete(f.ctx, runID, hostID, nil); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) ageClaims() {
	f.t.Helper()
	f.exec(`UPDATE policy_fire_hosts SET claimed_at = claimed_at - INTERVAL '10 minutes'`)
	f.exec(`UPDATE rollout_ring_hosts SET claimed_at = claimed_at - INTERVAL '10 minutes'`)
}

func TestARunAPersonDeletesIsNotQueuedAgainInItsWindow(t *testing.T) {
	f := newFixture(t)
	f.host("h1", "")
	f.host("h2", "")
	f.policy("nightly", daily0200, "h1", "h2")
	f.sweep(window, "", "")
	runs := f.take()
	if hostsOf(runs) != "h1,h2" {
		t.Fatalf("runs %+v", runs)
	}
	f.deleteRun(runs[0].RunID, "h1")
	f.exec(`DELETE FROM patch_runs WHERE id = $1`, runs[1].RunID)
	f.ageClaims()
	f.sweep(window.Add(10*time.Minute), "", "")
	if again := f.take(); hostsOf(again) != "h2" {
		t.Fatalf("queued again for %q; want only h2, whose run was lost and not deleted by a person", hostsOf(again))
	}
	f.finishRuns("completed", "h2")
	f.sweep(nextDay, "", "")
	if next := f.take(); hostsOf(next) != "h1,h2" {
		t.Errorf("the next window patches %q, want both hosts", hostsOf(next))
	}
}

func TestDeletingARingRunLeavesItsHostOutOfTheRollout(t *testing.T) {
	for name, settings := range map[string]string{"recurring": ringedNightly, "on available": `{"version":1,"schedule":{"trigger":"on_available"}}`} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			for _, h := range []string{"a", "b"} {
				f.host(h, "")
				f.pkg(h, "openssl", "1", "2")
			}
			f.policy("nightly", settings, "a", "b")
			f.ring("nightly", 1, 0, `[{"type":"host","id":"a"},{"type":"host","id":"b"}]`)
			f.sweep(window, "", "")
			runs := f.take()
			if hostsOf(runs) != "a,b" {
				t.Fatalf("runs %+v", runs)
			}
			f.deleteRun(runs[0].RunID, "a")
			f.finishRuns("completed", "b")
			f.ageClaims()
			f.sweep(window.Add(10*time.Minute), "", "")
			if again := f.take(); len(again) != 0 {
				t.Fatalf("queued again: %+v", again)
			}
			id, status, _, reason := f.rollout("nightly")
			if st, _ := f.ringHost(id, "a"); st != policysched.RingHostSkipped || !strings.Contains(f.ringDetail(id, "a"), "deleted") {
				t.Errorf("a: %s %q", st, f.ringDetail(id, "a"))
			}
			if n := f.events(id, "host_skipped"); n != 1 {
				t.Errorf("host_skipped events: %d", n)
			}
			if status != policysched.RolloutCompleted {
				t.Errorf("rollout %s %q, want it completed without a", status, reason)
			}
		})
	}
}

func TestDeletingAnApprovedRingRunLeavesItsHostOut(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.sweep(window, "", "")
	asked := f.take()[0].RunID
	f.exec(`UPDATE patch_runs SET status = 'approved' WHERE id = $1`, asked)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, validation_run_id, policy_snapshot, updated_at)
	        SELECT 'approved-run', host_id, 'j2', patch_type, 'scheduled', id, policy_snapshot, NOW() FROM patch_runs WHERE id = $1`, asked)
	f.deleteRun("approved-run", "a")
	id, _, _, _ := f.rollout("nightly")
	if st, _ := f.ringHost(id, "a"); st != policysched.RingHostSkipped {
		t.Errorf("a: %s", st)
	}
}

func TestDeletingARequestThatAlreadyHasItsRunLeavesTheRunInTheRollout(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.pkg("a", "openssl", "1", "2")
	f.policy("nightly", ringedNightly, "a")
	f.ring("nightly", 1, 0, `[{"type":"host","id":"a"}]`)
	f.sweep(window, "", "")
	asked := f.take()[0].RunID
	f.exec(`INSERT INTO users (id, username, email, updated_at) VALUES ('u', 'u', 'u@example.com', NOW())`)
	f.exec(`UPDATE patch_runs SET status = 'approved' WHERE id = $1`, asked)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, validation_run_id, approved_by_user_id, policy_snapshot, updated_at)
	        SELECT 'approved-run', host_id, 'j2', patch_type, 'running', id, 'u', policy_snapshot, NOW() FROM patch_runs WHERE id = $1`, asked)
	f.deleteRun(asked, "a")
	f.ageClaims()
	f.sweep(window.Add(10*time.Minute), "", "")
	id, status, _, reason := f.rollout("nightly")
	if st, _ := f.ringHost(id, "a"); st != policysched.RingHostRunning || status != policysched.RolloutRunning {
		t.Fatalf("a: %s %q, rollout %s %q", st, f.ringDetail(id, "a"), status, reason)
	}
	f.finishRuns("completed", "a")
	f.pkg("a", "openssl", "2", "2")
	f.sweep(window.Add(11*time.Minute), "", "")
	if st, _ := f.ringHost(id, "a"); st != policysched.RingHostSucceeded {
		t.Errorf("a after its run: %s", st)
	}
}

func TestDeletingTheRunOfAnApprovedRequestKeepsTheWindowCovered(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.policy("nightly", daily0200, "a")
	f.sweep(window, "", "")
	asked := f.take()[0].RunID
	f.exec(`UPDATE patch_runs SET status = 'approved' WHERE id = $1`, asked)
	f.exec(`INSERT INTO patch_runs (id, host_id, job_id, patch_type, status, validation_run_id, policy_snapshot, updated_at)
	        SELECT 'approved-run', host_id, 'j2', patch_type, 'scheduled', id, policy_snapshot, NOW() FROM patch_runs WHERE id = $1`, asked)
	f.deleteRun("approved-run", "a")
	f.exec(`DELETE FROM patch_runs WHERE id = $1`, asked)
	f.ageClaims()
	f.sweep(window.Add(10*time.Minute), "", "")
	if again := f.take(); len(again) != 0 {
		t.Errorf("queued again: %+v", again)
	}
}

func TestARunThatHasStartedIsNotDeleted(t *testing.T) {
	f := newFixture(t)
	f.host("a", "")
	f.policy("nightly", daily0200, "a")
	f.sweep(window, "", "")
	run := f.take()[0].RunID
	f.exec(`UPDATE patch_runs SET status = 'running' WHERE id = $1`, run)
	if err := store.NewPatchRunsStore(f.d).Delete(f.ctx, run, "a", nil); !errors.Is(err, store.ErrRunNotDeletable) {
		t.Errorf("err = %v", err)
	}
	if n := f.count(`SELECT count(*) FROM patch_runs r JOIN policy_fire_hosts c ON c.patch_run_id = r.id WHERE c.refusal IS NULL`); n != 1 {
		t.Error("the run and its claim must stay as they were")
	}
}
