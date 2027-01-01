package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

const defaultPolicyBody = `"name":"Default","description":"Applies to every host that no other policy covers."`

type windowRefusal struct {
	Error  string              `json:"error"`
	Code   string              `json:"code"`
	Fields []policy.FieldError `json:"fields"`
}

func readRefusal(t *testing.T, body []byte) windowRefusal {
	t.Helper()
	var r windowRefusal
	if err := json.Unmarshal(body, &r); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return r
}

func fieldNames(r windowRefusal) []string {
	var out []string
	for _, f := range r.Fields {
		out = append(out, f.Field)
	}
	slices.Sort(out)
	return out
}

func TestARecurringPolicyNeedsAWindowThatCanOpen(t *testing.T) {
	f := newPoliciesFixture(t)
	cases := []struct {
		name, schedule string
		fields         []string
		part           string
	}{
		{"no recurrence or start", `{"trigger":"recurring","scope":"security"}`, []string{"settings.schedule.recurrence", "settings.schedule.window_start"}, "how often it repeats and a start time"},
		{"weekly with no days", `{"trigger":"recurring","recurrence":"weekly","window_start":"02:00"}`, []string{"settings.schedule.weekdays"}, "at least one day"},
		{"weekly with an empty day list", `{"trigger":"recurring","recurrence":"weekly","weekdays":[],"window_start":"02:00"}`, []string{"settings.schedule.weekdays"}, "at least one day"},
		{"monthly with no day", `{"trigger":"recurring","recurrence":"monthly","window_start":"02:00"}`, []string{"settings.schedule.monthday"}, "a day of the month"},
		{"daily with no start", `{"trigger":"recurring","recurrence":"daily"}`, []string{"settings.schedule.window_start"}, "a start time"},
	}
	before := f.count(`SELECT count(*) FROM policies`)
	for _, c := range cases {
		rec := f.do(f.h.Create, http.MethodPost, "/policies", `{"name":"W","settings":{"version":1,"schedule":`+c.schedule+`}}`)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		r := readRefusal(t, rec.Body.Bytes())
		if r.Code != codeWindowIncomplete || !strings.Contains(r.Error, c.part) || !slices.Equal(fieldNames(r), c.fields) {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	if n := f.count(`SELECT count(*) FROM policies`); n != before {
		t.Errorf("refused creates stored policies: %d, was %d", n, before)
	}
	for _, sc := range []string{
		`{"trigger":"recurring","recurrence":"weekly","weekdays":[0],"window_start":"02:00"}`,
		`{"trigger":"recurring","recurrence":"monthly","monthday":1,"window_start":"02:00"}`,
		`{"trigger":"recurring","recurrence":"patch_tuesday","window_start":"22:00"}`,
		`{"trigger":"manual","recurrence":"daily"}`,
	} {
		f.create(`{"name":"ok","settings":{"version":1,"schedule":` + sc + `}}`)
	}
}

func TestARecurringPolicyMayInheritItsWindowFromTheDefault(t *testing.T) {
	f := newPoliciesFixture(t)
	if rec := f.do(f.h.Create, http.MethodPost, "/", `{"name":"P","settings":{"version":1,"schedule":{"trigger":"recurring"}}}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("no window anywhere: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"recurrence":"weekly","weekdays":[6],"window_start":"03:00"}}}`, "policyId", "policy-default"); rec.Code != http.StatusOK {
		t.Fatalf("default window: %d %s", rec.Code, rec.Body.String())
	}
	p := f.create(`{"name":"P","settings":{"version":1,"schedule":{"trigger":"recurring"}}}`)

	rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"recurrence":"weekly","window_start":"03:00"}}}`, "policyId", "policy-default")
	r := readRefusal(t, rec.Body.Bytes())
	if rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.Contains(r.Error, `"P"`) || !slices.Equal(fieldNames(r), []string{"settings.schedule.weekdays"}) {
		t.Errorf("default change that breaks P's window: %d %+v", rec.Code, r)
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"P","settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"01:00"}}}`, "policyId", p.ID); rec.Code != http.StatusOK {
		t.Fatalf("P sets its own window: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1}}`, "policyId", "policy-default"); rec.Code != http.StatusOK {
		t.Errorf("default change once P no longer inherits: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAStoredIncompleteWindowStillLoadsAndMustBeFixedToSave(t *testing.T) {
	f := newPoliciesFixture(t)
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('broken', 'Broken', 10, '{"version":1,"schedule":{"scope":"security","trigger":"recurring"}}')`)
	f.exec(`INSERT INTO policies (id, name, priority, settings) VALUES ('fine', 'Fine', 20, '{"version":1}')`)

	if rec := f.do(f.h.Get, http.MethodGet, "/", "", "policyId", "broken"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"trigger":"recurring"`) {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.List, http.MethodGet, "/", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Broken") {
		t.Fatalf("list: %d", rec.Code)
	}
	rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Broken renamed","settings":{"version":1,"schedule":{"scope":"security","trigger":"recurring"}}}`, "policyId", "broken")
	if rec.Code != http.StatusBadRequest || readRefusal(t, rec.Body.Bytes()).Code != codeWindowIncomplete {
		t.Errorf("saving without fixing the window: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"reboot":{"reboot_policy":"if_required"}}}`, "policyId", "policy-default"); rec.Code != http.StatusOK {
		t.Errorf("a default change must not be blocked by a policy that was already incomplete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Broken renamed","settings":{"version":1,"schedule":{"scope":"security","trigger":"recurring","recurrence":"daily","window_start":"02:00"}}}`, "policyId", "broken"); rec.Code != http.StatusOK {
		t.Errorf("saving with the window fixed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Fine","settings":{"version":1,"schedule":{"trigger":"manual"}}}`, "policyId", "fine"); rec.Code != http.StatusOK {
		t.Errorf("unrelated policy: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAHostOverrideCannotLeaveARecurringWindowThatNeverOpens(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	params := []string{"hostId", "h1"}
	rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"trigger":"recurring"}}}`, params...)
	if r := readRefusal(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.Contains(r.Error, "on this host or on its policy") {
		t.Errorf("override with no window: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"trigger":"recurring","recurrence":"daily","window_start":"04:00"}}}`, params...); rec.Code != http.StatusOK {
		t.Errorf("override with a window: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"trigger":"recurring"}}' WHERE is_default`)
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"reboot":{"reboot_policy":"always"}}}`, params...); rec.Code != http.StatusOK {
		t.Errorf("an override that leaves the schedule alone: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAPolicyChangeCannotBreakAWindowAHostOverrideInherits(t *testing.T) {
	const window = `"recurrence":"weekly","weekdays":[6],"window_start":"03:00"`
	cases := []struct {
		name             string
		defaultSchedule  string
		assignedSchedule string
		override         string
		editAssigned     bool
		edit             string
		refused          bool
		fields           []string
	}{
		{name: "the window comes from the Default policy", defaultSchedule: `{` + window + `}`,
			override: `{"trigger":"recurring"}`, edit: `{"recurrence":"weekly","window_start":"03:00"}`,
			refused: true, fields: []string{"settings.schedule.weekdays"}},
		{name: "the window comes from the assigned policy", assignedSchedule: `{` + window + `}`,
			override: `{"trigger":"recurring"}`, editAssigned: true, edit: `{"recurrence":"weekly","weekdays":[6]}`,
			refused: true, fields: []string{"settings.schedule.window_start"}},
		{name: "the start time comes from the Default and the recurrence from the assigned policy",
			defaultSchedule: `{"window_start":"03:00"}`, assignedSchedule: `{"recurrence":"daily"}`,
			override: `{"trigger":"recurring"}`, edit: `{"scope":"security"}`,
			refused: true, fields: []string{"settings.schedule.window_start"}},
		{name: "the override has its own window", defaultSchedule: `{` + window + `}`,
			override: `{"trigger":"recurring","recurrence":"daily","window_start":"04:00"}`, edit: `{"scope":"security"}`},
		{name: "the override is not recurring", defaultSchedule: `{` + window + `}`,
			override: `{"trigger":"manual"}`, edit: `{"scope":"security"}`},
		{name: "the assigned policy still completes the window", defaultSchedule: `{` + window + `}`,
			assignedSchedule: `{` + window + `}`, override: `{"trigger":"recurring"}`, edit: `{"scope":"security"}`},
		{name: "the assigned policy changes but the Default still completes the window", defaultSchedule: `{` + window + `}`,
			assignedSchedule: `{"window_start":"05:00"}`, override: `{"trigger":"recurring"}`, editAssigned: true, edit: `{"scope":"security"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newPoliciesFixture(t)
			f.host("h1")
			if c.defaultSchedule != "" {
				f.update("policy-default", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":`+c.defaultSchedule+`}}`)
			}
			target, body := "policy-default", `{`+defaultPolicyBody
			if c.assignedSchedule != "" {
				p := f.create(`{"name":"Assigned","settings":{"version":1,"schedule":` + c.assignedSchedule + `}}`)
				if rec := f.assign(p.ID, "host", "h1"); rec.Code != http.StatusCreated {
					t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
				}
				if c.editAssigned {
					target, body = p.ID, `{"name":"Assigned"`
				}
			}
			if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":`+c.override+`}}`, "hostId", "h1"); rec.Code != http.StatusOK {
				t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
			}
			stored := f.text(`SELECT settings::TEXT FROM policies WHERE id = $1`, target)

			rec := f.do(f.h.Update, http.MethodPut, "/", body+`,"settings":{"version":1,"schedule":`+c.edit+`}}`, "policyId", target)
			if !c.refused {
				if rec.Code != http.StatusOK {
					t.Errorf("%d %s", rec.Code, rec.Body.String())
				}
				return
			}
			r := readRefusal(t, rec.Body.Bytes())
			if rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.Contains(r.Error, `Host "h1-name"`) || !slices.Equal(fieldNames(r), c.fields) {
				t.Errorf("%d %+v", rec.Code, r)
			}
			if now := f.text(`SELECT settings::TEXT FROM policies WHERE id = $1`, target); now != stored {
				t.Errorf("the refused change was stored: %s, was %s", now, stored)
			}
		})
	}
}

