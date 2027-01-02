package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/google/uuid"
)

func insertRebootTestHost(t *testing.T, d *database.DB) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := d.Exec(context.Background(), `INSERT INTO hosts (id, friendly_name, os_type, os_version, status, api_id, api_key, created_at, updated_at)
		VALUES ($1, $1, 'Ubuntu', '24.04', 'active', $1, $1, NOW(), NOW())`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestHostRebootLifecycle(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	hostID := insertRebootTestHost(t, d)
	boot := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)

	r, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourceManual, DelaySeconds: 10, BootTimeBefore: &boot})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != RebootStatusQueued || r.CompletedAt.Valid {
		t.Fatalf("new reboot = %s completed=%v", r.Status, r.CompletedAt.Valid)
	}
	if _, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourceManual}); !errors.Is(err, ErrHostHasActiveReboot) {
		t.Fatalf("second active reboot: %v, want ErrHostHasActiveReboot", err)
	}
	if active, err := s.HostHasActive(ctx, hostID); err != nil || !active {
		t.Fatalf("HostHasActive = %v %v", active, err)
	}

	if ok, err := s.MarkSent(ctx, r.ID, &boot); err != nil || !ok {
		t.Fatalf("MarkSent = %v %v", ok, err)
	}
	if ok, _ := s.Cancel(ctx, r.ID); ok {
		t.Fatal("a sent reboot must not be cancellable")
	}
	if err := s.UndoSent(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, r.ID); err != nil || got.Status != RebootStatusQueued || got.SentAt.Valid {
		t.Fatalf("after UndoSent: %+v (%v)", got, err)
	}
	if ok, err := s.MarkSent(ctx, r.ID, &boot); err != nil || !ok {
		t.Fatalf("second MarkSent = %v %v", ok, err)
	}
	if ok, err := s.MarkRebooting(ctx, r.ID, uuid.NewString(), &boot); err != nil || ok {
		t.Fatalf("another host's agent moved this reboot: %v %v", ok, err)
	}
	if ok, err := s.MarkRebooting(ctx, r.ID, hostID, &boot); err != nil || !ok {
		t.Fatalf("MarkRebooting = %v %v", ok, err)
	}
	if err := s.UndoSent(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ctx, r.ID); err != nil || got.Status != RebootStatusRebooting {
		t.Fatalf("UndoSent moved a reboot the agent has begun: %+v (%v)", got, err)
	}

	jitter := boot.Add(20 * time.Second)
	if done, err := s.CompleteAfterBoot(ctx, hostID, jitter); err != nil || len(done) != 0 {
		t.Fatalf("boot time jitter completed the reboot: %v %v", done, err)
	}
	after := time.Now().UTC().Truncate(time.Second)
	done, err := s.CompleteAfterBoot(ctx, hostID, after)
	if err != nil || len(done) != 1 || done[0].ID != r.ID {
		t.Fatalf("CompleteAfterBoot = %v %v", done, err)
	}
	got, err := s.Get(ctx, r.ID)
	if err != nil || got.Status != RebootStatusCompleted || !got.CompletedAt.Valid || !got.BootTimeAfter.Valid {
		t.Fatalf("completed reboot = %+v %v", got, err)
	}
	if active, _ := s.HostHasActive(ctx, hostID); active {
		t.Fatal("a completed reboot must free the host")
	}
}

func TestHostRebootCancelAndEnd(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	hostID := insertRebootTestHost(t, d)

	r, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourceManual})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Cancel(ctx, r.ID); err != nil || !ok {
		t.Fatalf("Cancel = %v %v", ok, err)
	}
	r2, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourcePatchRun})
	if err != nil {
		t.Fatalf("a cancelled reboot must not block the next: %v", err)
	}
	if ok, err := s.End(ctx, r2.ID, hostID, RebootStatusRefused, "allow_reboot: false"); err != nil || !ok {
		t.Fatalf("End = %v %v", ok, err)
	}
	if ok, _ := s.End(ctx, r2.ID, hostID, RebootStatusFailed, "late"); ok {
		t.Fatal("a finished reboot must not change again")
	}
	refused, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourcePatchRun, Status: RebootStatusRefused})
	if err != nil || !refused.CompletedAt.Valid {
		t.Fatalf("a reboot recorded as refused is finished at once: %+v %v", refused, err)
	}
	rows, err := s.ListForHost(ctx, hostID, 10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("ListForHost = %d %v", len(rows), err)
	}
}

