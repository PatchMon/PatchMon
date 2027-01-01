package handler

import (
	"bytes"
	"context"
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
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"golang.org/x/crypto/bcrypt"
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
	// server holds the server's end of each connection.
	server map[string]*websocket.Conn
	// before runs before each look at what an agent got.
	before func()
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
	if a.server == nil {
		a.server = map[string]*websocket.Conn{}
	}
	a.server[apiID] = conn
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
	if a.before != nil {
		a.before()
	}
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

// passes runs the background work that is due now and in the next minutes.
type passes struct {
	t     *testing.T
	f     *policiesFixture
	reg   *agentregistry.Registry
	asked int
}

func (p *passes) EnqueueContext(context.Context, *asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	p.asked++
	return nil, nil
}

func (p *passes) run() {
	p.t.Helper()
	for now := time.Now(); p.asked > 0; now = now.Add(time.Minute) {
		p.asked = 0
		left, err := queue.ScanIntervalsPass(p.f.ctx, p.f.d, p.reg, "", now)
		if err != nil {
			p.t.Fatal(err)
		}
		if left {
			p.asked++
		}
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
	background := &passes{t: t, f: f, reg: agents.reg}
	sender := NewScanIntervals(f.d, agents.reg).WithQueue(background)
	f.h.flips.UseScanIntervals(sender)
	agents.before = background.run
	nobody := func(what string) {
		t.Helper()
		for id := range agents.got {
			agents.want(what, id, "")
		}
	}
	for _, id := range []string{"a", "b", "ondemand"} {
		sender.Connected(f.ctx, id)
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
	sender.Connected(f.ctx, "offline")
	agents.want("connects later", "offline", intervalMessage("300"))
	f.exec(`UPDATE hosts SET compliance_on_demand_only = false WHERE id = 'ondemand'`)
	sender.Connected(f.ctx, "ondemand")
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
	background := &passes{t: t, f: f, reg: agents.reg}
	f.h.flips.UseScanIntervals(NewScanIntervals(f.d, agents.reg).WithQueue(background))
	agents.before = background.run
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
	select {
	case m := <-agents.got["a"]:
		if !strings.Contains(m, `"update_interval":45`) || strings.Contains(m, "compliance_scan_interval") {
			t.Errorf("the other settings must not carry an interval, which restarts the scan timer: %s", m)
		}
	case <-time.After(5 * time.Second):
		t.Error("the agent was not told the update interval")
	}
	agents.want("the interval", "a", intervalMessage("360"))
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

func TestApplySendsAKnownIntervalOnlyWhenAsked(t *testing.T) {
	f := newPoliciesFixture(t)
	for _, id := range []string{"known", "assumed", "offline", "ondemand"} {
		f.host(id)
	}
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = (id = 'ondemand'), compliance_interval_sent = 1440, compliance_interval_sent_at = CASE WHEN id = 'known' THEN NOW() END`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	for _, id := range []string{"known", "assumed", "ondemand"} {
		agents.connect(id)
	}
	background := &passes{t: t, f: f, reg: agents.reg}
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, agents.reg, nil, store.NewPendingConfigStore(f.d), f.d, nil).
		WithScanIntervals(NewScanIntervals(f.d, agents.reg).WithQueue(background)).WithAudit(store.NewAuditLogsStore(f.d))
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
	send := func(path, id string, code int, says string) {
		t.Helper()
		if rec := f.do(hh.ApplyPendingConfig, http.MethodPost, path, "", "hostId", id); rec.Code != code || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body.String())
		}
	}
	apply := func(id string, code int, says string) { t.Helper(); send("/", id, code, says) }
	resend := func(id string, code int, says string) {
		t.Helper()
		send("/?resend_scan_interval=true", id, code, says)
	}
	const nothing = ""
	state("known", nothing)
	state("assumed", nothing)
	state("ondemand", nothing)

	apply("known", http.StatusBadRequest, "No pending configuration changes")
	agents.want("a script that applies often must not stop its scans", "known", "")
	for range 2 {
		resend("known", http.StatusOK, "scan interval was sent")
		agents.want("asked to resend", "known", intervalMessage("1440"))
	}
	f.exec(`UPDATE hosts SET compliance_interval_sending_at = NOW() WHERE id = 'known'`)
	resend("known", http.StatusOK, `"delivery":"sending","message":"The compliance scan interval is already being sent to the agent"`)
	agents.want("another sender is telling it", "known", "")
	if background.asked != 1 {
		t.Errorf("%d passes queued in case the other sender stops", background.asked)
	}
	f.exec(`UPDATE hosts SET compliance_interval_sending_at = NOW() - interval '61 seconds' WHERE id = 'known'`)
	background.run()
	agents.want("the other sender stopped", "known", intervalMessage("1440"))
	f.exec(`UPDATE hosts SET compliance_interval_recheck_at = NOW() WHERE id = 'known'`)
	resend("known", http.StatusOK, "scan interval was sent")
	agents.want("its agent is about to start", "known", intervalMessage("1440"))
	state("known", `{"state":"waiting","agent_minutes":null}`)
	f.exec(`UPDATE hosts SET compliance_interval_recheck_at = NULL, compliance_interval_sent = 1440 WHERE id = 'known'`)
	apply("assumed", http.StatusOK, "scan interval was sent")
	agents.want("Apply", "assumed", intervalMessage("1440"))
	state("assumed", nothing)
	apply("assumed", http.StatusBadRequest, "No pending")
	agents.want("a second Apply", "assumed", "")
	resend("ondemand", http.StatusBadRequest, "No pending")
	agents.want("not on a schedule", "ondemand", "")
	apply("offline", http.StatusOK, "when it next connects")
	state("offline", `{"state":"waiting","agent_minutes":null}`)
	if n := f.auditCount(auditEventPendingConfigApplied); n != 6 {
		t.Errorf("%d audit rows for six applies", n)
	}
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`)
	state("known", `{"state":"waiting","agent_minutes":1440}`)
}

func TestSendingTheSettingsBackChangesNoCompliance(t *testing.T) {
	f := newPoliciesFixture(t)
	f.roles()
	f.host("a")
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false`)
	sh := NewSettingsHandlerWithConfig(store.NewSettingsStore(f.d), nil, nil, nil, "", &config.Config{}, &config.ResolvedConfig{}).
		WithPolicies(store.NewPoliciesStore(f.d), store.NewPermissionsStore(f.d), store.NewAuditLogsStore(f.d), f.h.flips)
	put := func(integrations string) {
		t.Helper()
		f.as("superadmin")
		f.update("policy-default", `{"name":"Default","description":"Applies to every host that no other policy covers.","settings":{"version":1,"integrations":`+integrations+`}}`)
		f.exec(`DELETE FROM host_pending_config`)
	}
	for name, integrations := range map[string]string{
		"both set":            `{"compliance_mode":"scheduled","compliance_scan_interval_minutes":600}`,
		"cleared":             `{}`,
		"only the mode":       `{"compliance_mode":"off"}`,
		"only the interval":   `{"compliance_scan_interval_minutes":90}`,
		"after another value": `{"compliance_mode":"on_demand"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f.t = t
			put(integrations)
			for _, role := range []string{"settings-only", "superadmin"} {
				f.as(role)
				const def = `SELECT settings::text || updated_at FROM policies WHERE is_default`
				before := f.text(def)
				var got map[string]any
				if err := json.Unmarshal(f.do(sh.Get, http.MethodGet, "/settings", "").Body.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				body, _ := json.Marshal(map[string]any{"default_compliance_mode": got["default_compliance_mode"], "compliance_scan_interval": got["compliance_scan_interval"], "update_interval": 30})
				if rec := f.do(sh.Update, http.MethodPatch, "/settings", string(body)); rec.Code != http.StatusOK {
					t.Fatalf("%s: %d %s", role, rec.Code, rec.Body.String())
				}
				if after := f.text(def); after != before || f.count(`SELECT count(*) FROM host_pending_config`) != 0 {
					t.Errorf("%s: sending back %s changed the Default policy:\n%s\n%s", role, body, before, after)
				}
			}
		})
	}
}

func TestALostIntervalIsSentAgain(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false, compliance_interval_sent = 1440, compliance_interval_sent_at = NOW() - interval '1 day'`)
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', '360') WHERE is_default`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	agents.connect("a")
	background := &passes{t: t, f: f, reg: agents.reg}
	s := NewScanIntervals(f.d, agents.reg).WithQueue(background)
	agents.before = background.run
	s.Changed(f.ctx)
	agents.want("the change", "a", intervalMessage("360"))

	for what, lost := range map[string]func(){
		"the connection ends right after the send": func() { s.Disconnected(f.ctx, "a") },
		"the server stops right after the send":    func() {},
	} {
		f.exec(`UPDATE hosts SET compliance_interval_resent = NULL`)
		lost()
		s.Connected(f.ctx, "a")
		agents.want(what, "a", intervalMessage("360"))
	}
	f.exec(`UPDATE hosts SET compliance_interval_sent_at = NOW() - interval '3 minutes'`)
	s.Disconnected(f.ctx, "a")
	if n := f.count(`SELECT count(*) FROM hosts WHERE compliance_interval_sent = 360`); n != 1 {
		t.Error("a connection that lasted three minutes after the send counts as unread")
	}
	f.exec(`UPDATE hosts SET compliance_interval_sent_at = NOW() - interval '6 minutes'`)
	s.Connected(f.ctx, "a")
	agents.want("a reconnect long after the send", "a", "")
	agents.reg.Unregister("a")
	f.exec(`UPDATE hosts SET compliance_interval_sent = 60`)
	s.Changed(f.ctx)
	background.run()
	if n := f.count(`SELECT count(*) FROM hosts WHERE compliance_interval_sent = 60`); n != 1 {
		t.Error("an agent that was not connected counts as told")
	}
}

func TestAnAgentIsToldOnlyOnceItRunsWithItsNewConfig(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations}', '{"compliance_mode":"scheduled","compliance_scan_interval_minutes":360}') WHERE is_default`)
	hash, err := bcrypt.GenerateFromPassword([]byte("key"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`UPDATE hosts SET api_key = $1, status = 'active'`, string(hash))
	f.exec(`INSERT INTO host_pending_config (host_id, compliance_enabled, compliance_on_demand_only, created_at, updated_at) VALUES ('a', true, false, NOW(), NOW())`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	agents.connect("a")
	background := &passes{t: t, f: f, reg: agents.reg}
	s := NewScanIntervals(f.d, agents.reg).WithQueue(background)
	agents.before = background.run
	hosts := store.NewHostsStore(f.d)
	hh := NewHostsHandler(hosts, store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, agents.reg, nil, store.NewPendingConfigStore(f.d), f.d, nil).WithScanIntervals(s)
	starts := func() {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/", nil).WithContext(f.ctx)
		req.Header.Set("X-API-ID", "a")
		req.Header.Set("X-API-KEY", "key")
		rec := httptest.NewRecorder()
		(&IntegrationsHandler{hosts: hosts}).WithScanIntervals(s).AgentGetIntegrationStatus(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"compliance_mode":"enabled"`) {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		s.Connected(f.ctx, "a")
	}

	if rec := f.do(hh.ApplyPendingConfig, http.MethodPost, "/", "", "hostId", "a"); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if m := <-agents.got["a"]; !strings.Contains(m, "apply_config") {
		t.Fatalf("got %s", m)
	}
	s.Changed(f.ctx)
	s.Connected(f.ctx, "a")
	agents.want("Apply marked the host Scheduled, but the agent still runs without a scheduler and would drop it", "a", "")
	starts()
	agents.want("the agent started again", "a", intervalMessage("360"))
	f.exec(`UPDATE hosts SET compliance_interval_sent_at = NOW() - interval '1 day'`)
	starts()
	agents.want("a later start, which finds the interval in the agent's config", "a", "")

	f.exec(`UPDATE hosts SET compliance_interval_sent_at = NOW() - interval '1 day'`)
	ih := (&InstallHandler{hosts: hosts, settings: store.NewSettingsStore(f.d), scriptBase: []byte("#!/bin/sh\n")}).WithScanIntervals(s)
	req := httptest.NewRequest(http.MethodGet, "/hosts/install?force=true&os=linux", nil).WithContext(f.ctx)
	req.Header.Set("X-API-ID", "a")
	req.Header.Set("X-API-KEY", "key")
	func() {
		defer func() { _ = recover() }()
		ih.ServeInstall(httptest.NewRecorder(), req)
	}()
	s.Changed(f.ctx)
	agents.want("reinstalling: the old process may still be connected", "a", "")
	starts()
	agents.want("started with the new config", "a", intervalMessage("360"))
}

func TestAddHostAuditsTheOverrideAndThePreviewAgrees(t *testing.T) {
	f := newPoliciesFixture(t)
	f.group("off")
	f.group("sched")
	f.group("plain")
	for i, mode := range []string{"off", "scheduled"} {
		p := f.create(`{"name":"` + mode + `","priority":` + strconv.Itoa(10+i) + `,"settings":{"version":1,"integrations":{"compliance_mode":"` + mode + `"}}}`)
		f.assign(p.ID, "group", []string{"off", "sched"}[i])
	}
	f.defaultCompliance(`{"compliance_mode":"on_demand"}`)
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, nil, nil, nil, f.d, nil).
		WithPolicyGuard(NewPolicyGuard(store.NewPermissionsStore(f.d))).WithAudit(store.NewAuditLogsStore(f.d))
	for groups, want := range map[string]string{"": "on_demand", "plain": "on_demand", "sched": "scheduled", "sched,off": "off", "plain,sched": "scheduled"} {
		rec := f.do(f.h.NewHost, http.MethodGet, "/policies/new-host?group_ids="+groups, "")
		if !strings.Contains(rec.Body.String(), `"compliance_mode":"`+want+`"`) {
			t.Errorf("preview for %q: %s, want %s", groups, rec.Body.String(), want)
		}
		body := map[string]any{"friendly_name": "in " + groups}
		if groups != "" {
			body["hostGroupIds"] = strings.Split(groups, ",")
		}
		raw, _ := json.Marshal(body)
		if rec := f.do(hh.Create, http.MethodPost, "/", string(raw)); rec.Code != http.StatusCreated {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		if got := f.text(hostCompliance, "in "+groups); !strings.HasPrefix(got, want+",") {
			t.Errorf("host in %q has %s, the preview said %s", groups, got, want)
		}
	}
	if n := f.auditCount(auditEventHostOverrideSet); n != 0 {
		t.Errorf("%d overrides audited before one was stored", n)
	}
	if rec := f.do(hh.Create, http.MethodPost, "/", `{"friendly_name":"x","compliance_enabled":false}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if n := f.audited(auditEventHostOverrideSet, "settings_after", `{"version":1,"integrations":{"compliance_mode":"off"}}`); n != 1 {
		t.Errorf("%d audit rows hold the stored override", n)
	}
}

func TestAnAgentThatKeepsReconnectingStillScans(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	agents.connect("a")
	background := &passes{t: t, f: f, reg: agents.reg}
	s := NewScanIntervals(f.d, agents.reg).WithQueue(background)
	reconnects := func(want string) int {
		t.Helper()
		for range 20 {
			f.exec(`UPDATE hosts SET compliance_interval_sent_at = compliance_interval_sent_at - interval '1 minute'`)
			s.Disconnected(f.ctx, "a")
			s.Connected(f.ctx, "a")
			background.run()
		}
		n := 0
		for {
			select {
			case m := <-agents.got["a"]:
				if m != want {
					t.Errorf("got %s, want %s", m, want)
				}
				n++
				continue
			case <-time.After(200 * time.Millisecond):
			}
			return n
		}
	}
	change := func(minutes string) {
		f.exec(`UPDATE policies SET settings = jsonb_set(settings, '{integrations,compliance_scan_interval_minutes}', $1::text::jsonb) WHERE is_default`, minutes)
		s.Changed(f.ctx)
		background.run()
	}
	for _, minutes := range []string{"360", "720", "360"} {
		change(minutes)
		if n := reconnects(intervalMessage(minutes)); n != 2 {
			t.Errorf("%s minutes: told %d times over 20 reconnects a minute apart, want once and once more", minutes, n)
		}
	}
	s.Reinstalled(f.ctx, "a")
	s.Started(f.ctx, "a")
	if n := reconnects(intervalMessage("360")); n != 2 {
		t.Errorf("after a start with a new config: told %d times, want once and once more", n)
	}
}

func TestApplySaysWhenTheIntervalCouldNotBeSent(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("a")
	f.exec(`UPDATE hosts SET compliance_enabled = true, compliance_on_demand_only = false`)
	agents := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
	agents.connect("a")
	_ = agents.server["a"].Close()
	hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, agents.reg, nil, store.NewPendingConfigStore(f.d), f.d, nil).
		WithScanIntervals(NewScanIntervals(f.d, agents.reg)).WithAudit(store.NewAuditLogsStore(f.d))
	rec := f.do(hh.ApplyPendingConfig, http.MethodPost, "/", "", "hostId", "a")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "could not be sent") {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	if n := f.count(`SELECT count(*) FROM audit_logs WHERE event = $1 AND NOT success AND details::jsonb ->> 'compliance_scan_interval' = 'failed'`, auditEventPendingConfigApplied); n != 1 {
		t.Errorf("%d audit rows say that it failed", n)
	}
	if n := f.count(`SELECT count(*) FROM hosts WHERE compliance_interval_sent IS NULL AND compliance_interval_sending_at IS NULL`); n != 1 {
		t.Error("the host counts as told, or as still being told")
	}
	for outcome, says := range map[string]string{
		applyQueued: `"The agent is offline; the configuration will be applied when it next connects. The scan interval could not be sent; try Apply again."`,
		applySent:   `"Configuration applied. The scan interval could not be sent; try Apply again."`,
	} {
		broken := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
		broken.connect("a")
		_ = broken.server["a"].Close()
		works := &agentSockets{t: t, reg: agentregistry.New(), got: map[string]chan string{}}
		if outcome == applySent {
			works.connect("a")
		}
		f.exec(`DELETE FROM host_pending_config`)
		f.exec(`INSERT INTO host_pending_config (host_id, docker_enabled, created_at, updated_at) VALUES ('a', true, NOW(), NOW())`)
		hh := NewHostsHandler(store.NewHostsStore(f.d), store.NewHostGroupsStore(f.d), store.NewSettingsStore(f.d), nil, works.reg, nil, store.NewPendingConfigStore(f.d), f.d, nil).
			WithScanIntervals(NewScanIntervals(f.d, broken.reg))
		rec := f.do(hh.ApplyPendingConfig, http.MethodPost, "/", "", "hostId", "a")
		for _, want := range []string{says, `"delivery":"` + outcome + `"`, `"compliance_scan_interval":"failed"`} {
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%d %s, want %s", rec.Code, rec.Body.String(), want)
			}
		}
	}
}

func TestAFailedAuditWriteOfTheOldSettingsIsLogged(t *testing.T) {
	f := newPoliciesFixture(t)
	sh := NewSettingsHandlerWithConfig(store.NewSettingsStore(f.d), nil, nil, nil, "", &config.Config{}, &config.ResolvedConfig{}).
		WithPolicies(store.NewPoliciesStore(f.d), store.NewPermissionsStore(f.d), store.NewAuditLogsStore(f.d), f.h.flips)
	f.exec(`ALTER TABLE audit_logs RENAME TO gone`)
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	if rec := f.do(sh.Update, http.MethodPatch, "/settings", `{"compliance_scan_interval":720}`); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if s := logs.String(); !strings.Contains(s, "settings: audit write failed") || !strings.Contains(s, "event=policy_updated") {
		t.Errorf("log: %s", s)
	}
}
