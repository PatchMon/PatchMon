package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/alicebob/miniredis/v2"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
)

func (f *policiesFixture) defaultCompliance(mode string) {
	f.t.Helper()
	f.exec(`UPDATE policies SET settings = jsonb_set(settings #- '{integrations,compliance_mode}', '{integrations}', (settings -> 'integrations') - 'compliance_mode' || $1::text::jsonb) WHERE is_default`, mode)
}

const hostCompliance = `SELECT CASE WHEN NOT compliance_enabled THEN 'off' WHEN compliance_on_demand_only THEN 'on_demand' ELSE 'scheduled' END
	|| ', override ' || COALESCE((SELECT settings -> 'integrations' ->> 'compliance_mode' FROM host_policy_overrides WHERE host_id = h.id), 'none')
	|| ', pending ' || (SELECT count(*) FROM host_pending_config WHERE host_id = h.id) FROM hosts h WHERE friendly_name = $1`

func TestANewHostStartsWithThePolicysCompliance(t *testing.T) {
	f := newPoliciesFixture(t)
	f.group("sched")
	f.group("plain")
	p := f.create(`{"name":"S","settings":{"version":1,"integrations":{"compliance_mode":"scheduled"}}}`)
	f.assign(p.ID, "group", "sched")
	hosts := store.NewHostsStore(f.d)
	hh := NewHostsHandler(hosts, store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), hosts, store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{})
	e := &enrolFixture{t: t, d: f.d, hosts: hosts, h: h}
	id, key, secret := e.token(100, 0)

	for _, tc := range []struct{ def, group, toggle, want string }{
		{`{"compliance_mode":"on_demand"}`, "", "token", "on_demand, override none, pending 0"},
		{`{"compliance_mode":"off"}`, "", "token", "off, override none, pending 0"},
		{`{"compliance_mode":"scheduled"}`, "", "token", "scheduled, override none, pending 0"},
		{`{}`, "", "token", "on_demand, override none, pending 0"},
		{`{"compliance_mode":"off"}`, "sched", "token", "scheduled, override none, pending 0"},
		{`{"compliance_mode":"off"}`, "plain", "token", "off, override none, pending 0"},
		{`{"compliance_mode":"on_demand"}`, "", "true", "scheduled, override scheduled, pending 0"},
		{`{"compliance_mode":"on_demand"}`, "", "false", "off, override off, pending 0"},
		{`{"compliance_mode":"scheduled"}`, "", "true", "scheduled, override none, pending 0"},
		{`{"compliance_mode":"off"}`, "", "false", "off, override none, pending 0"},
		{`{}`, "", "true", "scheduled, override none, pending 0"},
		{`{}`, "", "false", "off, override none, pending 0"},
		{`{"compliance_mode":"on_demand"}`, "sched", "false", "scheduled, override none, pending 0"},
		{`{"compliance_mode":"on_demand"}`, "", "absent", "on_demand, override none, pending 0"},
		{`{}`, "", "absent", "off, override none, pending 0"},
	} {
		name := strings.Join([]string{tc.def, tc.group, tc.toggle}, " ")
		t.Run(name, func(t *testing.T) {
			f.defaultCompliance(tc.def)
			if tc.toggle == "token" {
				f.exec(`UPDATE auto_enrollment_tokens SET default_host_group_id = NULLIF($2, '') WHERE id = $1`, id, tc.group)
				body, _ := json.Marshal(map[string]string{"friendly_name": name, "machine_id": "m-" + name})
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(body))).WithContext(f.ctx)
				req.Header.Set("X-Auto-Enrollment-Key", key)
				req.Header.Set("X-Auto-Enrollment-Secret", secret)
				rec := httptest.NewRecorder()
				if h.Enroll(rec, req); rec.Code != http.StatusCreated {
					t.Fatalf("enrol: %d %s", rec.Code, rec.Body.String())
				}
			} else {
				body := map[string]any{"friendly_name": name}
				if tc.group != "" {
					body["hostGroupIds"] = []string{tc.group}
				}
				if tc.toggle != "absent" {
					body["compliance_enabled"] = tc.toggle == "true"
				}
				raw, _ := json.Marshal(body)
				if rec := f.do(hh.Create, http.MethodPost, "/", string(raw)); rec.Code != http.StatusCreated {
					t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
				}
			}
			if got := f.text(hostCompliance, name); got != tc.want {
				t.Errorf("%s, want %s", got, tc.want)
			}
		})
	}
}