func TestHostRebootsTimeOut(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	stale, fresh, delayed := insertRebootTestHost(t, d), insertRebootTestHost(t, d), insertRebootTestHost(t, d)
	ids := map[string]string{}
	for _, h := range []string{stale, fresh, delayed} {
		r, err := s.Create(ctx, NewHostReboot{HostID: h, Source: RebootSourceManual})
		if err != nil {
			t.Fatal(err)
		}
		ids[h] = r.ID
		if _, err := s.MarkSent(ctx, r.ID, nil); err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) {
		if _, err := d.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE host_reboots SET sent_at = NOW() - INTERVAL '40 minutes' WHERE id = $1`, ids[stale])
	exec(`UPDATE host_reboots SET sent_at = NOW() - INTERVAL '40 minutes', delay_seconds = 3600 WHERE id = $1`, ids[delayed])

	rows, err := d.Queries.MarkHostRebootsTimedOut(ctx, db.MarkHostRebootsTimedOutParams{
		NoBootMessage:      "no boot",
		NotReceivedMessage: "not received",
		SentBefore:         pgtime.From(time.Now().Add(-30 * time.Minute)),
		DueBefore:          pgtime.From(time.Now().Add(-24 * time.Hour)),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range rows {
		if r.HostID == stale || r.HostID == fresh || r.HostID == delayed {
			got = append(got, r.HostID)
		}
	}
	if len(got) != 1 || got[0] != stale {
		t.Fatalf("timed out %v, want only the stale reboot; the delay counts towards the deadline", got)
	}
	for _, r := range rows {
		if r.HostID == stale && (r.ErrorMessage == nil || *r.ErrorMessage != "not received") {
			t.Fatalf("a reboot the agent never acknowledged must say it was not received: %v", r.ErrorMessage)
		}
	}
}

func claim(t *testing.T, runs *PatchRunsStore, hostID, runID string, batchID *string) bool {
	t.Helper()
	var ok bool
	if err := runs.Disrupt(context.Background(), hostID, func(tx DisruptionTx) error {
		var err error
		ok, err = tx.ClaimRun(context.Background(), runID, batchID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestClaimRunHonoursMaxConcurrent(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	reboots := NewHostRebootsStore(d)
	batchID := uuid.NewString()
	if err := runs.CreateBatch(ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	var hostIDs, runIDs []string
	for range 3 {
		hostID := insertRebootTestHost(t, d)
		runID := uuid.NewString()
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{BatchID: &batchID, RebootPolicy: RebootPolicyAlways}); err != nil {
			t.Fatal(err)
		}
		hostIDs, runIDs = append(hostIDs, hostID), append(runIDs, runID)
	}
	if !claim(t, runs, hostIDs[0], runIDs[0], &batchID) {
		t.Fatal("first claim refused")
	}
	if claim(t, runs, hostIDs[1], runIDs[1], &batchID) {
		t.Fatal("second claim at max_concurrent 1 was granted")
	}
	second, err := runs.GetByID(ctx, runIDs[1])
	if err != nil || second.Status != "queued" || second.RebootPolicy != RebootPolicyAlways || second.BatchID == nil {
		t.Fatalf("second run = %+v %v", second, err)
	}

	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'completed' WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	r, err := reboots.Create(ctx, NewHostReboot{HostID: hostIDs[0], Source: RebootSourcePatchRun, PatchRunID: &runIDs[0]})
	if err != nil {
		t.Fatal(err)
	}
	if claim(t, runs, hostIDs[1], runIDs[1], &batchID) {
		t.Fatal("a host still restarting from the batch's reboot must hold its slot")
	}
	if _, err := reboots.End(ctx, r.ID, hostIDs[0], RebootStatusCompleted, ""); err != nil {
		t.Fatal(err)
	}
	if !claim(t, runs, hostIDs[1], runIDs[1], &batchID) {
		t.Fatal("claim after the reboot finished was refused")
	}
	if err := runs.UndoDispatch(ctx, runIDs[1], "queued"); err != nil {
		t.Fatal(err)
	}
	if !claim(t, runs, hostIDs[2], runIDs[2], &batchID) {
		t.Fatal("claim after the slot was released was refused")
	}
}

func TestUndispatchedBatchRunsWaitWhileTheBatchProgresses(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	batchID := uuid.NewString()
	if err := runs.CreateBatch(ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	var runIDs []string
	for range 2 {
		hostID := insertRebootTestHost(t, d)
		runID := uuid.NewString()
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{BatchID: &batchID}); err != nil {
			t.Fatal(err)
		}
		runIDs = append(runIDs, runID)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET created_at = NOW() - INTERVAL '30 hours' WHERE batch_id = $1`, batchID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'completed', completed_at = NOW() - INTERVAL '1 hour' WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	sweep := func() []string {
		msg := "expired"
		rows, err := d.Queries.MarkUndispatchedPatchRunsTimedOut(ctx, db.MarkUndispatchedPatchRunsTimedOutParams{
			DueBefore: pgtime.From(time.Now().Add(-24 * time.Hour)), BatchDueBefore: pgtime.From(time.Now().Add(-72 * time.Hour)), ErrorMessage: &msg,
		})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		return ids
	}
	if got := sweep(); len(got) != 0 {
		t.Fatalf("a batch run waiting behind a sibling that finished an hour ago was expired: %v", got)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET completed_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	if got := sweep(); len(got) != 1 || got[0] != runIDs[1] {
		t.Fatalf("a stalled batch must still expire: %v", got)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'running', started_at = NOW(), completed_at = NULL WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'queued', completed_at = NULL, created_at = NOW() - INTERVAL '50 hours' WHERE id = $1`, runIDs[1]); err != nil {
		t.Fatal(err)
	}
	if got := sweep(); len(got) != 0 {
		t.Fatalf("a batch run younger than the batch limit waits while a sibling runs: %v", got)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET created_at = NOW() - INTERVAL '80 hours' WHERE id = $1`, runIDs[1]); err != nil {
		t.Fatal(err)
	}
	if got := sweep(); len(got) != 1 || got[0] != runIDs[1] {
		t.Fatalf("a batch run older than the batch limit must expire however busy its siblings are: %v", got)
	}
}

func TestRebootFailedByTheRestartStillCompletes(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	hostID := insertRebootTestHost(t, d)
	boot := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)
	r, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourceManual, BootTimeBefore: &boot})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkSent(ctx, r.ID, &boot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MarkRebooting(ctx, r.ID, hostID, &boot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.End(ctx, r.ID, hostID, RebootStatusFailed, "connection reset"); err != nil {
		t.Fatal(err)
	}
	done, err := s.CompleteAfterBoot(ctx, hostID, time.Now().UTC())
	if err != nil || len(done) != 1 {
		t.Fatalf("a failure after rebooting must complete on a new boot: %v %v", done, err)
	}
	got, _ := s.Get(ctx, r.ID)
	if got.Status != RebootStatusCompleted || got.ErrorMessage != nil {
		t.Fatalf("reboot = %s %v", got.Status, got.ErrorMessage)
	}

	r2, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: RebootSourceManual, BootTimeBefore: &boot})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.End(ctx, r2.ID, hostID, RebootStatusFailed, "host offline"); err != nil {
		t.Fatal(err)
	}
	if done, _ := s.CompleteAfterBoot(ctx, hostID, time.Now().UTC()); len(done) != 0 {
		t.Fatal("a reboot that failed before the agent accepted it must stay failed")
	}
}

