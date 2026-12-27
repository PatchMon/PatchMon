package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

func TestAHeldRebootNamesTheRunItWaitsFor(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	host := mustHost(t, f.d, hostID)
	if _, err := f.h.reboots.schedule(f.ctx, host, rebootRequest{source: store.RebootSourceManual}); err != nil {
		t.Fatalf("%+v", err.Body)
	}
	runID := f.runningRun(hostID, store.RebootPolicyNever)
	if n, err := f.runs.Cancel(f.ctx, runID, "Cancelled by user"); err != nil || n != 1 {
		t.Fatalf("cancel: %d %v", n, err)
	}
	list := func() map[string]any {
		t.Helper()
		rc := chi.NewRouteContext()
		rc.URLParams.Add("hostId", hostID)
		rec := httptest.NewRecorder()
		f.h.reboots.List(rec, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc)))
		var body struct {
			Reboots []map[string]any `json:"reboots"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body.Reboots) != 1 {
			t.Fatalf("%d %s %v", rec.Code, rec.Body.String(), err)
		}
		return body.Reboots[0]
	}
	held, _ := list()["held_by"].(map[string]any)
	if held["patch_run_id"] != runID || held["status"] != "cancelled" || held["until"] == nil {
		t.Fatalf("held_by = %v", held)
	}
	if _, err := f.h.reboots.schedule(f.ctx, host, rebootRequest{source: store.RebootSourceManual}); err == nil || !strings.Contains(fmt.Sprint(err.Body["error"]), "was stopped") || err.Body["held_by"] == nil {
		t.Fatalf("409 = %+v", err)
	}
	f.complete(hostID, runID, `{"stage":"cancelled","output":"stopped"}`)
	if held := list()["held_by"]; held != nil {
		t.Fatalf("still held by %v after the agent reported the end", held)
	}
}

func TestRebootWaitsUntilTheAgentReportsTheEndOfARun(t *testing.T) {
	leave := map[string]func(t *testing.T, f *postPatchFixture, hostID, runID string){
		"cancelled": func(t *testing.T, f *postPatchFixture, _, runID string) {
			if n, err := f.runs.Cancel(f.ctx, runID, "Cancelled by user"); err != nil || n != 1 {
				t.Fatalf("cancel: %d %v", n, err)
			}
		},
		"agent_disconnected": func(t *testing.T, f *postPatchFixture, hostID, _ string) {
			if n, err := f.runs.MarkRunsAgentDisconnected(f.ctx, hostID, "gone"); err != nil || n != 1 {
				t.Fatalf("disconnect: %d %v", n, err)
			}
		},
	}
	f := newPostPatchFixture(t)
	reboot := func(hostID string) *runRequestError {
		_, err := f.h.reboots.schedule(f.ctx, mustHost(t, f.d, hostID), rebootRequest{source: store.RebootSourceManual})
		return err
	}
	for status, prep := range leave {
		for _, stage := range []string{"completed", "failed", "cancelled", "interrupted"} {
			t.Run(status+", then "+stage, func(t *testing.T) {
				hostID := newAgentHost(t, f.d)
				runID := f.runningRun(hostID, store.RebootPolicyNever)
				prep(t, f, hostID, runID)
				if err := reboot(hostID); err == nil || err.Status != http.StatusConflict {
					t.Fatalf("reboot before the agent reported the end: %+v, want 409", err)
				}
				f.complete(hostID, runID, `{"stage":"progress","output":"Setting up linux-image"}`)
				if err := reboot(hostID); err == nil {
					t.Fatal("a progress report does not end the run")
				}
				f.complete(hostID, runID, `{"stage":"`+stage+`","output":"done"}`)
				if err := reboot(hostID); err != nil {
					t.Fatalf("reboot after the agent reported the end: %+v", err.Body)
				}
			})
		}
	}
}

func TestAnInterruptedRunKeepsItsOutputAndFails(t *testing.T) {
	f := newPostPatchFixture(t)
	hub := patchstream.NewHub()
	f.h.hub = hub
	var ended []string
	f.h.onRunEnd = func(_ context.Context, hostID, _ string) { ended = append(ended, hostID) }
	const report = `{"stage":"interrupted","error_message":"The agent or the host stopped during this patch run."}`
	for name, tc := range map[string]struct {
		osType, status, want string
		event                bool
	}{
		"disconnected":         {"linux", "agent_disconnected", "failed", true},
		"stalled":              {"linux", "timed_out", "failed", true},
		"still running":        {"linux", "running", "failed", true},
		"on Windows":           {"windows", "agent_disconnected", "failed", true},
		"stopped by a user":    {"linux", "cancelled", "cancelled", false},
		"completed before":     {"linux", "completed", "completed", false},
		"failed before":        {"linux", "failed", "failed", false},
		"waiting to be resent": {"linux", "queued", "queued", false},
	} {
		t.Run(name, func(t *testing.T) {
			hostID := newAgentHost(t, f.d)
			runID := f.runningRun(hostID, store.RebootPolicyIfRequired)
			if _, err := f.d.Exec(f.ctx, `UPDATE hosts SET os_type = $2 WHERE id = $1`, hostID, tc.osType); err != nil {
				t.Fatal(err)
			}
			if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = $2, shell_output = 'Setting up libc6', error_message = 'earlier', agent_end_pending = true,
				completed_at = CASE WHEN $2 IN ('running', 'queued') THEN NULL ELSE TIMESTAMP '2026-01-02 03:04:05' END WHERE id = $1`, runID, tc.status); err != nil {
				t.Fatal(err)
			}
			events, stop := hub.Subscribe(runID)
			defer stop()
			ended = nil

			f.complete(hostID, runID, report)

			run, err := f.runs.GetWithOutput(f.ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			wantError := "earlier"
			if tc.event {
				wantError = "The agent or the host stopped during this patch run."
			}
			if run.Status != tc.want || run.ShellOutput != "Setting up libc6" || run.ErrorMessage == nil || *run.ErrorMessage != wantError || run.AgentEndPending {
				t.Fatalf("status %s, output %q, error %v, still waiting %v", run.Status, run.ShellOutput, run.ErrorMessage, run.AgentEndPending)
			}
			if tc.event && (run.FailureCause == nil || *run.FailureCause != "interrupted" || run.FailureEvidence == nil || *run.FailureEvidence != wantError || run.RebootRequired != nil || !run.CompletedAt.Valid) {
				t.Fatalf("cause %v, reboot required %v, completed %v", run.FailureCause, run.RebootRequired, run.CompletedAt)
			}
			if tc.status != "running" && tc.status != "queued" && !run.CompletedAt.Time.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
				t.Fatalf("the time it ended became %v", run.CompletedAt.Time)
			}
			if len(ended) != 1 || ended[0] != hostID {
				t.Fatalf("waiting settings: %v", ended)
			}
			select {
			case e := <-events:
				if !tc.event || e.Type != patchstream.EventDone || e.Stage != "failed" {
					t.Fatalf("event %+v", e)
				}
			default:
				if tc.event {
					t.Fatal("an open run page was not told")
				}
			}
		})
	}
}

