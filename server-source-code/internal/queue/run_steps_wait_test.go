package queue

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

func (l *stepLab) waiting(runID, code string) {
	l.t.Helper()
	l.quiet()
	l.want(runID, "running", "pre", "pending,pending,pending", "-")
	if got := l.text(`SELECT concat_ws('|', code, params->>'node', detail) FROM patch_run_steps WHERE patch_run_id = $1 AND ordinal = 1`, runID); !strings.HasPrefix(got, code+"|pve1|") || !strings.Contains(got, "PatchMon waits") {
		l.t.Errorf("the run says %q, want that it waits because of %s", got, code)
	}
}

func (l *stepLab) stepOnly(runID string) {
	l.t.Helper()
	if err := l.h.advance(l.ctx, l.d, "", runID); err != nil {
		l.t.Fatal(err)
	}
}

func TestRunStepsWaitForANodeThatIsAwayForAMoment(t *testing.T) {
	for name, tc := range map[string]struct {
		code string
		back func(l *stepLab)
	}{
		"node away":                        {hypervisor.NodeOffline, func(l *stepLab) {}},
		"node back without its guest list": {hypervisor.NodeOffline, func(l *stepLab) { l.exec(`UPDATE hypervisors SET reported_at = $1`, l.now.Add(-2*time.Hour)) }},
	} {
		for _, action := range []string{blockAction, continueAction} {
			t.Run(name+" "+strings.Split(action, `"`)[11], func(t *testing.T) {
				l := newStepLab(t)
				l.node.stop()
				id := l.run(l.guest.id, action)
				l.tick(0)
				l.waiting(id, tc.code)
				l.tick(time.Minute)
				l.waiting(id, tc.code)
				tc.back(l)
				l.connect(l.node, hypervisor.CapabilityGuestJobs)
				if strings.Contains(name, "guest list") {
					l.tick(time.Second)
					l.waiting(id, hypervisor.InventoryStale)
					l.inventory(71)
				}
				l.created(l.toCreate())
				l.tick(time.Second)
				l.patched(id)
				l.want(id, "running", "patch", "succeeded,succeeded,pending", "present")
				if got := l.text(`SELECT count(*)::text FROM patch_run_steps WHERE code IS NOT NULL OR detail IS NOT NULL`); got != "0" {
					t.Errorf("%s steps still show a reason", got)
				}
			})
		}
	}
}

func TestRunStepsFailureRuleAppliesWhenTheNodeStaysAway(t *testing.T) {
	for _, late := range []string{hypervisor.NodeOffline, hypervisor.InventoryStale} {
		for _, action := range []string{blockAction, continueAction} {
			t.Run(late+" "+strings.Split(action, `"`)[11], func(t *testing.T) {
				l := newStepLab(t)
				l.node.stop()
				id := l.run(l.guest.id, action)
				l.tick(0)
				if late == hypervisor.InventoryStale {
					l.exec(`UPDATE hypervisors SET reported_at = $1`, l.now.Add(-2*time.Hour))
					l.connect(l.node, hypervisor.CapabilityGuestJobs)
				}
				l.tick(119 * time.Second)
				l.waiting(id, late)
				l.tick(time.Second)
				if c := l.code(id); c != late {
					t.Errorf("code = %q, want %s", c, late)
				}
				l.noNames(id)
				if action == continueAction {
					l.patched(id)
					l.want(id, "running", "patch", "warned,skipped,pending", "-")
					return
				}
				l.quiet()
				l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
			})
		}
	}
}

func TestRunStepsStopWhileWaitingForTheNode(t *testing.T) {
	l := newStepLab(t)
	l.node.stop()
	id := l.run(l.guest.id, continueAction)
	l.tick(0)
	l.waiting(id, hypervisor.NodeOffline)
	if n, err := store.NewPatchRunsStore(l.d).Cancel(l.ctx, id, "Cancelled by user"); err != nil || n != 1 {
		t.Fatalf("cancel: %d %v", n, err)
	}
	if s := l.text(`SELECT status FROM patch_runs WHERE id = $1`, id); s != "cancelled" {
		t.Errorf("right after Stop the run is %s", s)
	}
	l.stepOnly(id)
	l.want(id, "cancelled", "pre", "skipped,skipped,skipped", "-")
	if got := l.text(`SELECT count(*)::text FROM patch_run_steps WHERE code IS NOT NULL OR detail IS NOT NULL OR params IS NOT NULL`); got != "0" {
		t.Errorf("%s steps of the stopped run still say that it waits", got)
	}
	l.connect(l.node, hypervisor.CapabilityGuestJobs)
	l.tick(3 * time.Minute)
	l.quiet()
}