type agentSockets struct {
	t   *testing.T
	reg *agentregistry.Registry
	got map[string]chan string
}

func (a *agentSockets) connect(apiID string) {
	a.t.Helper()
	serverSide := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil); err == nil {
			serverSide <- c
		}
	}))
	a.t.Cleanup(srv.Close)
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		a.t.Fatal(err)
	}
	conn := <-serverSide
	a.t.Cleanup(func() { _ = client.Close(); _ = conn.Close() })
	got := make(chan string, 100)
	a.got[apiID] = got
	go func() {
		for {
			_, b, err := client.ReadMessage()
			if err != nil {
				return
			}
			got <- strings.TrimSpace(string(b))
		}
	}()
	a.reg.Register(apiID, false, "")
	a.reg.SetConnection(apiID, conn)
}

func (a *agentSockets) want(what, apiID, msg string) {
	a.t.Helper()
	wait := 5 * time.Second
	if msg == "" {
		wait = 150 * time.Millisecond
	}
	var got string
	select {
	case got = <-a.got[apiID]:
	case <-time.After(wait):
	}
	if got != msg {
		a.t.Errorf("%s: %s got %q, want %q", what, apiID, got, msg)
	}
}

func intervalMessage(minutes string) string {
	return `{"compliance_scan_interval":` + minutes + `,"type":"settings_update"}`
}

