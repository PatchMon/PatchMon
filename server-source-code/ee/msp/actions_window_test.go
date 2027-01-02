package msp_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/handler"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// window opens the host's policy window half an hour ago, or closes it until three days from now. It lasts an hour.
func (x *actors) window(open bool) {
	at, days := time.Now().UTC().Add(-30*time.Minute), `[0,1,2,3,4,5,6]`
	if !open {
		at = at.AddDate(0, 0, 3)
		days = string(must(json.Marshal([]int{int(at.Weekday())})))
	}
	x.r.exec(`UPDATE policies SET settings = settings || jsonb_build_object('approval', jsonb_build_object('approver_must_differ', false), 'schedule',
		jsonb_build_object('trigger', 'recurring', 'recurrence', 'weekly', 'weekdays', $1::text::jsonb, 'window_start', $2::text, 'window_minutes', 60, 'timezone', 'UTC'))`, days, at.Format("15:04"))
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func (x *actors) free() {
	x.r.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id = $1`, x.host)
	x.r.exec(`DELETE FROM host_reboots`)
}

func (x *actors) outside(on bool) {
	x.r.exec(`UPDATE msp_clients SET act_outside_window = $1`, on)
}

func TestAClientKeepsToTheMaintenanceWindow(t *testing.T) {
	x := newActors(t)
	x.window(true)
	run := x.trigger(x.me, x.host, "")
	if got := x.value(`SELECT dispatch_deadline BETWEEN (NOW() AT TIME ZONE 'UTC') AND (NOW() AT TIME ZONE 'UTC') + interval '31 minutes' FROM patch_runs WHERE id = $1`, run); got != "true" {
		t.Errorf("the run may start after the window: %s", got)
	}
	states := map[string]string{"approve": "pending_approval", "retry": "failed"}
	for _, tc := range []struct {
		when              string
		open, outside, ok bool
	}{{"closed", false, false, false}, {"closed, may act outside", false, true, true}, {"open", true, false, true}} {
		x.window(tc.open)
		x.outside(tc.outside)
		for _, a := range attempts(x.host, run) {
			if a.name == "decline" || a.name == "stop" {
				continue
			}
			x.free()
			if st := states[a.name]; st != "" {
				x.r.exec(`UPDATE patch_runs SET status = $2, retried_as_run_id = NULL, dispatch_deadline = NULL WHERE id = $1`, run, st)
			}
			code, out, body := x.post(x.me, a.path, a.body)
			if tc.ok || a.name == "dry run" {
				if code != http.StatusOK && code != http.StatusAccepted {
					t.Errorf("%s, %s: %d %s", tc.when, a.name, code, body)
				}
				continue
			}
			w, _ := out["maintenance_window"].(map[string]any)
			if code != http.StatusConflict || out["code"] != "outside_window" || w["open"] != false || w["opens_at"] == nil || !strings.Contains(body, "It opens on ") {
				t.Errorf("%s, %s: %d %s", tc.when, a.name, code, body)
			}
		}
		for page, sees := range map[string]bool{"/dashboard/hosts/" + x.host: !tc.outside, "/patching/runs/" + run: !tc.outside} {
			var got map[string]any
			_ = json.Unmarshal(x.r.do(x.me, http.MethodGet, "/api/v1"+page, "").Body.Bytes(), &got)
			w, shown := got["maintenance_window"].(map[string]any)
			if shown != sees || shown && w["open"] != tc.open {
				t.Errorf("%s, %s shows %v", tc.when, page, got["maintenance_window"])
			}
		}
	}
	x.window(true)
	x.free()
	if code, out, body := x.post(x.me, "/hosts/"+x.host+"/reboot", `{"delay_seconds":3600}`); code != http.StatusConflict || out["code"] != "window_ends_first" {
		t.Errorf("a reboot after the end: %d %s", code, body)
	}
	x.window(false)
	x.trigger(x.staff, x.host, "")
	x.free()
	if code, _, body := x.post(x.staff, "/hosts/"+x.host+"/reboot", `{}`); code != http.StatusAccepted {
		t.Errorf("staff reboot: %d %s", code, body)
	}
}

func TestAWaitingClientRunOrRebootKeepsToTheWindow(t *testing.T) {
	x := newActors(t)
	x.window(true)
	agent := x.connectAgent()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	closed := handler.NewSchedulerPatchingHandler(x.r.d, &config.Config{}, nil, nil, nil, log).ClosedWindow
	runs := queue.NewRunPatchHandler(x.r.reg, store.NewPatchRunsStore(x.r.d), nil, nil, log).WithDefaultDB(x.r.d).WithClosedWindow(closed)
	reboots := queue.NewRebootHostHandler(x.r.reg, x.r.d, nil, nil, nil, log).WithClosedWindow(closed)
	const refused = ": The host's maintenance window is closed. It opens on "
	for _, tc := range []struct {
		name, token   string
		open, outside bool
		approvedBy    string
		refused       bool
	}{
		{"closed meanwhile", x.me, false, false, "", true},
		{"approved by a colleague", x.me, false, false, "mate", true},
		{"approved by staff", x.me, false, false, "boss", false},
		{"may act outside", x.me, false, true, "", false},
		{"open", x.me, true, false, "", false},
		{"staff", x.staff, false, false, "", false},
	} {
		x.window(true)
		x.outside(true)
		x.free()
		run, reboot := x.trigger(tc.token, x.host, ""), uuid.NewString()
		x.r.exec(`UPDATE patch_runs SET approved_by_user_id = (SELECT id FROM users WHERE username = $2) WHERE id = $1`, run, tc.approvedBy)
		x.window(tc.open)
		x.outside(tc.outside)
		payload, _ := json.Marshal(queue.RunPatchPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], PatchRunID: run, PatchType: "patch_package"})
		if err := runs.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRunPatch, payload)); err != nil {
			t.Fatal(err)
		}
		if got := x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM patch_runs WHERE id = $1`, run); strings.HasPrefix(got, "cancelled"+refused) != tc.refused {
			t.Errorf("%s: the run is %s", tc.name, got)
		}
		x.r.exec(`UPDATE patch_runs SET status = 'completed' WHERE id = $1`, run)
		if tc.approvedBy != "" {
			continue
		}
		x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, requested_by_user_id, created_at, updated_at) SELECT $1, $2, 'queued', 'manual', triggered_by_user_id, NOW(), NOW() FROM patch_runs WHERE id = $3`, reboot, x.host, run)
		payload, _ = json.Marshal(queue.RebootHostPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], RebootID: reboot})
		if err := reboots.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRebootHost, payload)); err != nil {
			t.Fatal(err)
		}
		if got := x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM host_reboots WHERE id = $1`, reboot); strings.HasPrefix(got, "failed"+refused) != tc.refused {
			t.Errorf("%s: the reboot is %s", tc.name, got)
		}
	}
	x.window(false)
	x.free()
	run, after := x.trigger(x.staff, x.host, ""), uuid.NewString()
	x.r.exec(`UPDATE patch_runs SET status = 'completed', triggered_by_user_id = $2, policy_snapshot = policy_snapshot || jsonb_build_object('client_id', $3::text) WHERE id = $1`, run, x.meID, x.r.alpha.clientID)
	x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, created_at, updated_at) VALUES ($1, $2, 'queued', 'patch_run', $3, NOW(), NOW())`, after, x.host, run)
	payload, _ := json.Marshal(queue.RebootHostPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], RebootID: after})
	if err := reboots.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRebootHost, payload)); err != nil {
		t.Fatal(err)
	}
	if got := x.value(`SELECT status FROM host_reboots WHERE id = $1`, after); got != "sent" {
		t.Errorf("the reboot after a run that started in the window is %s", got)
	}
	_ = agent
}

func TestARequestThatWaitsForApprovalOutlivesTheWindow(t *testing.T) {
	x := newActors(t)
	x.window(true)
	x.secondPerson(true)
	approve := func(token, run string) (int, map[string]any, string) {
		return x.post(token, "/patching/runs/"+run+"/approve", `{}`)
	}
	run := x.trigger(x.me, x.host, "")
	if got := x.value(`SELECT concat_ws(' ', status, dispatch_deadline) FROM patch_runs WHERE id = $1`, run); got != "pending_approval" {
		t.Errorf("the request: %s", got)
	}
	x.window(false)
	x.secondPerson(true)
	code, out, body := approve(x.staff, run)
	if code != http.StatusOK || x.value(`SELECT concat_ws(' ', status, dispatch_deadline) FROM patch_runs WHERE id = $1`, out["patch_run_id"]) != "queued" {
		t.Errorf("staff approve after the window: %d %s", code, body)
	}

	x.window(true)
	x.free()
	run = x.trigger(x.me, x.host, "")
	x.r.exec(`UPDATE patch_runs SET status = 'pending_approval', dispatch_deadline = NULL, approval_required_by_policy = false WHERE id = $1`, run)
	x.window(false)
	if code, out, body := approve(x.mate, run); code != http.StatusConflict || out["code"] != "outside_window" {
		t.Errorf("a colleague approves after the window: %d %s", code, body)
	}
	x.window(true)
	code, out, body = approve(x.mate, run)
	if code != http.StatusOK || x.value(`SELECT dispatch_deadline IS NOT NULL FROM patch_runs WHERE id = $1`, out["patch_run_id"]) != "true" {
		t.Errorf("a colleague approves in the window: %d %s", code, body)
	}
}

func TestADelayedRebootHeldInTheQueueStillHasToFitTheWindow(t *testing.T) {
	x := newActors(t)
	x.window(true)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	closed := handler.NewSchedulerPatchingHandler(x.r.d, &config.Config{}, nil, nil, nil, log).ClosedWindow
	reboots := queue.NewRebootHostHandler(x.r.reg, x.r.d, nil, nil, nil, log).WithClosedWindow(closed)
	x.connectAgent()
	for delay, want := range map[int]string{60: "sent: ", 3600: "failed: The host's maintenance window ends before this would happen"} {
		x.free()
		id := uuid.NewString()
		x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, requested_by_user_id, delay_seconds, created_at, updated_at) VALUES ($1, $2, 'queued', 'manual', $3, $4, NOW(), NOW())`, id, x.host, x.meID, delay)
		payload, _ := json.Marshal(queue.RebootHostPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], RebootID: id})
		if err := reboots.ProcessTask(t.Context(), asynq.NewTask(queue.TypeRebootHost, payload)); err != nil {
			t.Fatal(err)
		}
		if got := x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM host_reboots WHERE id = $1`, id); !strings.HasPrefix(got, want) {
			t.Errorf("a delay of %d seconds: %s", delay, got)
		}
	}
}