func TestAPolicyChangeIsNotBlockedByAnOverrideWindowThatWasAlreadyIncomplete(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.exec(`INSERT INTO host_policy_overrides (host_id, settings) VALUES ('h1', '{"version":1,"schedule":{"trigger":"recurring"}}')`)
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"scope":"security"}}}`, "policyId", "policy-default"); rec.Code != http.StatusOK {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestSeveralHostsThatWouldLoseTheirWindowAreNamedTogether(t *testing.T) {
	f := newPoliciesFixture(t)
	f.update("policy-default", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"recurrence":"daily","window_start":"03:00"}}}`)
	for _, h := range []string{"h1", "h2", "h3", "h4", "h5"} {
		f.host(h)
		if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"trigger":"recurring"}}}`, "hostId", h); rec.Code != http.StatusOK {
			t.Fatalf("override %s: %d %s", h, rec.Code, rec.Body.String())
		}
	}
	rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"recurrence":"daily"}}}`, "policyId", "policy-default")
	r := readRefusal(t, rec.Body.Bytes())
	if rec.Code != http.StatusBadRequest || !strings.HasPrefix(r.Error, `Hosts "h1-name", "h2-name", "h3-name" and 2 more use the recurring window set here`) {
		t.Errorf("%d %+v", rec.Code, r)
	}
}

