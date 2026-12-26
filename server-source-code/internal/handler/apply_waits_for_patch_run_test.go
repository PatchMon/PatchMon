package handler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtest"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func TestSettingsWaitUntilThePatchRunEnds(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	runs := store.NewPatchRunsStore(d)
	on := true
	start := func(t *testing.T, hostID string) string {
		t.Helper()
		id := uuid.NewString()
		if _, err := runs.CreateRun(f.ctx, id, hostID, id, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "running"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	end := func(t *testing.T, id string) {
		t.Helper()
		if _, err := runs.UpdateOutput(f.ctx, id, "linux", "completed", "done", ""); err != nil {
			t.Fatal(err)
		}
		if err := runs.MarkEndedByAgent(f.ctx, id); err != nil {
			t.Fatal(err)
		}
	}

	for name, leave := range map[string]func(t *testing.T, hostID, runID string){
		"running": func(*testing.T, string, string) {},
		"cancelled": func(t *testing.T, _, runID string) {
			if n, err := runs.Cancel(f.ctx, runID, "Cancelled by user"); err != nil || n != 1 {
				t.Fatalf("cancel: %d %v", n, err)
			}
		},
		"agent_disconnected": func(t *testing.T, hostID, _ string) {
			if n, err := runs.MarkRunsAgentDisconnected(f.ctx, hostID, "gone"); err != nil || n != 1 {
				t.Fatalf("disconnect: %d %v", n, err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			hostID := "wait-" + name
			f.host(hostID)
			f.pend(hostID, store.PendingConfigFields{DockerEnabled: &on})
			got := connectRecordingAgent(t, f.reg, "api-"+hostID, "")
			runID := start(t, hostID)
			leave(t, hostID, runID)

			rec := f.post(f.h.ApplyPendingConfig, "", "hostId", hostID)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivery":"queued_for_next_check_in"`) || !strings.Contains(rec.Body.String(), `"queued_reason":"patch_run"`) {
				t.Fatalf("apply during the run: %d %s", rec.Code, rec.Body.String())
			}
			f.h.DeliverOnReconnect(f.ctx, "api-"+hostID)
			f.h.DeliverOnCheckin(f.ctx, hostID, "api-"+hostID)
			if msgs := received(got); len(msgs) != 0 {
				t.Fatalf("sent %v during the run, and the agent restarts to apply it", msgs)
			}

			end(t, runID)
			f.h.DeliverOnCheckin(f.ctx, hostID, "api-"+hostID)
			select {
			case m := <-got:
				if m["type"] != "apply_config" {
					t.Fatalf("sent %v", m)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the settings were not sent once the run had ended")
			}
		})
	}
}

func TestSettingsGoOutWhenTheRunEndsWhileTheApplyIsRecorded(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	runs := store.NewPatchRunsStore(d)
	on := true
	f.host("ending")
	f.pend("ending", store.PendingConfigFields{DockerEnabled: &on})
	got := connectRecordingAgent(t, f.reg, "api-ending", "")
	runID := uuid.NewString()
	if _, err := runs.CreateRun(f.ctx, runID, "ending", runID, "patch_all", nil, nil, nil, false, nil, nil, nil, nil, &store.CreateRunOpts{InitialStatus: "running"}); err != nil {
		t.Fatal(err)
	}
	prev := beforeApplyRequested
	t.Cleanup(func() { beforeApplyRequested = prev })
	beforeApplyRequested = func() {
		if _, err := runs.UpdateOutput(f.ctx, runID, "linux", "completed", "done", ""); err != nil {
			t.Error(err)
		}
	}
	rec := f.post(f.h.ApplyPendingConfig, "", "hostId", "ending")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"delivery":"sent"`) {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	if msgs := received(got); len(msgs) != 1 || msgs[0]["type"] != "apply_config" {
		t.Fatalf("sent %v", msgs)
	}
}

func TestSettingsWaitUntilARebootIsOver(t *testing.T) {
	d := pgtest.OpenEmpty(t)
	f := newApplyFixture(t, d, d)
	reboots := store.NewHostRebootsStore(d)
	on := true
	for _, status := range []string{store.RebootStatusSent, store.RebootStatusRebooting} {
		t.Run(status, func(t *testing.T) {
			f.t = t
			hostID := "reboot-" + status
			f.host(hostID)
			f.pend(hostID, store.PendingConfigFields{DockerEnabled: &on})
			got := connectRecordingAgent(t, f.reg, "api-"+hostID, "")
			row, err := reboots.Create(f.ctx, store.NewHostReboot{HostID: hostID, Source: store.RebootSourceManual, Status: status, DelaySeconds: 60})
			if err != nil {
				t.Fatal(err)
			}
			rec := f.post(f.h.ApplyPendingConfig, "", "hostId", hostID)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queued_reason":"reboot"`) {
				t.Fatalf("apply during the countdown: %d %s", rec.Code, rec.Body.String())
			}
			f.h.DeliverOnCheckin(f.ctx, hostID, "api-"+hostID)
			f.h.DeliverOnReconnect(f.ctx, "api-"+hostID)
			if msgs := received(got); len(msgs) != 0 {
				t.Fatalf("sent %v during the countdown", msgs)
			}
			if ok, err := reboots.End(f.ctx, row.ID, hostID, store.RebootStatusCompleted, ""); err != nil || !ok {
				t.Fatalf("end: %v %v", ok, err)
			}
			f.h.DeliverOnReconnect(f.ctx, "api-"+hostID)
			if msgs := received(got); len(msgs) != 1 || msgs[0]["type"] != "apply_config" {
				t.Fatalf("after the reboot: %v", msgs)
			}
		})
	}
	hostID := "reboot-later"
	f.host(hostID)
	later := time.Now().Add(time.Hour)
	if _, err := reboots.Create(f.ctx, store.NewHostReboot{HostID: hostID, Source: store.RebootSourceManual, ScheduledAt: &later}); err != nil {
		t.Fatal(err)
	}
	if busy, err := f.h.hosts.AgentBusy(f.ctx, hostID); err != nil || busy != "" {
		t.Fatalf("a reboot scheduled for later holds the settings: %q %v", busy, err)
	}
	due := time.Now().Add(-time.Minute)
	for name, at := range map[string]*time.Time{"now": nil, "due": &due} {
		f.host("reboot-" + name)
		if _, err := reboots.Create(f.ctx, store.NewHostReboot{HostID: "reboot-" + name, Source: store.RebootSourceManual, ScheduledAt: at}); err != nil {
			t.Fatal(err)
		}
		if busy, err := f.h.hosts.AgentBusy(f.ctx, "reboot-"+name); err != nil || busy != store.AgentBusyRebooting {
			t.Fatalf("a queued reboot (%s) must hold the settings: %q %v", name, busy, err)
		}
	}
}