func TestRunStepsWindowClosesWhileWaitingForTheNode(t *testing.T) {
	l := newStepLab(t)
	l.node.stop()
	id := l.run(l.guest.id, continueAction)
	l.exec(`UPDATE patch_runs SET dispatch_deadline = $2 WHERE id = $1`, id, l.now.Add(time.Minute))
	l.tick(0)
	l.waiting(id, hypervisor.NodeOffline)
	l.tick(61 * time.Second)
	l.quiet()
	if s := l.text(`SELECT status || ' ' || (SELECT code FROM patch_run_steps WHERE patch_run_id = pr.id AND ordinal = 1) FROM patch_runs pr WHERE id = $1`, id); s != "timed_out "+hypervisor.WindowClosed {
		t.Errorf("run is %q", s)
	}
}

func TestRunStepsWaitWhenTheNodeLeavesBeforeAJobIsSent(t *testing.T) {
	for name, before := range map[string]func(l *stepLab, id string){
		"before the proof": func(l *stepLab, id string) { l.stepOnly(id) },
		"before the check": func(l *stepLab, id string) { l.prove(); l.stepOnly(id) },
	} {
		for _, back := range []bool{true, false} {
			t.Run(fmt.Sprint(name, " back ", back), func(t *testing.T) {
				l := newStepLab(t)
				id := l.run(l.guest.id, blockAction)
				before(l, id)
				l.node.stop()
				l.tick(70 * time.Second)
				l.waiting(id, hypervisor.NodeOffline)
				if back {
					l.connect(l.node, hypervisor.CapabilityGuestJobs)
					for m := l.guest.next(); m != nil; m = l.guest.next() {
						_ = m
					}
					l.created(l.toCreate())
					l.tick(time.Second)
					l.patched(id)
					return
				}
				l.tick(50 * time.Second)
				l.quiet()
				if c := l.code(id); c != hypervisor.NodeOffline {
					t.Errorf("code = %q", c)
				}
				l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
			})
		}
	}
}

func (l *stepLab) startedAt(runID string) (at time.Time) {
	l.t.Helper()
	if err := l.d.RawQueryRow(l.ctx, `SELECT started_at FROM patch_run_steps WHERE patch_run_id = $1 AND ordinal = 1`, runID).Scan(&at); err != nil {
		l.t.Fatal(err)
	}
	return at
}

func TestRunStepsANodeThatKeepsLeavingEndsTheWait(t *testing.T) {
	l := newStepLab(t)
	id := l.run(l.guest.id, blockAction)
	for range 12 {
		l.stepOnly(id)
		l.node.stop()
		l.tick(60 * time.Second)
		l.waiting(id, hypervisor.NodeOffline)
		l.tick(55 * time.Second)
		l.waiting(id, hypervisor.NodeOffline)
		if l.now.Add(2*time.Minute).Sub(l.startedAt(id)) >= guestMoveLimit {
			break
		}
		l.connect(l.node, hypervisor.CapabilityGuestJobs)
		l.inventory(71)
	}
	l.connect(l.node, hypervisor.CapabilityGuestJobs)
	l.stepOnly(id)
	l.node.stop()
	l.tick(3 * time.Minute)
	l.want(id, "failed", "pre", "failed,skipped,skipped", "-")
	if c := l.code(id); c != hypervisor.NodeOffline {
		t.Errorf("code = %q", c)
	}
}

func TestRunStepsSayThatTheOlderSnapshotCouldNotBeRemoved(t *testing.T) {
	for _, action := range []string{blockAction, continueAction} {
		t.Run(strings.Split(action, `"`)[11], func(t *testing.T) {
			l := newStepLab(t)
			l.patchedOnce("completed")
			id := l.run(l.guest.id, action)
			l.prove()
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			l.refuse(l.job("snapshot_delete"), hypervisor.SnapshotFailed)
			l.tick(time.Second)
			l.ok(l.job("snapshot_status"), map[string]any{"state": "ready", "taken_at": l.now})
			l.tick(time.Second)
			got := l.text(`SELECT code || '|' || detail FROM patch_run_steps WHERE patch_run_id = $1 AND kind = 'guest_snapshot'`, id)
			if !strings.HasPrefix(got, "old_snapshot_not_removed|The older snapshot of db-01 could not be deleted, so PatchMon did not take a new one. Deleting it on pve1 failed.") {
				t.Errorf("the run says %q", got)
			}
			l.noNames(id)
			if action == continueAction {
				l.patched(id)
			}
		})
	}
}

