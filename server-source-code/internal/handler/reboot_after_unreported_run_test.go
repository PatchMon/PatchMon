package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
