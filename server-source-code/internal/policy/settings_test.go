package policy_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

func fieldsOf(t *testing.T, err error) map[string]bool {
	t.Helper()
	var v *policy.ValidationError
	if !errors.As(err, &v) {
		t.Fatalf("not a validation error: %v", err)
	}
	out := map[string]bool{}
	for _, f := range v.Fields {
		out[f.Field] = true
	}
	return out
}

func TestParseForWriteAcceptsAFullDocument(t *testing.T) {
	doc := `{"version":1,
	  "schedule":{"trigger":"recurring","delay_minutes":30,"recurrence":"weekly","weekdays":[1,3],"monthday":15,
	              "window_start":"02:00","window_minutes":120,"timezone":"Europe/London","scope":"security",
	              "approval":"approve_first","patch_delay_type":"fixed_time","fixed_time_utc":"03:30"},
	  "reboot":{"reboot_policy":"if_required","wait_minutes":10},
	  "run_options":{"autoremove":true,"purge":false,"clean_cache":true,"apt_lock_wait_seconds":120},
	  "integrations":{"docker_enabled":true,"compliance_mode":"scheduled","openscap_enabled":true,"docker_bench_enabled":false,"vuln_scanning_enabled":true}}`
	s, err := policy.ParseForWrite([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal([]byte(doc), &a)
	_ = json.Unmarshal(raw, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("round trip changed the document:\n%s\n%s", doc, raw)
	}
}

func TestParseForWriteRejects(t *testing.T) {
	cases := []struct {
		name, doc, field string
	}{
		{"unknown top-level key", `{"version":1,"agent":{}}`, ""},
		{"unknown nested key", `{"version":1,"schedule":{"trigger":"manual","cron":"* * * * *"}}`, ""},
		{"bool as string", `{"version":1,"integrations":{"docker_enabled":"yes"}}`, ""},
		{"number as string", `{"version":1,"schedule":{"delay_minutes":"30"}}`, ""},
		{"section not an object", `{"version":1,"reboot":"never"}`, ""},
		{"not an object", `[]`, ""},
		{"null document", `null`, ""},
		{"trailing data", `{"version":1} {}`, ""},
		{"future version", `{"version":2}`, "version"},
		{"bad trigger", `{"version":1,"schedule":{"trigger":"hourly"}}`, "schedule.trigger"},
		{"negative delay", `{"version":1,"schedule":{"delay_minutes":-1}}`, "schedule.delay_minutes"},
		{"delay too long", `{"version":1,"schedule":{"delay_minutes":525601}}`, "schedule.delay_minutes"},
		{"weekday out of range", `{"version":1,"schedule":{"weekdays":[7]}}`, "schedule.weekdays"},
		{"repeated weekday", `{"version":1,"schedule":{"weekdays":[1,1]}}`, "schedule.weekdays"},
		{"monthday zero", `{"version":1,"schedule":{"monthday":0}}`, "schedule.monthday"},
		{"window start", `{"version":1,"schedule":{"window_start":"25:00"}}`, "schedule.window_start"},
		{"window zero", `{"version":1,"schedule":{"window_minutes":0}}`, "schedule.window_minutes"},
		{"timezone", `{"version":1,"schedule":{"timezone":"Mars/Olympus"}}`, "schedule.timezone"},
		{"timezone Local", `{"version":1,"schedule":{"timezone":"Local"}}`, "schedule.timezone"},
		{"long window start", `{"version":1,"schedule":{"window_start":"` + strings.Repeat("0", 250000) + `8:00"}}`, "schedule.window_start"},
		{"long fixed time", `{"version":1,"schedule":{"fixed_time_utc":"008:00:00"}}`, "schedule.fixed_time_utc"},
		{"long timezone", `{"version":1,"schedule":{"timezone":"Europe/` + strings.Repeat("./", 60) + `London"}}`, "schedule.timezone"},
		{"scope", `{"version":1,"schedule":{"scope":"kernel"}}`, "schedule.scope"},
		{"approval", `{"version":1,"schedule":{"approval":"never"}}`, "schedule.approval"},
		{"delay type", `{"version":1,"schedule":{"patch_delay_type":"later"}}`, "schedule.patch_delay_type"},
		{"fixed time", `{"version":1,"schedule":{"fixed_time_utc":"3pm"}}`, "schedule.fixed_time_utc"},
		{"reboot policy", `{"version":1,"reboot":{"reboot_policy":"sometimes"}}`, "reboot.reboot_policy"},
		{"reboot wait", `{"version":1,"reboot":{"wait_minutes":1441}}`, "reboot.wait_minutes"},
		{"apt lock wait", `{"version":1,"run_options":{"apt_lock_wait_seconds":3601}}`, "run_options.apt_lock_wait_seconds"},
		{"compliance mode", `{"version":1,"integrations":{"compliance_mode":"always"}}`, "integrations.compliance_mode"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := policy.ParseForWrite([]byte(tc.doc))
			if err == nil {
				t.Fatalf("accepted %s", tc.doc)
			}
			if got := fieldsOf(t, err); !got[tc.field] {
				t.Errorf("error %v does not name field %q", err, tc.field)
			}
		})
	}
}

func TestTimesAreStoredWithoutSpaces(t *testing.T) {
	wide := strings.Repeat(" ", 250000)
	s, err := policy.ParseForWrite([]byte(`{"version":1,"schedule":{"window_start":"` + wide + `08:00\t","fixed_time_utc":"\n 23:59:59` + wide + `","timezone":"America/Argentina/ComodRivadavia"}}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Marshal()
	if err != nil || string(b) != `{"version":1,"schedule":{"window_start":"08:00","timezone":"America/Argentina/ComodRivadavia","fixed_time_utc":"23:59:59"}}` {
		t.Errorf("stored %d bytes: %.200s %v", len(b), b, err)
	}
	for _, v := range []string{wide + "08:00", "08:00" + wide} {
		got := (policy.Settings{Schedule: &policy.ScheduleDoc{WindowStart: &v, FixedTimeUTC: &v}}).Validate()
		if len(got) != 2 {
			t.Errorf("Validate alone: %d fields refused", len(got))
		}
	}
}

func TestValidateReportsEveryBadField(t *testing.T) {
	_, err := policy.ParseForWrite([]byte(`{"version":1,"schedule":{"trigger":"x","scope":"y"},"reboot":{"reboot_policy":"z"}}`))
	got := fieldsOf(t, err)
	for _, f := range []string{"schedule.trigger", "schedule.scope", "reboot.reboot_policy"} {
		if !got[f] {
			t.Errorf("missing %s in %v", f, err)
		}
	}
}

func TestParseToleratesAFutureVersion(t *testing.T) {
	s, err := policy.Parse([]byte(`{"version":7,"schedule":{"trigger":"recurring","jitter_minutes":5},"agent":{"update_interval":60}}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Version != 7 || s.Schedule == nil || s.Schedule.Trigger == nil || *s.Schedule.Trigger != "recurring" {
		t.Errorf("parsed %+v", s)
	}
	if empty, err := policy.Parse(nil); err != nil || empty.Version != policy.SettingsVersion {
		t.Errorf("empty document = %+v, %v", empty, err)
	}
	if old, err := policy.Parse([]byte(`{"integrations":{"docker_enabled":true}}`)); err != nil || old.Version != 1 {
		t.Errorf("a document without a version is version 1: %+v, %v", old, err)
	}
	if _, err := policy.Parse([]byte(`{"integrations":{"docker_enabled":"yes"}}`)); err == nil || !strings.Contains(err.Error(), "policy settings") {
		t.Errorf("a stored document with a wrong type must fail to read: %v", err)
	}
}

func TestActionsInSettings(t *testing.T) {
	s, err := policy.ParseForWrite([]byte(`{"version":1,"actions":[{"phase":"pre","kind":"guest_snapshot"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := s.Marshal()
	if string(raw) != `{"version":1,"actions":[{"phase":"pre","kind":"guest_snapshot","on_failure":"block","keep_days":3}]}` {
		t.Errorf("stored %s", raw)
	}
	none, err := policy.ParseForWrite([]byte(`{"version":1,"actions":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := none.Marshal(); string(raw) != `{"version":1,"actions":[]}` {
		t.Errorf("none is stored as %s", raw)
	}
	unset, _ := policy.ParseForWrite([]byte(`{"version":1}`))
	for name, tc := range map[string]struct {
		override *policy.Settings
		want     int
		source   string
	}{"inherits": {&unset, 1, policy.SourceGroup}, "none": {&none, 0, policy.SourceHost}} {
		e := policy.Combine(policy.HostLayers{Override: tc.override, Assigned: &s, AssignedSrc: policy.Source{Kind: policy.SourceGroup, PolicyID: "p"}})
		if len(e.Actions) != tc.want || e.Sources["actions"].Kind != tc.source {
			t.Errorf("%s: %v from %v", name, e.Actions, e.Sources["actions"])
		}
	}
	for _, bad := range []string{
		`[{"phase":"post","kind":"guest_snapshot"}]`, `[{"phase":"pre","kind":"script"}]`, `[{"phase":"pre","kind":"guest_snapshot","keep_days":15}]`,
		`[{"phase":"pre","kind":"guest_snapshot","keep_days":-1}]`, `[{"phase":"pre","kind":"guest_snapshot","on_failure":"ignore"}]`,
		`[{"phase":"pre","kind":"guest_snapshot"},{"phase":"pre","kind":"guest_snapshot"}]`, `[{"phase":"pre","kind":"guest_snapshot","force":true}]`,
	} {
		if _, err := policy.ParseForWrite([]byte(`{"version":1,"actions":` + bad + `}`)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
