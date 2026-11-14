package policy_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

func nthSched(nth policy.Nth, weekday int32, start string, minutes int32) policy.ScheduleSettings {
	r := "monthly_nth_weekday"
	return policy.ScheduleSettings{Trigger: "recurring", Recurrence: &r, Nth: &nth, Weekday: &weekday, WindowStart: &start, WindowMinutes: &minutes}
}

func ptSched(offset int32, start string, minutes int32) policy.ScheduleSettings {
	r := "patch_tuesday"
	return policy.ScheduleSettings{Trigger: "recurring", Recurrence: &r, OffsetDays: &offset, WindowStart: &start, WindowMinutes: &minutes}
}

func localDays(got []time.Time, loc *time.Location) []string {
	out := make([]string, len(got))
	for i, t := range got {
		out[i] = t.In(loc).Format("2006-01-02 15:04")
	}
	return out
}

func TestNthWeekdayWindows(t *testing.T) {
	cases := []struct {
		name    string
		zone    string
		s       policy.ScheduleSettings
		from    time.Time
		to      time.Time
		want    []string
		wantUTC []string
	}{
		{"5th Sunday in a month that has one", "Europe/London", nthSched(5, 0, "03:00", 60),
			time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), []string{"2026-03-29 03:00"}, nil},
		{"5th Sunday never fires in a month without one", "Europe/London", nthSched(5, 0, "03:00", 60),
			time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), nil, nil},
		{"last Sunday in a month without a 5th", "Europe/London", nthSched(policy.NthLast, 0, "03:00", 60),
			time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC), []string{"2026-04-26 03:00"}, nil},
		{"last Sunday in a month with a 5th", "America/New_York", nthSched(policy.NthLast, 0, "03:00", 60),
			time.Date(2027, 10, 1, 4, 0, 0, 0, time.UTC), time.Date(2027, 11, 1, 4, 0, 0, 0, time.UTC), []string{"2027-10-31 03:00"}, nil},
		{"third Sunday, 02:00 to 04:00 London, summer and winter", "Europe/London", nthSched(3, 0, "02:00", 120),
			time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
			[]string{"2026-06-21 02:00", "2026-07-19 02:00", "2026-08-16 02:00", "2026-09-20 02:00", "2026-10-18 02:00", "2026-11-15 02:00", "2026-12-20 02:00"},
			[]string{"2026-06-21 01:00", "2026-07-19 01:00", "2026-08-16 01:00", "2026-09-20 01:00", "2026-10-18 01:00", "2026-11-15 02:00", "2026-12-20 02:00"}},
		{"London spring-forward Sunday moves a missing start forward", "Europe/London", nthSched(policy.NthLast, 0, "01:30", 60),
			time.Date(2026, 3, 28, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 30, 0, 0, 0, 0, time.UTC), []string{"2026-03-29 02:30"}, []string{"2026-03-29 01:30"}},
		{"London autumn Sunday fires once, at the later 01:30", "Europe/London", nthSched(policy.NthLast, 0, "01:30", 30),
			time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC), []string{"2026-10-25 01:30"}, []string{"2026-10-25 01:30"}},
		{"New York spring-forward Sunday", "America/New_York", nthSched(2, 0, "02:30", 60),
			time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC), time.Date(2026, 3, 9, 12, 0, 0, 0, time.UTC), []string{"2026-03-08 03:30"}, []string{"2026-03-08 07:30"}},
		{"New York autumn Sunday fires once, at the later 01:30", "America/New_York", nthSched(1, 0, "01:30", 30),
			time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC), time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC), []string{"2026-11-01 01:30"}, []string{"2026-11-01 06:30"}},
		{"Patch Tuesday through 2027 in New York", "America/New_York", ptSched(0, "22:00", 60),
			time.Date(2027, 1, 1, 5, 0, 0, 0, time.UTC), time.Date(2027, 7, 1, 4, 0, 0, 0, time.UTC),
			[]string{"2027-01-12 22:00", "2027-02-09 22:00", "2027-03-09 22:00", "2027-04-13 22:00", "2027-05-11 22:00", "2027-06-08 22:00"}, nil},
		{"Patch Tuesday +7", "Europe/London", ptSched(7, "02:00", 60),
			time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC),
			[]string{"2026-01-20 02:00", "2026-02-17 02:00", "2026-03-17 02:00"}, nil},
		{"Patch Tuesday +12 (the Sunday after)", "Europe/London", ptSched(12, "02:00", 60),
			time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
			[]string{"2026-10-25 02:00", "2026-11-22 02:00", "2026-12-20 02:00"}, nil},
		{"Patch Tuesday +20 rolls into the next month", "America/New_York", ptSched(20, "02:00", 60),
			time.Date(2027, 9, 1, 4, 0, 0, 0, time.UTC), time.Date(2027, 11, 2, 4, 0, 0, 0, time.UTC),
			[]string{"2027-10-04 02:00", "2027-11-01 02:00"}, nil},
		{"Patch Tuesday +27 crosses the year end", "Europe/London", ptSched(27, "02:00", 60),
			time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC),
			[]string{"2026-12-07 02:00", "2027-01-04 02:00"}, nil},
		{"a late window runs past midnight into the next month", "Europe/London", nthSched(policy.NthLast, 6, "23:30", 90),
			time.Date(2026, 10, 31, 23, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC), []string{"2026-10-31 23:30"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			loc := zone(t, c.zone)
			got := starts(c.s, loc, c.from, c.to)
			if strings.Join(localDays(got, loc), ",") != strings.Join(c.want, ",") {
				t.Fatalf("windows %v, want %v", localDays(got, loc), c.want)
			}
			if c.wantUTC != nil && strings.Join(localDays(got, time.UTC), ",") != strings.Join(c.wantUTC, ",") {
				t.Fatalf("windows in UTC %v, want %v", localDays(got, time.UTC), c.wantUTC)
			}
		})
	}
	lateSat := nthSched(policy.NthLast, 6, "23:30", 90)
	london := zone(t, "Europe/London")
	if at, ok := policy.OpenWindow(lateSat, time.Date(2026, 11, 1, 0, 45, 0, 0, time.UTC), london); !ok || !at.Equal(time.Date(2026, 10, 31, 23, 30, 0, 0, time.UTC)) {
		t.Errorf("a window that started on the last Saturday is still open after midnight: %v %v", at, ok)
	}
	onAvail := nthSched(1, 2, "02:00", 60)
	onAvail.Trigger = "on_available"
	if _, ok := policy.OpenWindow(onAvail, time.Date(2026, 6, 2, 2, 30, 0, 0, time.UTC), time.UTC); ok {
		t.Error("an on-available policy has no windows, whatever its recurrence says")
	}
}