func TestADefaultChangeAndAPolicySavedAtOnceNeverLeaveAWindowThatCannotOpen(t *testing.T) {
	f := newPoliciesFixture(t)
	const withWindow = `{` + defaultPolicyBody + `,"settings":{"version":1,"schedule":{"recurrence":"daily","window_start":"03:00"}}}`
	const withoutWindow = `{` + defaultPolicyBody + `,"settings":{"version":1,"schedule":{"recurrence":"daily"}}}`
	for i := 0; i < 25; i++ {
		f.exec(`DELETE FROM policies WHERE NOT is_default`)
		f.update("policy-default", withWindow)
		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make([]int, 2)
		for n, call := range []func() int{
			func() int {
				return f.do(f.h.Update, http.MethodPut, "/", withoutWindow, "policyId", "policy-default").Code
			},
			func() int {
				return f.do(f.h.Create, http.MethodPost, "/", `{"name":"P","settings":{"version":1,"schedule":{"trigger":"recurring"}}}`).Code
			},
		} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				codes[n] = call()
			}()
		}
		close(start)
		wg.Wait()
		if codes[0] == http.StatusOK && codes[1] == http.StatusCreated {
			t.Fatalf("round %d: both changes were stored, leaving P with a window that can never open", i)
		}
		if codes[0] != http.StatusOK && codes[1] != http.StatusCreated {
			t.Fatalf("round %d: both changes were refused: %v", i, codes)
		}
	}
}