func TestAgentsAreToldTheirOwnPolicysIntervalOnce(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, id := range []string{"a", "b", "ondemand", "offline"} {
		f.host(id)
	}
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = (id = 'ondemand'), compliance_interval_sent = CASE WHEN id <> 'ondemand' THEN 1440 END`)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '1440') WHERE is_default`)
	f.group("g", "a")
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	for _, id := range []string{"a", "b", "ondemand"} {
		agents.connect(id)
	}
	sender := NewScanIntervals(f.d, agents.reg)
	f.h.flips.UseScanIntervals(sender)
	nobody := func(what string) {
		t.Helper()
		for id := range agents.got {
			agents.want(what, id, "")
		}
	}
	for _, id := range []string{"a", "b", "ondemand"} {
		sender.Reconnected(f.ctx, id)
	}
	nobody("reconnecting with the interval it already has")

	p := f.create(`{"name":"Often","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":120}}}`)
	nobody("a policy without hosts")
	f.assign(p.ID, "group", "g")
	agents.want("assigned", "a", intervalMessage("120"))
	nobody("assigned, everyone else")
	f.update(p.ID, `{"name":"Renamed","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":120}}}`)
	nobody("a rename")
	f.update(p.ID, `{"name":"Often","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":180}}}`)
	agents.want("policy edited", "a", intervalMessage("180"))
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":60}}}`, "hostId", "a"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	agents.want("override set", "a", intervalMessage("60"))
	if rec := f.do(f.h.DeleteOverride, http.MethodDelete, "/", "", "hostId", "a"); rec.Code != http.StatusNoContent {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	agents.want("override cleared", "a", intervalMessage("180"))
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).WithVulnScanFlips(f.h.flips)
	if rec := f.do(hh.UpdateGroups, http.MethodPut, "/", `{"groupIds":[]}`, "hostId", "a"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	agents.want("left the group", "a", intervalMessage("1440"))
	f.update("policy-default", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":300}}}`)
	agents.want("Default edited", "a", intervalMessage("300"))
	agents.want("Default edited", "b", intervalMessage("300"))
	nobody("Default edited, the on-demand host")

	if got := f.text(`SELECT string_agg(id || ':' || COALESCE(compliance_interval_sent::text, 'unknown'), ' ' ORDER BY id) FROM hosts`); got != "a:300 b:300 offline:1440 ondemand:unknown" {
		t.Errorf("on record: %s", got)
	}
	agents.connect("offline")
	sender.Reconnected(f.ctx, "offline")
	agents.want("connects later", "offline", intervalMessage("300"))
	f.exec(`UPDATE hosts SET compliance_on_demand_only = false WHERE id = 'ondemand'`)
	sender.Reconnected(f.ctx, "ondemand")
	agents.want("switched to scheduled", "ondemand", intervalMessage("300"))
	nobody("nothing is left to send")
}

func TestTheOldComplianceSettingsWriteTheDefaultPolicy(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.host("a")
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false, compliance_interval_sent = 1440`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	agents.connect("a")
	f.h.flips.UseScanIntervals(NewScanIntervals(f.d, agents.reg))
	sh := NewSettingsHandlerWithConfig(store.NewSettingsStore(f.d), nil, nil, agents.reg, "", &config.Config{}, &config.ResolvedConfig{}).
		WithPolicies(store.NewPoliciesStore(f.d), store.NewPermissionsStore(f.d), store.NewAuditLogsStore(f.d), f.h.flips)
	patch := func(body string) *httptest.ResponseRecorder {
		return f.do(sh.Update, http.MethodPatch, "/settings", body)
	}
	const def = `SELECT COALESCE(settings -> 'integrations' ->> 'compliance_mode', 'unset') || ' ' || COALESCE(settings -> 'integrations' ->> 'compliance_scan_interval_minutes', 'unset') FROM policies WHERE is_default`
	const old = `SELECT default_compliance_mode || ' ' || compliance_scan_interval FROM settings`

	rec := patch(`{"default_compliance_mode":"enabled","compliance_scan_interval":360,"update_interval":45}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"compliance_scan_interval":360`) || !strings.Contains(rec.Body.String(), `"default_compliance_mode":"enabled"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if d, o := f.text(def), f.text(old); d != "scheduled 360" || o != "enabled 360" {
		t.Errorf("Default %s, old columns %s", d, o)
	}
	agents.want("the interval", "a", intervalMessage("360"))
	select {
	case m := <-agents.got["a"]:
		if !strings.Contains(m, `"update_interval":45`) || strings.Contains(m, "compliance_scan_interval") {
			t.Errorf("the other settings must not carry an interval, which restarts the scan timer: %s", m)
		}
	case <-time.After(5 * time.Second):
		t.Error("the agent was not told the update interval")
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = $1 AND details::jsonb ->> 'name' = 'Default' AND details::jsonb ->> 'policy_id' = 'policy-default' AND details::jsonb -> 'settings_after' -> 'integrations' ->> 'compliance_mode' = 'scheduled'`, auditEventPolicyUpdated); n != 1 {
		t.Errorf("%d audit rows", n)
	}
	for mode, want := range map[string]string{"disabled": "off", "on-demand": "on_demand", "enabled": "scheduled"} {
		if rec := patch(`{"defaultComplianceMode":"` + mode + `"}`); rec.Code != http.StatusOK || f.text(def) != want+" 360" || f.text(old) != mode+" 360" {
			t.Errorf("%s: %d, Default %s, old columns %s", mode, rec.Code, f.text(def), f.text(old))
		}
	}
	if rec := patch(`{"default_compliance_mode":"sometimes"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown mode: %d", rec.Code)
	}
	before := f.text(def)
	if rec := patch(`{"compliance_scan_interval":5}`); rec.Code != http.StatusOK || f.text(def) != before {
		t.Errorf("an interval out of range is left out, as before: %d %s", rec.Code, f.text(def))
	}

	f.as("settings-only")
	mode := map[string]string{"off": "disabled", "on_demand": "on-demand", "scheduled": "enabled"}[strings.Fields(before)[0]]
	if rec := patch(`{"compliance_scan_interval":360,"default_compliance_mode":"` + mode + `","update_interval":50}`); rec.Code != http.StatusOK {
		t.Errorf("sending the stored values back: %d %s", rec.Code, rec.Body.String())
	}
	rec = patch(`{"compliance_scan_interval":720,"update_interval":55}`)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "integrations_permission_required") {
		t.Errorf("without can_manage_hosts: %d %s", rec.Code, rec.Body.String())
	}
	if f.text(def) != before || f.text(`SELECT update_interval::text FROM settings`) != "50" {
		t.Error("a refused request saved something")
	}
}

func TestAPolicyEditKeepsTheOldComplianceSettingsInStep(t *testing.T) {
	f := newPoliciesFixture(t)
	f.exec(`UPDATE settings SET default_compliance_mode = 'on-demand', compliance_scan_interval = 1440`)
	const old = `SELECT default_compliance_mode || ' ' || compliance_scan_interval FROM settings`
	f.update("policy-default", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":{"compliance_mode":"scheduled","compliance_scan_interval_minutes":600}}}`)
	if got := f.text(old); got != "enabled 600" {
		t.Errorf("after Default changed: %s", got)
	}
	p := f.create(`{"name":"P","settings":{"version":1}}`)
	f.update(p.ID, `{"name":"P","settings":{"version":1,"integrations":{"compliance_mode":"off","compliance_scan_interval_minutes":60}}}`)
	if got := f.text(old); got != "enabled 600" {
		t.Errorf("another policy changed them: %s", got)
	}
}

func TestIntegrationsOnAnEmptyGroupNeedManageHosts(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.group("empty")
	f.group("scans")
	p := f.create(`{"name":"Scans","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":60}}}`)
	f.assign(p.ID, "group", "scans")
	assignment := f.text(`SELECT id FROM policy_assignments`)
	refused := func(what string, rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "integrations_permission_required") {
			t.Errorf("%s: %d %s", what, rec.Code, rec.Body.String())
		}
	}
	f.as("policies-only")
	refused("assign", f.assign(p.ID, "group", "empty"))
	refused("unassign", f.do(f.h.RemoveAssignment, http.MethodDelete, "/", "", "policyId", p.ID, "assignmentId", assignment))
	refused("change", f.do(f.h.Update, http.MethodPut, "/", `{"name":"Scans","settings":{"version":1,"integrations":{"compliance_scan_interval_minutes":90}}}`, "policyId", p.ID))
	refused("delete", f.do(f.h.Delete, http.MethodDelete, "/", "", "policyId", p.ID))

	f.as("settings-only")
	h := NewAutoEnrollmentHandler(store.NewAutoEnrollmentStore(f.d), store.NewHostGroupsStore(f.d), store.NewHostsStore(f.d), store.NewSettingsStore(f.d), &fakePresence{seen: map[string]bool{}}, slog.New(slog.DiscardHandler), &config.Config{}).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d)))
	refused("token", f.do(h.Create, http.MethodPost, "/", `{"token_name":"t","default_host_group_id":"scans"}`))
	if rec := f.do(h.Create, http.MethodPost, "/", `{"token_name":"t","default_host_group_id":"empty"}`); rec.Code != http.StatusCreated {
		t.Errorf("a token for a group without such a policy: %d %s", rec.Code, rec.Body.String())
	}
}