func TestARunThatIsStoppingHoldsTheHostUntilItsEnd(t *testing.T) {
	f := newPostPatchFixture(t)
	reboot := func(hostID string) *runRequestError {
		_, err := f.h.reboots.schedule(f.ctx, mustHost(t, f.d, hostID), rebootRequest{source: store.RebootSourceManual})
		return err
	}
	get := func(runID string) map[string]any {
		t.Helper()
		run, err := f.runs.GetByID(f.ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		return patchRunToResponse(run)
	}

	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyNever)
	if get(runID)["stopping"] != false {
		t.Fatal("a running run is not stopping")
	}
	f.complete(hostID, runID, `{"stage":"stopping"}`)
	if got := get(runID); got["status"] != "running" || got["stopping"] != true {
		t.Fatalf("status %v, stopping %v", got["status"], got["stopping"])
	}
	if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Queries.MarkPatchRunsTimedOut(f.ctx, db.MarkPatchRunsTimedOutParams{StaleBefore: pgtime.From(time.Now().UTC().Add(-time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if got := get(runID); got["status"] != "timed_out" {
		t.Fatalf("status %v", got["status"])
	}
	if err := reboot(hostID); err == nil || err.Status != http.StatusConflict {
		t.Fatalf("reboot while the package manager finishes: %+v, want 409", err)
	}
	f.complete(hostID, runID, `{"stage":"failed","output":"done","error_message":"Stopped by the agent"}`)
	if got := get(runID); got["status"] != "failed" || got["stopping"] != false {
		t.Fatalf("status %v, stopping %v", got["status"], got["stopping"])
	}
	if err := reboot(hostID); err != nil {
		t.Fatalf("reboot after the end: %+v", err.Body)
	}

	hostID = newAgentHost(t, f.d)
	runID = f.runningRun(hostID, store.RebootPolicyNever)
	if n, err := f.runs.Cancel(f.ctx, runID, "Cancelled by user"); err != nil || n != 1 {
		t.Fatalf("cancel: %d %v", n, err)
	}
	if got := get(runID); got["stopping"] != true {
		t.Fatalf("a run a user stopped: stopping %v", got["stopping"])
	}
	f.complete(hostID, runID, `{"stage":"cancelled","output":"done"}`)
	f.complete(hostID, runID, `{"stage":"stopping"}`)
	if got := get(runID); got["status"] != "cancelled" || got["stopping"] != false {
		t.Fatalf("after its end: status %v, stopping %v", got["status"], got["stopping"])
	}
}

func TestALateResultClearsTheTextOfTheLostRun(t *testing.T) {
	f := newPostPatchFixture(t)
	for name, tc := range map[string]struct {
		status, osType, stage, report string
		dryRun                        bool
		want                          string
	}{
		"completed after a disconnect":  {status: "agent_disconnected", osType: "linux", stage: "completed"},
		"completed after a timeout":     {status: "timed_out", osType: "linux", stage: "completed"},
		"on Windows":                    {status: "agent_disconnected", osType: "windows", stage: "completed"},
		"dry run":                       {status: "agent_disconnected", osType: "linux", stage: "dry_run_completed", dryRun: true},
		"never lost":                    {status: "running", osType: "linux", stage: "completed", want: "earlier"},
		"completed with a text its own": {status: "agent_disconnected", osType: "windows", stage: "completed", report: "1 skipped", want: "1 skipped"},
	} {
		t.Run(name, func(t *testing.T) {
			hostID := newAgentHost(t, f.d)
			runID := f.runningRun(hostID, store.RebootPolicyNever)
			if _, err := f.d.Exec(f.ctx, `UPDATE hosts SET os_type = $2 WHERE id = $1`, hostID, tc.osType); err != nil {
				t.Fatal(err)
			}
			if _, err := f.d.Exec(f.ctx, `UPDATE patch_runs SET status = $2, dry_run = $3, error_message = 'earlier' WHERE id = $1`, runID, tc.status, tc.dryRun); err != nil {
				t.Fatal(err)
			}
			f.complete(hostID, runID, `{"stage":"`+tc.stage+`","output":"done","error_message":"`+tc.report+`"}`)
			run, err := f.runs.GetByID(f.ctx, runID)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if run.ErrorMessage != nil {
				got = *run.ErrorMessage
			}
			if want := map[bool]string{true: "validated", false: "completed"}[tc.dryRun]; run.Status != want || got != tc.want {
				t.Fatalf("status %s, text %q, want %s and %q", run.Status, got, want, tc.want)
			}
		})
	}
}