func TestPatchTuesday(t *testing.T) {
	want := map[time.Month]int{1: 13, 2: 10, 3: 10, 4: 14, 5: 12, 6: 9, 7: 14, 8: 11, 9: 8, 10: 13, 11: 10, 12: 8}
	for m, d := range want {
		if got := policy.PatchTuesday(2026, m, time.UTC); got.Day() != d || got.Weekday() != time.Tuesday {
			t.Errorf("2026-%02d: %v, want day %d", m, got, d)
		}
	}
	if got := policy.PatchTuesday(2027, 0, time.UTC); got.Year() != 2026 || got.Month() != 12 || got.Day() != 8 {
		t.Errorf("month 0 is the December before: %v", got)
	}
}

func TestNthWeekdaySettings(t *testing.T) {
	ok := []string{
		`{"schedule":{"trigger":"recurring","recurrence":"monthly_nth_weekday","nth":3,"weekday":0}}`,
		`{"schedule":{"trigger":"recurring","recurrence":"monthly_nth_weekday","nth":"last","weekday":6}}`,
		`{"schedule":{"trigger":"recurring","recurrence":"patch_tuesday"}}`,
		`{"schedule":{"trigger":"recurring","recurrence":"patch_tuesday","offset_days":27}}`,
		`{"schedule":{"nth":2,"weekday":3}}`,
		`{"approval":{"approver_must_differ":true}}`,
	}
	for _, raw := range ok {
		s, err := policy.ParseForWrite([]byte(raw))
		if err != nil {
			t.Errorf("%s: %v", raw, err)
			continue
		}
		b, _ := s.Marshal()
		back, err := policy.ParseForWrite(b)
		if err != nil {
			t.Errorf("round trip of %s: %v", b, err)
			continue
		}
		b2, _ := back.Marshal()
		if string(b) != string(b2) {
			t.Errorf("round trip changed %s to %s", b, b2)
		}
	}
	if s, _ := policy.ParseForWrite([]byte(`{"schedule":{"recurrence":"monthly_nth_weekday","nth":"last","weekday":0}}`)); s.Schedule == nil || s.Schedule.Nth == nil || *s.Schedule.Nth != policy.NthLast {
		t.Error(`"last" must read as NthLast`)
	} else if b, _ := json.Marshal(s.Schedule.Nth); string(b) != `"last"` {
		t.Errorf(`NthLast must write as "last": %s`, b)
	}
	bad := map[string]string{
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":6,"weekday":0}}`:                 "schedule.nth",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":0,"weekday":0}}`:                 "schedule.nth",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":-1,"weekday":0}}`:                "schedule.nth",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":"first","weekday":0}}`:           "",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":1,"weekday":7}}`:                 "schedule.weekday",
		`{"schedule":{"recurrence":"monthly_nth_weekday","weekday":2}}`:                         "schedule.nth",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":2}}`:                             "schedule.weekday",
		`{"schedule":{"recurrence":"monthly_nth_weekday","nth":2,"weekday":2,"offset_days":1}}`: "schedule.offset_days",
		`{"schedule":{"recurrence":"patch_tuesday","offset_days":28}}`:                          "schedule.offset_days",
		`{"schedule":{"recurrence":"patch_tuesday","offset_days":-1}}`:                          "schedule.offset_days",
		`{"schedule":{"recurrence":"patch_tuesday","nth":2,"weekday":2}}`:                       "schedule.nth",
		`{"schedule":{"recurrence":"weekly","weekdays":[1],"offset_days":3}}`:                   "schedule.offset_days",
		`{"approval":{"approver_must_differ":"yes"}}`:                                           "",
		`{"approval":{"someone_else":true}}`:                                                    "",
	}
	for raw, field := range bad {
		doc, err := policy.ParseForWrite([]byte(raw))
		var fields []policy.FieldError
		if err != nil {
			ve, ok := err.(*policy.ValidationError)
			if !ok {
				t.Errorf("%s: %v", raw, err)
				continue
			}
			fields = ve.Fields
		} else {
			fields = policy.CheckSchedule(&doc)
		}
		if len(fields) == 0 {
			t.Errorf("%s: accepted", raw)
			continue
		}
		if field == "" {
			continue
		}
		found := false
		for _, f := range fields {
			found = found || f.Field == field
		}
		if !found {
			t.Errorf("%s: %v, want an error on %s", raw, fields, field)
		}
	}
	if _, err := policy.ParseForWrite([]byte(`{"schedule":{"recurrence":"monthly_nth_weekday","nth":9,"weekday":0}}`)); err == nil || !strings.Contains(err.Error(), "not 9") {
		t.Errorf("the bad nth is echoed: %v", err)
	}
	if _, err := policy.ParseForWrite([]byte(`{"schedule":{"recurrence":"monthly_nth_weekday","nth":-1,"weekday":0}}`)); err == nil || !strings.Contains(err.Error(), "not -1") {
		t.Errorf("a numeric -1 is not last and is echoed: %v", err)
	}
	weekly, _ := policy.ParseForWrite([]byte(`{"schedule":{"recurrence":"weekly","weekdays":[1],"weekday":1}}`))
	if f := policy.CheckSchedule(&weekly); len(f) != 1 || f[0].Field != "schedule.weekday" || !strings.Contains(f[0].Message, "weekdays") {
		t.Errorf("weekday on a weekly schedule points at weekdays: %+v", f)
	}
}