func TestManyAgentsAreToldOverTime(t *testing.T) {
	f := newPoliciesFixture(t)
	reg := agentregistry.New()
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, updated_at, api_id, api_key, compliance_enabled, compliance_on_demand_only, compliance_interval_sent)
		SELECT 'h' || n, 'h' || n, 'linux', '1', NOW(), 'h' || n, 'h' || n, true, false, 1440 FROM generate_series(1, 600) n`)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`)
	for i := range 500 {
		reg.Register("h"+strconv.Itoa(i+1), false, "")
	}
	mr := miniredis.RunT(t)
	opt := asynq.RedisClientOpt{Addr: mr.Addr()}
	client, inspector := asynq.NewClient(opt), asynq.NewInspector(opt)
	t.Cleanup(func() { _ = client.Close(); _ = inspector.Close() })
	s := NewScanIntervals(f.d, reg).WithQueue(client)
	waiting := func() []*asynq.TaskInfo {
		t.Helper()
		tasks, err := inspector.ListScheduledTasks(queue.QueueContextWork, asynq.PageSize(2000))
		if err != nil {
			t.Fatal(err)
		}
		return tasks
	}
	began := time.Now()
	s.Send(f.ctx)
	s.Send(f.ctx)
	tasks := waiting()
	if len(tasks) != 500 {
		t.Fatalf("%d tasks for 500 connected agents of 600, asked twice", len(tasks))
	}
	perMinute := map[int]int{}
	for _, task := range tasks {
		perMinute[int(task.NextProcessAt.Sub(began)/time.Minute)]++
	}
	for minute, n := range perMinute {
		if minute < 0 || minute > 50 || n > 30 {
			t.Errorf("minute %d has %d agents; 500 agents are spread over 50 minutes", minute, n)
		}
	}
	if len(perMinute) < 45 {
		t.Errorf("the agents are told in only %d different minutes", len(perMinute))
	}
	s.Reconnected(f.ctx, "h1")
	if n := len(waiting()); n != 500 {
		t.Errorf("an agent that reconnects while it waits is queued again: %d tasks", n)
	}
	reg.Register("h600", false, "")
	s.Reconnected(f.ctx, "h600")
	if n := len(waiting()); n != 501 {
		t.Errorf("an agent that connects later is not queued: %d tasks", n)
	}
	f.exec(`UPDATE hosts SET compliance_interval_sent = 360`)
	s.Reconnected(f.ctx, "h599")
	if n := len(waiting()); n != 501 {
		t.Errorf("an agent that already has the interval was queued: %d tasks", n)
	}
}

