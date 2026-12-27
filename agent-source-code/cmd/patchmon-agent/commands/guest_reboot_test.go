//go:build !windows

package commands

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"patchmon-agent/internal/hypervisor"
	"patchmon-agent/internal/packages"
	"patchmon-agent/internal/privileged"
)

func startBlockedSnapshot(t *testing.T) (release func()) {
	t.Helper()
	hv := &snapshotHypervisor{block: make(chan struct{}), started: make(chan struct{})}
	useHypervisor(t, hv, allowed)
	r, _ := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
	done := make(chan struct{})
	go func() {
		r.process(contractJob(t, "job_snapshot_create.json"))
		close(done)
	}()
	<-hv.started
	released := false
	release = func() {
		if !released {
			released = true
			close(hv.block)
			<-done
		}
	}
	t.Cleanup(release)
	return release
}

func TestARebootWaitsForAGuestSnapshot(t *testing.T) {
	resetPatchGuard(t)
	release := startBlockedSnapshot(t)
	g := startGuardedReboot(t.Context(), t)
	select {
	case <-g.asked:
		t.Fatal("the node was asked to restart while a snapshot was being taken")
	case r := <-g.reports:
		t.Fatalf("reported %+v while a snapshot was being taken", r)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := g.wait(t); err != nil || len(g.asked) != 1 {
		t.Fatalf("the reboot did not start after the snapshot: %v", err)
	}
}

func TestARebootThatWaitsForAGuestSnapshotCanBeCancelled(t *testing.T) {
	resetPatchGuard(t)
	fakeOutputServer(t)
	startBlockedSnapshot(t)
	ctx, ok := registerReboot(testRunID)
	if !ok {
		t.Fatal("reboot not registered")
	}
	done := make(chan struct{})
	go func() {
		handleRebootHost(ctx, testRunID, 5)
		close(done)
	}()
	handleRebootCancel(testRunID)
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("a cancelled reboot waits for the snapshot")
	}
}

func TestARebootSaysWhichGuestWorkItGaveUpOn(t *testing.T) {
	resetPatchGuard(t)
	startBlockedSnapshot(t)
	rebootPatchWait = 10 * time.Millisecond
	g := startGuardedReboot(t.Context(), t)
	if g.wait(t) == nil || len(g.asked) != 0 {
		t.Fatal("the node was asked to restart while a snapshot was being taken")
	}
	if r := <-g.reports; r.status != rebootFailed || !strings.Contains(r.message, "a snapshot of a guest is still being taken") {
		t.Fatalf("reported %+v", r)
	}
}

func TestASnapshotJobBehindAPendingRebootIsRefusedAtOnce(t *testing.T) {
	resetPatchGuard(t)
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	rebootsPending = func() bool { return true }
	for _, name := range []string{"job_snapshot_create.json", "job_snapshot_delete.json"} {
		r, js := newJobRunner(t, filepath.Join(t.TempDir(), "jobs.json"))
		r.process(contractJob(t, name))
		if got := js.finals(); hv.count() != 0 || len(got) != 1 || !strings.Contains(got[0], "provider_busy") || !strings.Contains(got[0], "about to restart") {
			t.Errorf("%s: %v", name, got)
		}
	}
	if activePatchRuns != 0 {
		t.Error("a refused job keeps the reboot waiting")
	}
}

func performTestReboot(ctx context.Context, t *testing.T, duringCountdown func()) (commands int, err error) {
	t.Helper()
	prevSleep, prevCommand := rebootSleep, runRebootCommand
	t.Cleanup(func() { rebootSleep, runRebootCommand = prevSleep, prevCommand })
	// A container has no reboot command, and performReboot looks for one first.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "shutdown"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	rebootSleep = func(context.Context, time.Duration) error { duringCountdown(); return nil }
	runRebootCommand = func(context.Context, []string) error { commands++; return nil }
	err = performReboot(ctx, 5, "")
	return commands, err
}

func TestNoRestartWhileASnapshotTaskOutlivesItsAgent(t *testing.T) {
	resetPatchGuard(t)
	useHypervisor(t, &snapshotHypervisor{}, allowed)
	prev := guestTaskRunning
	t.Cleanup(func() { guestTaskRunning = prev })
	for name, c := range map[string]struct {
		busy  bool
		err   error
		wants string
	}{
		"task running":   {true, nil, "a snapshot of a guest is still being taken"},
		"no answer":      {false, errors.New("no answer from systemd"), "no answer from systemd"},
		"nothing at all": {false, nil, ""},
	} {
		guestTaskRunning = func(context.Context) (bool, error) { return c.busy, c.err }
		n, err := performTestReboot(t.Context(), t, func() {})
		if c.wants == "" {
			if n != 1 || err != nil {
				t.Errorf("%s: %d restarts, %v", name, n, err)
			}
			continue
		}
		if n != 0 || err == nil || !strings.Contains(err.Error(), c.wants) {
			t.Errorf("%s: %d restarts, %v", name, n, err)
		}
	}
	ctx, disconnect := context.WithCancel(t.Context())
	guestTaskRunning = func(ctx context.Context) (bool, error) { return false, ctx.Err() }
	if n, err := performTestReboot(ctx, t, disconnect); n != 1 || err != nil {
		t.Errorf("the agent disconnected after the countdown: %d restarts, %v", n, err)
	}
	guestTaskRunning = prev
	guestMutating.Store(true)
	n, err := performTestReboot(t.Context(), t, func() {})
	guestMutating.Store(false)
	if n != 0 || err == nil {
		t.Errorf("the helper itself takes a snapshot: %d restarts, %v", n, err)
	}
}