func TestOverrideSchedulesAreCheckedWithWhatTheyInherit(t *testing.T) {
	parse := func(raw string) *policy.Settings {
		t.Helper()
		s, err := policy.ParseForWrite([]byte(raw))
		if err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		return &s
	}
	group := parse(`{"schedule":{"trigger":"recurring","recurrence":"monthly_nth_weekday","nth":2,"weekday":3}}`)
	if f := policy.CheckSchedule(parse(`{"schedule":{"nth":"last"}}`), group); len(f) != 0 {
		t.Errorf("an override changing only nth: %+v", f)
	}
	if f := policy.CheckSchedule(parse(`{"schedule":{"recurrence":"monthly_nth_weekday"}}`), parse(`{"schedule":{"nth":1,"weekday":0}}`)); len(f) != 0 {
		t.Errorf("an override setting the recurrence where the policy supplies nth and weekday: %+v", f)
	}
	if f := policy.CheckSchedule(parse(`{"schedule":{"offset_days":3}}`), group); len(f) != 1 || f[0].Field != "schedule.offset_days" {
		t.Errorf("offset_days without patch_tuesday after combining: %+v", f)
	}
	if f := policy.CheckSchedule(parse(`{"schedule":{"recurrence":"patch_tuesday","offset_days":3}}`), group); len(f) != 0 {
		t.Errorf("an override can switch to patch_tuesday; the policy's nth and weekday are then unused: %+v", f)
	}
}