func TestRunStepsSayThatTheNodeGaveNoAnswer(t *testing.T) {
	for name, tc := range map[string]struct {
		older bool
		op    string
	}{"proof": {false, "read_proof"}, "check": {false, "check"}, "question about the older snapshot": {true, "snapshot_status"}} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			if tc.older {
				l.patchedOnce("failed")
			}
			id := l.run(l.guest.id, blockAction)
			if tc.op == "read_proof" {
				l.tick(0)
			} else {
				l.prove()
				l.tick(time.Second)
			}
			if tc.older {
				l.ok(l.job("check"), map[string]any{"ready": true})
				l.tick(time.Second)
			}
			l.job(tc.op)
			l.tick(3 * time.Minute)
			if got := l.text(`SELECT code || '|' || detail FROM patch_run_steps WHERE patch_run_id = $1 AND status = 'failed'`, id); got != "node_no_answer|pve1 did not answer in time, so PatchMon did not start a snapshot." {
				t.Errorf("the run says %q", got)
			}
			l.noNames(id)
		})
	}
}

func TestRunStepsSayWhyAQuestionFailed(t *testing.T) {
	for code, says := range map[string]string{
		hypervisor.SnapshotTimeout: "node_no_answer|pve1 did not answer in time, so PatchMon did not start a snapshot.",
		hypervisor.SnapshotFailed:  "check_failed|pve1 could not check db-01, so PatchMon did not start a snapshot.",
	} {
		for _, op := range []string{"read_proof", "check", "snapshot_status"} {
			for _, action := range []string{blockAction, continueAction} {
				t.Run(code+" "+op+" "+strings.Split(action, `"`)[11], func(t *testing.T) {
					l := newStepLab(t)
					older := op == "snapshot_status"
					if older {
						l.patchedOnce("failed")
					}
					id := l.run(l.guest.id, action)
					if op == "read_proof" {
						l.tick(0)
					} else {
						l.prove()
						l.tick(time.Second)
					}
					if older {
						l.ok(l.job("check"), map[string]any{"ready": true})
						l.tick(time.Second)
					}
					l.refuse(l.job(op), code)
					l.tick(time.Second)
					if got := l.text(`SELECT code || '|' || detail FROM patch_run_steps WHERE patch_run_id = $1 AND status IN ('failed', 'warned')`, id); !strings.HasPrefix(got, says) {
						t.Errorf("the run says %q", got)
					}
					if action == continueAction {
						l.patched(id)
					}
					l.noNames(id)
					if n := l.text(`SELECT count(*)::text FROM guest_jobs WHERE op = 'snapshot_create' AND patch_run_id = $1`, id); n != "0" {
						t.Errorf("%s snapshots started", n)
					}
				})
			}
		}
	}
}

func TestRunStepsAFailedRunNeverShortensTheKeepTime(t *testing.T) {
	for days, want := range map[int]time.Duration{3: 7 * 24 * time.Hour, 8: 8 * 24 * time.Hour, 14: 14 * 24 * time.Hour} {
		t.Run(fmt.Sprint(days, " days"), func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, strings.Replace(blockAction, `"keep_days":3`, fmt.Sprintf(`"keep_days":%d`, days), 1))
			l.created(l.toCreate())
			l.tick(time.Second)
			l.patched(id)
			l.finish(id, "failed")
			l.tick(time.Second)
			if got := l.text(`SELECT (abs(extract(epoch FROM delete_after - $1::timestamptz) - $2) < 60)::text || ' ' || healthy::text FROM guest_snapshots`, l.now, want.Seconds()); got != "true false" {
				t.Errorf("kept as asked and not healthy = %q, delete_after %s", got, l.text(`SELECT delete_after::text FROM guest_snapshots`))
			}
		})
	}
}

func TestRunStepsAskAgainWhenTheNodeWasAwayForASecond(t *testing.T) {
	for name, before := range map[string]func(l *stepLab){"proof": func(l *stepLab) {}, "check": func(l *stepLab) { l.prove() }} {
		t.Run(name, func(t *testing.T) {
			l := newStepLab(t)
			id := l.run(l.guest.id, blockAction)
			before(l)
			l.stepOnly(id)
			l.node.stop()
			if err := l.h.sendJobs(l.ctx, l.d, ""); err != nil {
				t.Fatal(err)
			}
			l.connect(l.node, hypervisor.CapabilityGuestJobs)
			l.tick(61 * time.Second)
			l.want(id, "running", "pre", "running,pending,pending", "-")
			p := l.guest.next()
			if p == nil || p["type"] != "guest_proof" {
				t.Fatalf("guest got %v, want a new proof", p)
			}
			l.ok(l.job("read_proof"), map[string]any{"proof": p["proof"]})
			l.tick(time.Second)
			l.ok(l.job("check"), map[string]any{"ready": true})
			l.tick(time.Second)
			l.created(l.job("snapshot_create"))
			l.tick(time.Second)
			l.patched(id)
		})
	}
}