func TestNoRestartWhileAPatchRunOutlivesItsAgent(t *testing.T) {
	resetPatchGuard(t)
	useHypervisor(t, &snapshotHypervisor{}, allowed)
	patch := func() (end func()) {
		started, release, done := make(chan struct{}), make(chan struct{}), make(chan error)
		go func() {
			done <- patchBesideNoSnapshot(context.WithoutCancel(t.Context()), false, func() error { close(started); <-release; return nil })
		}()
		<-started
		return func() {
			close(release)
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	end := patch()
	n, err := performTestReboot(t.Context(), t, func() {})
	end()
	if n != 0 || err == nil || err.Error() != msgPatchRunWaitEnd {
		t.Errorf("during the run: %d restarts, %v", n, err)
	}
	end = func() { t.Error("the countdown never ran") }
	n, err = performTestReboot(t.Context(), t, func() { end = patch() })
	end()
	if n != 0 || err == nil || err.Error() != msgPatchRunWaitEnd {
		t.Errorf("a run that started during the countdown: %d restarts, %v", n, err)
	}
	if n, err := performTestReboot(t.Context(), t, func() { patch()() }); n != 1 || err != nil {
		t.Errorf("after the run: %d restarts, %v", n, err)
	}
	if err := patchBesideNoSnapshot(t.Context(), true, func() error {
		n, err := performTestReboot(t.Context(), t, func() {})
		if n != 1 {
			t.Errorf("beside a dry run: %d restarts", n)
		}
		return err
	}); err != nil {
		t.Error(err)
	}
}

func TestNoSnapshotDuringTheCountdownOfARestart(t *testing.T) {
	resetPatchGuard(t)
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	for _, op := range []string{privileged.OpGuestSnapshotCreate, privileged.OpGuestSnapshotDelete} {
		name := map[string]string{privileged.OpGuestSnapshotCreate: "job_snapshot_create.json", privileged.OpGuestSnapshotDelete: "job_snapshot_delete.json"}[op]
		req, err := contractJob(t, name).request()
		if err != nil {
			t.Fatal(err)
		}
		n, err := performTestReboot(t.Context(), t, func() {
			if _, err := runGuestOperation(t.Context(), req, ""); hypervisor.CodeOf(err, "") != hypervisor.CodeProviderBusy {
				t.Errorf("%s during the countdown: %v", op, err)
			}
		})
		if n != 1 || err != nil || hv.count() != 0 {
			t.Errorf("%s: %d restarts, %v, %d calls", op, n, err, hv.count())
		}
	}
	req, _ := contractJob(t, "job_snapshot_create.json").request()
	if _, err := runGuestOperation(t.Context(), req, ""); err != nil {
		t.Errorf("after a restart that did not happen: %v", err)
	}
}

func TestNoPatchOfTheNodeWhileASnapshotTaskOutlivesItsAgent(t *testing.T) {
	resetPatchGuard(t)
	hv := &snapshotHypervisor{}
	useHypervisor(t, hv, allowed)
	prev := guestTaskRunning
	t.Cleanup(func() { guestTaskRunning = prev })
	for name, c := range map[string]struct {
		busy, dryRun bool
		err          error
		wants        string
	}{
		"task running":          {busy: true, wants: "so nothing was patched"},
		"no answer":             {err: errors.New("no answer from systemd"), wants: "no answer from systemd"},
		"nothing at all":        {},
		"dry run beside a task": {busy: true, dryRun: true},
	} {
		guestTaskRunning = func(context.Context) (bool, error) { return c.busy, c.err }
		patched := false
		err := patchBesideNoSnapshot(t.Context(), c.dryRun, func() error { patched = true; return nil })
		if patched != (c.wants == "") || patched != (err == nil) || err != nil && !strings.Contains(err.Error(), c.wants) {
			t.Errorf("%s: patched %t, %v", name, patched, err)
		}
	}
	guestTaskRunning = prev

	req, err := contractJob(t, "job_snapshot_create.json").request()
	if err != nil {
		t.Fatal(err)
	}
	if err := patchBesideNoSnapshot(t.Context(), false, func() error {
		if _, err := runGuestOperation(t.Context(), req, ""); hypervisor.CodeOf(err, "") != hypervisor.CodeProviderBusy {
			t.Errorf("a snapshot during the patch run: %v", err)
		}
		return nil
	}); err != nil || hv.count() != 0 {
		t.Errorf("%v, %d calls", err, hv.count())
	}
	if _, err := runGuestOperation(t.Context(), req, ""); err != nil {
		t.Errorf("after the patch run: %v", err)
	}
}

type preparingHypervisor struct {
	snapshotHypervisor
	during func()
}

func (h *preparingHypervisor) CreateSnapshot(context.Context, hypervisor.Identity, hypervisor.Snapshot) (hypervisor.Ref, error) {
	h.during()
	return hypervisor.Ref{}, nil
}

func TestStatusSaysCreatingFromTheFirstMomentOfACreate(t *testing.T) {
	resetPatchGuard(t)
	hv := &preparingHypervisor{}
	useHypervisor(t, hv, allowed)
	status, err := contractJob(t, "job_snapshot_status.json").request()
	if err != nil {
		t.Fatal(err)
	}
	ask := func(req *privileged.Request) string {
		t.Helper()
		res, err := runGuestOperation(t.Context(), req, "")
		st, ok := res.(hypervisor.State)
		if err != nil || !ok {
			t.Fatal(res, err)
		}
		if st.State == hypervisor.SnapshotCreating && (st.Thawed != nil || st.CanFreeze != nil || st.Problem != nil) {
			t.Errorf("says more than it knows: %+v", st)
		}
		return st.State
	}
	create, err := contractJob(t, "job_snapshot_create.json").request()
	if err != nil {
		t.Fatal(err)
	}
	asked := false
	hv.during = func() {
		asked = true
		if got := ask(status); got != hypervisor.SnapshotCreating {
			t.Errorf("while the snapshot is prepared: %s", got)
		}
		for name, change := range map[string]func(g *hypervisor.Identity, s *hypervisor.Snapshot){
			"another guest":    func(g *hypervisor.Identity, _ *hypervisor.Snapshot) { g.ExternalID = "105" },
			"another snapshot": func(_ *hypervisor.Identity, s *hypervisor.Snapshot) { s.Name = "patchmon-20261229T0200-00000000" },
		} {
			g, s := *status.Guest, *status.Snapshot
			change(&g, &s)
			if got := ask(&privileged.Request{Op: status.Op, Guest: &g, Snapshot: &s}); got != hypervisor.SnapshotAbsent {
				t.Errorf("%s: %s", name, got)
			}
		}
	}
	if _, err := runGuestOperation(t.Context(), create, ""); err != nil || !asked {
		t.Fatal(asked, err)
	}
	prev := proxmoxTaskRunning
	t.Cleanup(func() { proxmoxTaskRunning = prev })
	hv.during = func() {
		proxmoxTaskRunning = func(context.Context) (bool, error) { return true, nil }
		if got := ask(status); got != hypervisor.SnapshotAbsent {
			t.Errorf("the task runs, so the driver answers: %s", got)
		}
		proxmoxTaskRunning = func(context.Context) (bool, error) { return false, errors.New("no answer from systemd") }
		if got := ask(status); got != hypervisor.SnapshotCreating {
			t.Errorf("systemd does not answer: %s", got)
		}
		proxmoxTaskRunning = prev
	}
	if _, err := runGuestOperation(t.Context(), create, ""); err != nil {
		t.Fatal(asked, err)
	}
	if got := ask(status); got != hypervisor.SnapshotAbsent {
		t.Errorf("afterwards the guest itself is asked: %s", got)
	}
}

type deadlineHypervisor struct {
	snapshotHypervisor
	left time.Duration
}

func (h *deadlineHypervisor) CreateSnapshot(ctx context.Context, _ hypervisor.Identity, _ hypervisor.Snapshot) (hypervisor.Ref, error) {
	if at, ok := ctx.Deadline(); ok {
		h.left = time.Until(at)
	}
	return hypervisor.Ref{}, ctx.Err()
}

// The server asks for the outcome 11 minutes after it sent a create.
func TestACreateHasTenMinutesInTheHelperAlsoWithoutItsAgent(t *testing.T) {
	resetPatchGuard(t)
	hv := &deadlineHypervisor{}
	useHypervisor(t, hv, allowed)
	req, err := contractJob(t, "job_snapshot_create.json").request()
	if err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := runGuestOperation(gone, req, ""); err != nil || hv.left > 10*time.Minute || hv.left < 9*time.Minute {
		t.Errorf("%s left, %v", hv.left, err)
	}
}

func TestThePatchRequestGoesThroughTheSnapshotCheck(t *testing.T) {
	resetPatchGuard(t)
	prev := guestTaskRunning
	t.Cleanup(func() { guestTaskRunning = prev })
	guestTaskRunning = func(context.Context) (bool, error) { return true, nil }
	manager := packages.New(logger, packages.CacheRefreshConfig{}).DetectPackageManager()
	_, err := privilegedHandler(t.Context(), &privileged.Request{Op: privileged.OpPkgPatch, Manager: manager, Kind: privileged.KindNamed, Packages: []string{"pmt-none"}}, privileged.Grant{}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "so nothing was patched") {
		t.Errorf("%s: %v", manager, err)
	}
}
