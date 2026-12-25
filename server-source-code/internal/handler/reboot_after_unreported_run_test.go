package handler

import (
	"net/http"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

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
		for _, stage := range []string{"completed", "failed", "cancelled"} {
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
