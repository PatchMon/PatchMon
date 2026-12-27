package msp_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"

	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
)

func (x *actors) agentReports(run, stage string) {
	x.r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://a.example.com/api/v1/patching/runs/"+run+"/output", strings.NewReader(`{"stage":"`+stage+`","output":"done","reboot_required":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-ID", x.r.alpha.apis[1])
	req.Header.Set("X-API-KEY", testPassword)
	rec := httptest.NewRecorder()
	x.r.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		x.r.t.Fatalf("the agent's report: %d %s", rec.Code, rec.Body)
	}
}

// afterRun starts a run, lets change happen, ends the run and returns what became of the reboot that follows it.
func (x *actors) afterRun(token, policy string, change func(run string)) string {
	x.r.t.Helper()
	x.r.exec(`UPDATE patch_runs SET status = 'completed' WHERE host_id = $1`, x.host)
	x.r.exec(`DELETE FROM host_reboots`)
	run := x.trigger(token, x.host, `,"reboot_policy":"`+policy+`"`)
	x.r.exec(`UPDATE patch_runs SET status = 'running', started_at = NOW() WHERE id = $1`, run)
	change(run)
	x.agentReports(run, "completed")
	id := x.value(`SELECT id FROM host_reboots WHERE host_id = $1 AND patch_run_id = $2 AND source = 'patch_run' AND status = 'queued'`, x.host, run)
	if id == "" {
		x.r.t.Fatal("the run queued no reboot")
	}
	return x.dispatchReboot(id)
}

// dispatchReboot runs the queue's job for a reboot once and returns what became of it.
func (x *actors) dispatchReboot(id string) string {
	x.r.t.Helper()
	payload, err := json.Marshal(queue.RebootHostPayload{HostID: x.host, ApiID: x.r.alpha.apis[1], RebootID: id})
	if err != nil {
		x.r.t.Fatal(err)
	}
	h := queue.NewRebootHostHandler(x.r.reg, x.r.d, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := h.ProcessTask(x.r.t.Context(), asynq.NewTask(queue.TypeRebootHost, payload)); err != nil {
		x.r.t.Fatal(err)
	}
	return x.value(`SELECT status || ': ' || COALESCE(error_message, '') FROM host_reboots WHERE id = $1`, id)
}

func (x *actors) connectAgent() <-chan string {
	x.r.t.Helper()
	connected := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			x.r.t.Error(err)
			return
		}
		x.r.reg.Register(x.r.alpha.apis[1], true, "")
		x.r.reg.SetConnection(x.r.alpha.apis[1], c)
		close(connected)
	}))
	x.r.t.Cleanup(srv.Close)
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		x.r.t.Fatal(err)
	}
	x.r.t.Cleanup(func() { _ = c.Close() })
	<-connected
	got := make(chan string, 10)
	go func() {
		for {
			_, m, err := c.ReadMessage()
			if err != nil {
				return
			}
			got <- string(m)
		}
	}()
	return got
}