const recurringOverride = `{"settings":{"version":1,"schedule":{"trigger":"recurring"}}}`

func TestHostsThatWouldLoseTheirWindowAreNamedOnlyToThoseWhoMaySeeThem(t *testing.T) {
	const withWindow = `{` + defaultPolicyBody + `,"settings":{"version":1,"schedule":{"recurrence":"daily","window_start":"03:00"}}}`
	const withoutWindow = `{` + defaultPolicyBody + `,"settings":{"version":1,"schedule":{"recurrence":"daily"}}}`
	cases := []struct {
		name, role string
		hosts      []string
		prefix     string
		field      string
	}{
		{"one host, may view hosts", "superadmin", []string{"h1"}, `Host "h1-name" uses the recurring window set here`, `is used by the recurring window of host "h1-name"`},
		{"one host, may not view hosts", "policies_only", []string{"h1"}, `1 host uses the recurring window set here`, `is used by the recurring window of a host override`},
		{"two hosts, may view hosts", "superadmin", []string{"h1", "h2"}, `Hosts "h1-name" and "h2-name" use the recurring window set here`, `is used by the recurring window of host "h1-name"`},
		{"two hosts, may not view hosts", "policies_only", []string{"h1", "h2"}, `2 hosts use the recurring window set here`, `is used by the recurring window of a host override`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newPoliciesFixture(t)
			if err := store.NewPermissionsStore(f.d).UpsertRole(context.Background(), &models.RolePermission{ID: "r-blind", Role: "policies_only", CanManagePolicies: true, CanManagePatching: true, CanRebootHosts: true}); err != nil {
				t.Fatal(err)
			}
			f.update("policy-default", withWindow)
			for _, h := range c.hosts {
				f.host(h)
				if rec := f.do(f.h.PutOverride, http.MethodPut, "/", recurringOverride, "hostId", h); rec.Code != http.StatusOK {
					t.Fatalf("override %s: %d %s", h, rec.Code, rec.Body.String())
				}
			}
			f.ctx = context.WithValue(f.ctx, middleware.UserRoleKey, c.role)
			rec := f.do(f.h.Update, http.MethodPut, "/", withoutWindow, "policyId", "policy-default")
			r := readRefusal(t, rec.Body.Bytes())
			if rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.HasPrefix(r.Error, c.prefix) ||
				!slices.Equal(fieldNames(r), []string{"settings.schedule.window_start"}) || r.Fields[0].Message != c.field {
				t.Errorf("%d %+v", rec.Code, r)
			}
			if c.role != "superadmin" && strings.Contains(rec.Body.String(), "-name") {
				t.Errorf("a role without can_view_hosts was shown a host name: %s", rec.Body.String())
			}
		})
	}
}