func TestRebootRescueNeedsABootAfterTheAck(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	hostID := insertRebootTestHost(t, d)
	boot := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)
	r := startedReboot(t, s, hostID, RebootSourceManual, 0, boot)
	if _, err := s.End(ctx, r.ID, hostID, RebootStatusFailed, "connection reset"); err != nil {
		t.Fatal(err)
	}
	if done, _ := s.CompleteAfterBoot(ctx, hostID, time.Now().Add(-time.Hour).UTC()); len(done) != 0 {
		t.Fatal("a boot from before the agent accepted the reboot must not complete it")
	}
	if done, _ := s.CompleteAfterBoot(ctx, hostID, time.Now().Add(7*24*time.Hour).UTC()); len(done) != 0 {
		t.Fatal("an unrelated boot a week later must leave the failed reboot alone")
	}
	if got, _ := s.Get(ctx, r.ID); got.Status != RebootStatusFailed {
		t.Fatalf("status %s, want failed", got.Status)
	}
	if done, _ := s.CompleteAfterBoot(ctx, hostID, time.Now().UTC()); len(done) != 1 {
		t.Fatal("a failure reported mid-restart, followed by a new boot, must complete the reboot")
	}
}

func startedReboot(t *testing.T, s *HostRebootsStore, hostID, source string, delay int, boot time.Time) *db.HostReboot {
	t.Helper()
	ctx := context.Background()
	r, err := s.Create(ctx, NewHostReboot{HostID: hostID, Source: source, DelaySeconds: delay, BootTimeBefore: &boot})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.MarkSent(ctx, r.ID, &boot); err != nil || !ok {
		t.Fatalf("MarkSent = %v %v", ok, err)
	}
	if ok, err := s.MarkRebooting(ctx, r.ID, hostID, &boot); err != nil || !ok {
		t.Fatalf("MarkRebooting = %v %v", ok, err)
	}
	return r
}