func TestTheRebootAfterAClientsRunIsCheckedAgain(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	x.r.exec(`UPDATE hosts SET api_key = $2 WHERE id = $1`, x.host, x.r.hash)
	agent := x.connectAgent()
	for _, policy := range []string{"always", "if_required"} {
		for _, ch := range x.changes() {
			got := x.afterRun(x.me, policy, func(string) { x.each(ch.do, func(sql string) { x.r.exec(sql) }) })
			if !strings.HasPrefix(got, "failed: The client user who asked for this") {
				t.Errorf("%s, %s: the reboot is %s", policy, ch.name, got)
			}
			x.each(ch.undo, func(sql string) { x.r.exec(sql) })
			x.r.exec(`UPDATE user_sessions SET is_revoked = false`)
		}
	}
	select {
	case m := <-agent:
		t.Errorf("the agent was told %s", m)
	case <-time.After(300 * time.Millisecond):
	}
	for name, tc := range map[string]struct {
		token  string
		change func(run string)
	}{
		"client": {x.me, func(string) {}},
		"staff":  {x.staff, func(string) {}},
		"policy": {x.staff, func(run string) {
			x.r.exec(`UPDATE patch_runs SET triggered_by_user_id = NULL, requested_by_user_id_snapshot = NULL, policy_snapshot = '{"source":"policy"}' WHERE id = $1`, run)
		}},
	} {
		if got := x.afterRun(tc.token, "always", tc.change); got != "sent: " {
			t.Errorf("%s: the reboot is %s", name, got)
		}
		select {
		case m := <-agent:
			if !strings.Contains(m, `"reboot_host"`) {
				t.Errorf("%s: the agent was told %s", name, m)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: no reboot reached the agent", name)
		}
	}
}

func TestARebootThatStaffChoseNeedsARequesterWithAccess(t *testing.T) {
	x := newActors(t)
	x.r.exec(`UPDATE role_permissions SET can_reboot_hosts = false WHERE role = 'patcher'`)
	code, out, body := x.post(x.staff, "/patching/runs/"+x.trigger(x.me, x.host, "")+"/approve", `{"reboot_policy":"always"}`)
	if code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, body)
	}
	x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, patch_run_id, created_at, updated_at) VALUES ('after', $1, 'queued', 'patch_run', $2, NOW(), NOW())`, x.host, out["patch_run_id"])
	for access, refused := range map[bool]bool{true: false, false: true} {
		x.r.exec(`UPDATE msp_client_users SET may_act = $1`, access)
		if got, err := x.r.hook.RebootRefusal(t.Context(), x.r.d.RawQueryRow, "after"); err != nil || (got != "") != refused {
			t.Errorf("access %v: %q %v", access, got, err)
		}
	}
}

func TestARebootThatWaitsIsCheckedAgainWhenItsTurnComes(t *testing.T) {
	x := newActors(t)
	x.secondPerson(false)
	agent := x.connectAgent()
	run := x.trigger(x.me, x.host, "")
	for source, column := range map[string]string{"patch_run": "patch_run_id", "manual": "requested_by_user_id"} {
		id, by := uuid.NewString(), map[string]string{"patch_run": run, "manual": x.meID}[source]
		x.r.exec(`UPDATE patch_runs SET status = 'cancelled', started_at = NOW(), agent_end_pending = true WHERE id = $1`, run)
		x.r.exec(`INSERT INTO host_reboots (id, host_id, status, source, `+column+`, created_at, updated_at) VALUES ($1, $2, 'queued', $3, $4, NOW(), NOW())`, id, x.host, source, by)
		if got := x.dispatchReboot(id); got != "queued: " {
			t.Errorf("%s, while the run ends: %s", source, got)
		}
		x.r.exec(`UPDATE msp_client_users SET may_act = false WHERE user_id = $1`, x.meID)
		x.r.exec(`UPDATE patch_runs SET agent_end_pending = false WHERE id = $1`, run)
		if got := x.dispatchReboot(id); !strings.HasPrefix(got, "failed: The client user who asked for this") {
			t.Errorf("%s, after the right was taken: %s", source, got)
		}
		x.r.exec(`UPDATE msp_client_users SET may_act = true WHERE user_id = $1`, x.meID)
	}
	select {
	case m := <-agent:
		t.Errorf("the agent was told %s", m)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestAClientStopsARunThatHasStarted(t *testing.T) {
	x := newActors(t)
	x.r.exec(`UPDATE hosts SET api_key = $2 WHERE id = $1`, x.host, x.r.hash)
	asked := x.trigger(x.me, x.host, "")
	code, out, body := x.post(x.staff, "/patching/runs/"+asked+"/approve", `{}`)
	run, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || run == "" {
		t.Fatalf("approve: %d %s", code, body)
	}
	x.r.exec(`UPDATE patch_runs SET status = 'running', started_at = NOW() WHERE id = $1`, run)
	reboot := func(when string, status int) {
		t.Helper()
		code, out, body := x.post(x.me, "/hosts/"+x.host+"/reboot", `{}`)
		held, _ := out["held_by"].(map[string]any)
		if code != status || (status == http.StatusConflict) != (held["patch_run_id"] == run) {
			t.Errorf("a reboot %s: %d %s", when, code, body)
		}
	}
	sees := func(when, status string, stopping bool) {
		t.Helper()
		if got := x.runs(x.mate)[run]; got["status"] != status || got["stopping"] != stopping || got["own"] != true {
			t.Errorf("%s: status %v, stopping %v, own %v", when, got["status"], got["stopping"], got["own"])
		}
	}
	sees("at work", "running", false)
	reboot("while the run is at work", http.StatusConflict)
	if code, out, body := x.post(x.me, "/patching/runs/"+run+"/stop", `{}`); code != http.StatusOK || out["ok"] != true {
		t.Fatalf("stop: %d %s", code, body)
	}
	sees("stopped, the agent has not answered", "cancelled", true)
	reboot("before the agent has reported the end", http.StatusConflict)
	if code, _, body := x.post(x.me, "/patching/runs/"+run+"/stop", `{}`); code != http.StatusConflict {
		t.Errorf("stop again: %d %s", code, body)
	}
	code, out, body = x.post(x.me, "/patching/runs/"+run+"/retry", `{}`)
	again, _ := out["patch_run_id"].(string)
	if code != http.StatusOK || x.value(`SELECT status FROM patch_runs WHERE id = $1`, again) != "pending_approval" {
		t.Errorf("a retry while the run is stopping, where the policy wants a second person: %d %s", code, body)
	}
	reboot("with a retry that waits for approval", http.StatusConflict)
	x.agentReports(run, "cancelled")
	sees("the agent reported the end", "cancelled", false)
	if got := x.value(`SELECT status FROM patch_runs WHERE id = $1`, again); got != "pending_approval" {
		t.Errorf("the end of the stopped run made its retry %s", got)
	}
	if code, out, body := x.post(x.mate, "/patching/runs/"+again+"/approve", `{}`); code != http.StatusForbidden || out["code"] != "staff_approval_required" {
		t.Errorf("a colleague approves the retry: %d %s", code, body)
	}
	reboot("after the end", http.StatusAccepted)
}