func TestApproverMustDifferInherits(t *testing.T) {
	yes, no := true, false
	def := &policy.Settings{Version: 1, Approval: &policy.ApprovalDoc{ApproverMustDiffer: &yes}}
	if e := policy.Combine(policy.HostLayers{Default: def}); !e.Approval.ApproverMustDiffer {
		t.Error("the default policy's setting applies")
	}
	group := &policy.Settings{Version: 1, Approval: &policy.ApprovalDoc{ApproverMustDiffer: &no}}
	if e := policy.Combine(policy.HostLayers{Assigned: group, Default: def}); e.Approval.ApproverMustDiffer {
		t.Error("an assigned policy overrides the default")
	}
	if e := policy.Combine(policy.HostLayers{Override: def, Assigned: group}); !e.Approval.ApproverMustDiffer || e.Sources["approval.approver_must_differ"].Kind != policy.SourceHost {
		t.Errorf("a host override wins: %+v", e.Sources["approval.approver_must_differ"])
	}
	if e := policy.Combine(policy.HostLayers{}); e.Approval.ApproverMustDiffer {
		t.Error("off by default")
	}
}

func TestAnOverrideCannotLoosenFourEyes(t *testing.T) {
	yes, no := true, false
	strict := &policy.Settings{Version: 1, Approval: &policy.ApprovalDoc{ApproverMustDiffer: &yes}}
	loose := &policy.Settings{Version: 1, Approval: &policy.ApprovalDoc{ApproverMustDiffer: &no}}
	if e := policy.Combine(policy.HostLayers{Override: loose, Default: strict}); !e.Approval.ApproverMustDiffer || e.Sources["approval.approver_must_differ"].Kind != policy.SourceDefault {
		t.Errorf("an override's false never beats an inherited true: %+v", e.Sources["approval.approver_must_differ"])
	}
	if e := policy.Combine(policy.HostLayers{Override: loose, Assigned: loose, Default: strict}); e.Approval.ApproverMustDiffer {
		t.Error("the assigned policy's own false still applies")
	}
	if e := policy.Combine(policy.HostLayers{Override: loose}); e.Approval.ApproverMustDiffer {
		t.Error("false over nothing stays false")
	}
}