func TestBootLeavesCancelledRebootsCancelled(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	hostID := insertRebootTestHost(t, d)
	boot := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)

	var cancelled []string
	for range 2 {
		r := startedReboot(t, s, hostID, RebootSourceManual, 300, boot)
		if ok, err := s.End(ctx, r.ID, hostID, RebootStatusCancelled, ""); err != nil || !ok {
			t.Fatalf("cancel = %v %v", ok, err)
		}
		cancelled = append(cancelled, r.ID)
	}
	post := startedReboot(t, s, hostID, RebootSourcePatchRun, 60, boot)

	newBoot := time.Now().UTC().Truncate(time.Second)
	done, err := s.CompleteAfterBoot(ctx, hostID, newBoot)
	if err != nil || len(done) != 1 || done[0].ID != post.ID {
		t.Fatalf("the boot must complete only the post-patch reboot: %+v %v", done, err)
	}
	for _, id := range cancelled {
		if got, _ := s.Get(ctx, id); got.Status != RebootStatusCancelled {
			t.Fatalf("cancelled reboot %s became %s", id, got.Status)
		}
	}
	if done, _ := s.CompleteAfterBoot(ctx, hostID, newBoot); len(done) != 0 {
		t.Fatalf("the same boot seen again must complete nothing: %+v", done)
	}
}

func TestBootRescuesAFailedRebootOnlyInsideItsWindow(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	boot := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)

	late := insertRebootTestHost(t, d)
	r := startedReboot(t, s, late, RebootSourceManual, 60, boot)
	if _, err := s.End(ctx, r.ID, late, RebootStatusFailed, "connection reset"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE host_reboots SET rebooting_at = NOW() - INTERVAL '10 minutes' WHERE id = $1`, r.ID); err != nil {
		t.Fatal(err)
	}
	if done, _ := s.CompleteAfterBoot(ctx, late, time.Now().UTC()); len(done) != 0 {
		t.Fatalf("a boot after rebooting_at + delay + 2 min must leave the failure alone: %+v", done)
	}
	if got, _ := s.Get(ctx, r.ID); got.Status != RebootStatusFailed {
		t.Fatalf("status %s, want failed", got.Status)
	}

	inside := insertRebootTestHost(t, d)
	widened := startedReboot(t, s, inside, RebootSourceManual, 60, boot)
	if _, err := s.End(ctx, widened.ID, inside, RebootStatusFailed, "connection reset"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE host_reboots SET rebooting_at = NOW() - INTERVAL '5 minutes' WHERE id = $1`, widened.ID); err != nil {
		t.Fatal(err)
	}
	if done, _ := s.CompleteAfterBoot(ctx, inside, time.Now().UTC()); len(done) != 1 || done[0].ID != widened.ID {
		t.Fatalf("a boot within rebooting_at + delay + 5 min must complete the failure: %+v", done)
	}

	busy := insertRebootTestHost(t, d)
	failed := startedReboot(t, s, busy, RebootSourceManual, 60, boot)
	if _, err := s.End(ctx, failed.ID, busy, RebootStatusFailed, "connection reset"); err != nil {
		t.Fatal(err)
	}
	active := startedReboot(t, s, busy, RebootSourcePatchRun, 60, boot)
	newBoot := time.Now().UTC().Truncate(time.Second)
	done, err := s.CompleteAfterBoot(ctx, busy, newBoot)
	if err != nil || len(done) != 1 || done[0].ID != active.ID {
		t.Fatalf("the active reboot owns the boot: %+v %v", done, err)
	}
	if done, _ := s.CompleteAfterBoot(ctx, busy, newBoot); len(done) != 0 {
		t.Fatalf("a failure must not be rescued by a boot another reboot already claimed: %+v", done)
	}
	if got, _ := s.Get(ctx, failed.ID); got.Status != RebootStatusFailed {
		t.Fatalf("status %s, want failed", got.Status)
	}
}