func TestTheEndOfARebootCallsTheHook(t *testing.T) {
	f := newPostPatchFixture(t)
	var ended []string
	f.h.reboots.WithRebootEndHook(func(ctx context.Context, hostID, apiID string) {
		busy, err := store.NewHostsStore(f.d).AgentBusy(ctx, hostID)
		ended = append(ended, fmt.Sprintf("%s %s %q %v", hostID, apiID, busy, err))
	})
	call := func(h http.HandlerFunc, hostID, rebootID, body string) int {
		t.Helper()
		rc := chi.NewRouteContext()
		rc.URLParams.Add("rebootId", rebootID)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, chi.RouteCtxKey, rc))
		req.Header.Set("X-API-ID", hostID)
		req.Header.Set("X-API-KEY", hostID)
		rec := httptest.NewRecorder()
		h(rec, req)
		return rec.Code
	}
	for _, status := range []string{store.RebootStatusCancelled, store.RebootStatusRefused, store.RebootStatusFailed} {
		hostID := newAgentHost(t, f.d)
		row, err := f.reboots.Create(f.ctx, store.NewHostReboot{HostID: hostID, Source: store.RebootSourceManual, Status: store.RebootStatusSent, DelaySeconds: 60})
		if err != nil {
			t.Fatal(err)
		}
		ended = nil
		if code := call(f.h.reboots.AgentStatus, hostID, row.ID, `{"status":"rebooting"}`); code != http.StatusOK || len(ended) != 0 {
			t.Fatalf("rebooting: %d, hook calls %v", code, ended)
		}
		want := hostID + " " + hostID + ` "" <nil>`
		if code := call(f.h.reboots.AgentStatus, hostID, row.ID, `{"status":"`+status+`","error":"no"}`); code != http.StatusOK || len(ended) != 1 || ended[0] != want {
			t.Fatalf("%s: %d, hook calls %v, want %q", status, code, ended, want)
		}
		if code := call(f.h.reboots.AgentStatus, hostID, row.ID, `{"status":"`+status+`"}`); code != http.StatusConflict || len(ended) != 1 {
			t.Fatalf("%s again: %d, hook calls %v", status, code, ended)
		}
	}

	hostID := newAgentHost(t, f.d)
	row, err := f.reboots.Create(f.ctx, store.NewHostReboot{HostID: hostID, Source: store.RebootSourceManual})
	if err != nil {
		t.Fatal(err)
	}
	ended = nil
	if code := call(f.h.reboots.Cancel, hostID, row.ID, ""); code != http.StatusOK || len(ended) != 1 || !strings.HasSuffix(ended[0], ` "" <nil>`) {
		t.Fatalf("cancelled before it was sent: %d, hook calls %v", code, ended)
	}
}