func TestAPriorityChangeCannotMoveAHostOverrideOntoAPolicyWithoutItsWindow(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	a := f.create(`{"name":"A","priority":10,"settings":{"version":1,"schedule":{"recurrence":"daily","window_start":"03:00"}}}`)
	b := f.create(`{"name":"B","priority":20,"settings":{"version":1,"schedule":{"recurrence":"weekly"}}}`)
	for _, id := range []string{a.ID, b.ID} {
		if rec := f.assign(id, "host", "h1"); rec.Code != http.StatusCreated {
			t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", recurringOverride, "hostId", "h1"); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"B","priority":5,"settings":{"version":1,"schedule":{"recurrence":"weekly"}}}`, "policyId", b.ID)
	r := readRefusal(t, rec.Body.Bytes())
	if rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.Contains(r.Error, `Host "h1-name"`) || !slices.Equal(fieldNames(r), []string{"settings.schedule.weekdays", "settings.schedule.window_start"}) {
		t.Errorf("%d %+v", rec.Code, r)
	}
	if n := f.count(`SELECT priority FROM policies WHERE id = $1`, b.ID); n != 20 {
		t.Errorf("the refused priority was stored: %d", n)
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"B","priority":15,"settings":{"version":1,"schedule":{"recurrence":"weekly"}}}`, "policyId", b.ID); rec.Code != http.StatusOK {
		t.Errorf("a priority change that leaves A the winner: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAPolicyAssignedThroughAGroupCannotBreakAHostOverridesWindow(t *testing.T) {
	f := newPoliciesFixture(t)
	f.host("h1")
	f.host("h2")
	f.group("g", "h1")
	p := f.create(`{"name":"Grouped","settings":{"version":1,"schedule":{"recurrence":"daily","window_start":"03:00"}}}`)
	if rec := f.assign(p.ID, "group", "g"); rec.Code != http.StatusCreated {
		t.Fatalf("assign: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", recurringOverride, "hostId", "h1"); rec.Code != http.StatusOK {
		t.Fatalf("override: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", recurringOverride, "hostId", "h2"); rec.Code != http.StatusBadRequest {
		t.Fatalf("a host outside the group has no window to inherit: %d %s", rec.Code, rec.Body.String())
	}
	rec := f.do(f.h.Update, http.MethodPut, "/", `{"name":"Grouped","settings":{"version":1,"schedule":{"recurrence":"daily"}}}`, "policyId", p.ID)
	r := readRefusal(t, rec.Body.Bytes())
	if rec.Code != http.StatusBadRequest || r.Code != codeWindowIncomplete || !strings.HasPrefix(r.Error, `Host "h1-name" uses`) || !slices.Equal(fieldNames(r), []string{"settings.schedule.window_start"}) {
		t.Errorf("%d %+v", rec.Code, r)
	}
}

func TestAManualStartNeedsItsDelayOrTime(t *testing.T) {
	f := newPoliciesFixture(t)
	create := func(schedule string) *httptest.ResponseRecorder {
		return f.do(f.h.Create, http.MethodPost, "/policies", `{"name":"M","settings":{"version":1,"schedule":`+schedule+`}}`)
	}
	for schedule, field := range map[string]string{
		`{"patch_delay_type":"delayed"}`:    "settings.schedule.delay_minutes",
		`{"patch_delay_type":"fixed_time"}`: "settings.schedule.fixed_time_utc",
	} {
		rec := create(schedule)
		if r := readRefusal(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || !slices.Equal(fieldNames(r), []string{field}) {
			t.Errorf("%s: %d %s", schedule, rec.Code, rec.Body.String())
		}
	}
	if rec := create(`{"patch_delay_type":"delayed","delay_minutes":30}`); rec.Code != http.StatusCreated {
		t.Errorf("a delay with its number: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Update, http.MethodPut, "/", `{`+defaultPolicyBody+`,"settings":{"version":1,"schedule":{"patch_delay_type":"delayed"}}}`, "policyId", "policy-default"); rec.Code != http.StatusBadRequest {
		t.Errorf("the Default policy: %d %s", rec.Code, rec.Body.String())
	}
	host := uuid.NewString()
	f.exec(`INSERT INTO hosts (id, friendly_name, os_type, os_version, api_id, api_key, updated_at) VALUES ($1, 'm', 'linux', '1', $1, $1, NOW())`, host)
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"patch_delay_type":"delayed"}}}`, "hostId", host); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "settings.schedule.delay_minutes") {
		t.Errorf("override: %d %s", rec.Code, rec.Body.String())
	}
	f.exec(`UPDATE policies SET settings = '{"version":1,"schedule":{"patch_delay_type":"delayed"}}' WHERE is_default`)
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"integrations":{"docker_enabled":true}}}`, "hostId", host); rec.Code != http.StatusOK {
		t.Errorf("an override of Docker only, over a policy without its number: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.PutOverride, http.MethodPut, "/", `{"settings":{"version":1,"schedule":{"delay_minutes":5}}}`, "hostId", host); rec.Code != http.StatusOK {
		t.Errorf("an override with the number its policy lacks: %d %s", rec.Code, rec.Body.String())
	}
	if rec := f.do(f.h.Create, http.MethodPost, "/policies", `{"name":"N","settings":{"version":1,"integrations":{"docker_enabled":true}}}`); rec.Code != http.StatusCreated {
		t.Errorf("a policy that leaves the timing alone: %d %s", rec.Code, rec.Body.String())
	}
}
