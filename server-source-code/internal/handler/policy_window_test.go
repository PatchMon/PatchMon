package handler

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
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