func TestEveryReportCallsTheCheckInHook(t *testing.T) {
	f := newPostPatchFixture(t)
	hostID := newAgentHost(t, f.d)
	var seen []string
	f.install.WithCheckinHook(func(_ context.Context, hostID, apiID string) { seen = append(seen, hostID+" "+apiID) })
	f.report(hostID, false)
	if len(seen) != 1 || seen[0] != hostID+" "+hostID {
		t.Fatalf("hook calls after a report = %v", seen)
	}
}

func TestTheEndOfARunCallsTheHook(t *testing.T) {
	f := newPostPatchFixture(t)
	var ended []string
	f.h.WithRunEndHook(func(_ context.Context, hostID, apiID string) { ended = append(ended, hostID+" "+apiID) })
	hostID := newAgentHost(t, f.d)
	runID := f.runningRun(hostID, store.RebootPolicyNever)
	f.complete(hostID, runID, `{"stage":"progress","output":"Setting up"}`)
	if len(ended) != 0 {
		t.Fatalf("progress ended the run: %v", ended)
	}
	f.complete(hostID, runID, `{"stage":"failed","error_message":"dpkg error"}`)
	if len(ended) != 1 || ended[0] != hostID+" "+hostID {
		t.Fatalf("hook calls = %v", ended)
	}
	runID = f.runningRun(hostID, store.RebootPolicyIfRequired)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
	if len(ended) != 1 {
		t.Fatal("whether a reboot follows is not known until the next report")
	}
	f.h.WithRunEndHook(func(ctx context.Context, hostID, _ string) {
		busy, err := store.NewHostsStore(f.d).AgentBusy(ctx, hostID)
		ended = append(ended, fmt.Sprint(busy, err))
	})
	hostID = newAgentHost(t, f.d)
	runID = f.runningRun(hostID, store.RebootPolicyAlways)
	f.complete(hostID, runID, `{"stage":"completed","output":"done"}`)
	if len(ended) != 2 || ended[1] != "reboot<nil>" {
		t.Fatalf("the hook must see the reboot that follows the run: %v", ended)
	}
}