func TestApplySendsAnIntervalThatWasOnlyAssumed(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, id := range []string{"known", "assumed", "offline", "ondemand"} {
		f.host(id)
	}
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = (id = 'ondemand'), compliance_interval_sent = 1440, compliance_interval_sent_at = CASE WHEN id = 'known' THEN NOW() END`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	for _, id := range []string{"known", "assumed", "ondemand"} {
		agents.connect(id)
	}
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, agents.reg, nil, store.NewPendingConfigStore(f.d), f.d, nil).
		WithScanIntervals(NewScanIntervals(f.d, agents.reg)).WithAudit(store.NewAuditLogsStore(f.d))
	state := func(id, want string) {
		t.Helper()
		rec := f.do(f.h.EffectivePolicy, http.MethodGet, "/", "", "hostId", id)
		var out struct {
			State json.RawMessage `json:"compliance_scan_interval_state"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || string(out.State) != want {
			t.Errorf("%s: %s %v, want %s", id, out.State, err, want)
		}
	}
	apply := func(id string, code int, says string) {
		t.Helper()
		if rec := f.do(hh.ApplyPendingConfig, http.MethodPost, "/", "", "hostId", id); rec.Code != code || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body.String())
		}
	}
	const sent, unknown = `{"state":"sent","agent_minutes":1440}`, `{"state":"unknown","agent_minutes":null}`
	state("known", sent)
	state("assumed", unknown)
	state("ondemand", "")

	apply("known", http.StatusBadRequest, "No pending configuration changes")
	agents.want("its timer must keep running", "known", "")
	apply("assumed", http.StatusOK, "scan interval was sent")
	agents.want("Apply", "assumed", intervalMessage("1440"))
	state("assumed", sent)
	apply("assumed", http.StatusBadRequest, "No pending")
	agents.want("a second Apply", "assumed", "")
	apply("ondemand", http.StatusBadRequest, "No pending")
	agents.want("not on a schedule", "ondemand", "")
	apply("offline", http.StatusOK, "when it next connects")
	state("offline", `{"state":"waiting","agent_minutes":null}`)
	if n := f.auditCount(auditEventPendingConfigApplied); n != 2 {
		t.Errorf("%d audit rows for two sends", n)
	}
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`)
	state("known", `{"state":"waiting","agent_minutes":1440}`)
}