func TestBatchSlotHeldUntilThePostPatchRebootIsWritten(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	batchID := uuid.NewString()
	if err := runs.CreateBatch(ctx, batchID, nil, 1, 0); err != nil {
		t.Fatal(err)
	}
	var hostIDs, runIDs []string
	for range 2 {
		hostID := insertRebootTestHost(t, d)
		runID := uuid.NewString()
		if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &CreateRunOpts{BatchID: &batchID, RebootPolicy: RebootPolicyAlways}); err != nil {
			t.Fatal(err)
		}
		hostIDs, runIDs = append(hostIDs, hostID), append(runIDs, runID)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET status = 'completed', started_at = NOW(), completed_at = NOW() WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	if claim(t, runs, hostIDs[1], runIDs[1], &batchID) {
		t.Fatal("a run that just completed and will reboot must hold its slot until its reboot row exists")
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET reboot_policy = 'never' WHERE id = $1`, runIDs[0]); err != nil {
		t.Fatal(err)
	}
	if !claim(t, runs, hostIDs[1], runIDs[1], &batchID) {
		t.Fatal("a completed run that will not reboot must free its slot")
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET started_at = NOW() WHERE id = $1`, runIDs[1]); err != nil {
		t.Fatal(err)
	}
	if err := runs.UndoDispatch(ctx, runIDs[1], "queued"); err != nil {
		t.Fatal(err)
	}
	if run, _ := runs.GetByID(ctx, runIDs[1]); run.Status != "running" {
		t.Fatalf("a run the agent started must not be reverted, got %s", run.Status)
	}
}

func TestReserveBatchSlotsGivesDistinctOffsets(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	batchID := uuid.NewString()
	if err := runs.CreateBatch(ctx, batchID, nil, 2, 30); err != nil {
		t.Fatal(err)
	}
	firsts := make(chan int, 8)
	for range 8 {
		go func() {
			f, err := runs.ReserveBatchSlots(ctx, batchID, 3)
			if err != nil {
				t.Error(err)
			}
			firsts <- f
		}()
	}
	seen := map[int]bool{}
	for range 8 {
		f := <-firsts
		if seen[f] || f%3 != 0 {
			t.Fatalf("offset %d reused or misaligned: %v", f, seen)
		}
		seen[f] = true
	}
	if open, err := runs.BatchHasOpenWork(ctx, batchID); err != nil || !open {
		t.Fatalf("a batch with no runs yet is open: %v %v", open, err)
	}
}

func TestPendingRebootVerdictUsesTheDatabaseClock(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	runs := NewPatchRunsStore(d)
	hostID := insertRebootTestHost(t, d)
	runID := uuid.NewString()
	if _, err := runs.CreateRun(ctx, runID, hostID, runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil,
		&CreateRunOpts{InitialStatus: "completed", RebootPolicy: RebootPolicyIfRequired}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(ctx, `UPDATE patch_runs SET completed_at = NOW() - INTERVAL '5 seconds', reboot_required = NULL WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if ok, err := runs.ResolvePendingReboot(ctx, runID, hostID, true, 10*time.Second); err != nil || ok {
		t.Fatalf("a report 10 s old predates a run completed 5 s ago: %v %v", ok, err)
	}
	if ok, err := runs.ResolvePendingReboot(ctx, runID, hostID, true, time.Second); err != nil || !ok {
		t.Fatalf("a report 1 s old follows a run completed 5 s ago: %v %v", ok, err)
	}
}

func TestConcurrentBootObservationsCompleteOneRow(t *testing.T) {
	d := pgtest.Open(t)
	ctx := context.Background()
	s := NewHostRebootsStore(d)
	boot := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)
	for range 20 {
		hostID := insertRebootTestHost(t, d)
		for range 2 {
			r := startedReboot(t, s, hostID, RebootSourceManual, 60, boot)
			if _, err := s.End(ctx, r.ID, hostID, RebootStatusFailed, "connection reset"); err != nil {
				t.Fatal(err)
			}
		}
		newBoot := time.Now().UTC().Truncate(time.Second)
		var wg sync.WaitGroup
		counts := make([]int, 2)
		errs := make([]error, 2)
		start := make(chan struct{})
		for i := range 2 {
			wg.Go(func() {
				<-start
				done, err := s.CompleteAfterBoot(ctx, hostID, newBoot)
				counts[i], errs[i] = len(done), err
			})
		}
		close(start)
		wg.Wait()
		if errs[0] != nil || errs[1] != nil {
			t.Fatalf("CompleteAfterBoot: %v %v", errs[0], errs[1])
		}
		var completed int
		if err := d.RawQueryRow(ctx, `SELECT COUNT(*) FROM host_reboots WHERE host_id = $1 AND status = 'completed'`, hostID).Scan(&completed); err != nil {
			t.Fatal(err)
		}
		if completed != 1 || counts[0]+counts[1] != 1 {
			t.Fatalf("one boot completed %d rows (returned %v)", completed, counts)
		}
	}
}
