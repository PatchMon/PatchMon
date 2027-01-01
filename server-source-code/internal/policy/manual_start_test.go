package policy

import (
	"testing"
	"time"
)

func TestManualStart(t *testing.T) {
	ptr := func(s string) *string { return &s }
	mins := func(n int32) *int32 { return &n }
	utc := func(s string) time.Time {
		at, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return at
	}
	fixed := func(at string, tz *string) ScheduleSettings {
		return ScheduleSettings{PatchDelayType: "fixed_time", ManualFixedTime: &at, Timezone: tz}
	}
	const now = "2026-07-01T12:00:00Z"
	cases := []struct {
		name      string
		s         ScheduleSettings
		now, org  string
		want      string
		zone      string
		wantError bool
	}{
		{"nothing set", ScheduleSettings{}, now, "Europe/London", now, "", false},
		{"immediate ignores the other fields", ScheduleSettings{PatchDelayType: "immediate", ManualDelayMinutes: mins(60), ManualFixedTime: ptr("02:00")}, now, "", now, "", false},
		{"delayed", ScheduleSettings{PatchDelayType: "delayed", ManualDelayMinutes: mins(90)}, now, "", "2026-07-01T13:30:00Z", "", false},
		{"delayed over a clock change is real time", ScheduleSettings{PatchDelayType: "delayed", ManualDelayMinutes: mins(120)}, "2026-03-29T00:30:00Z", "Europe/London", "2026-03-29T02:30:00Z", "", false},
		{"delayed without minutes", ScheduleSettings{PatchDelayType: "delayed"}, now, "", now, "", true},
		{"a delay of nothing", ScheduleSettings{PatchDelayType: "delayed", ManualDelayMinutes: mins(0)}, now, "", now, "", false},
		{"fixed time without a time", ScheduleSettings{PatchDelayType: "fixed_time"}, now, "", now, "UTC", true},
		{"fixed time in the organisation's zone", fixed("02:00", nil), now, "Europe/London", "2026-07-02T01:00:00Z", "Europe/London", false},
		{"the policy's zone wins", fixed("02:00", ptr("Asia/Tokyo")), now, "Europe/London", "2026-07-01T17:00:00Z", "Asia/Tokyo", false},
		{"unknown policy zone falls back", fixed("02:00", ptr("Mars/Base")), now, "Europe/London", "2026-07-02T01:00:00Z", "Europe/London", false},
		{"no zone at all is UTC", fixed("14:00:30", nil), now, "", "2026-07-01T14:00:30Z", "UTC", false},
		{"exactly now is tomorrow", fixed("12:00", nil), now, "UTC", "2026-07-02T12:00:00Z", "UTC", false},
		{"across the spring change", fixed("09:00", nil), "2026-03-28T10:00:00Z", "Europe/London", "2026-03-29T08:00:00Z", "Europe/London", false},
		{"across the autumn change", fixed("09:00", nil), "2026-10-24T10:00:00Z", "Europe/London", "2026-10-25T09:00:00Z", "Europe/London", false},
		{"unreadable time", fixed("7pm", nil), now, "UTC", now, "UTC", true},
		{"a recurring window does not hold it", ScheduleSettings{Trigger: "recurring", Recurrence: ptr("daily"), WindowStart: ptr("02:00"), PatchDelayType: "immediate"}, now, "", now, "", false},
		{"an on-available delay does not hold it", ScheduleSettings{Trigger: "on_available_delay", ManualDelayMinutes: mins(60), PatchDelayType: "immediate"}, now, "", now, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			at, zone, err := ManualStart(tc.s, utc(tc.now), tc.org)
			if !at.Equal(utc(tc.want)) || zone != tc.zone || (err != nil) != tc.wantError {
				t.Errorf("starts at %s in %q (%v), want %s in %q", at.Format(time.RFC3339), zone, err, tc.want, tc.zone)
			}
		})
	}
}

func TestCheckManualStart(t *testing.T) {
	doc := func(schedule string) *Settings {
		s, err := ParseForWrite([]byte(`{"schedule":` + schedule + `}`))
		if err != nil {
			t.Fatal(err)
		}
		return &s
	}
	cases := []struct {
		name   string
		layers []*Settings
		field  string
	}{
		{"nothing set", []*Settings{doc(`{}`), nil}, ""},
		{"delay with its number", []*Settings{doc(`{"patch_delay_type":"delayed","delay_minutes":0}`)}, ""},
		{"delay without a number", []*Settings{doc(`{"patch_delay_type":"delayed"}`), doc(`{}`)}, "schedule.delay_minutes"},
		{"a number from the layer below does not count", []*Settings{doc(`{"patch_delay_type":"delayed"}`), doc(`{"patch_delay_type":"delayed","delay_minutes":30}`)}, "schedule.delay_minutes"},
		{"a number from the layer above does not count", []*Settings{doc(`{"delay_minutes":30}`), doc(`{"patch_delay_type":"delayed"}`)}, "schedule.delay_minutes"},
		{"type from the layer below", []*Settings{doc(`{}`), doc(`{"patch_delay_type":"delayed"}`)}, "schedule.delay_minutes"},
		{"own type over a broken layer", []*Settings{doc(`{"patch_delay_type":"immediate"}`), doc(`{"patch_delay_type":"delayed"}`)}, ""},
		{"fixed time without a time", []*Settings{doc(`{"patch_delay_type":"fixed_time"}`)}, "schedule.fixed_time_utc"},
		{"fixed time", []*Settings{doc(`{"patch_delay_type":"fixed_time","fixed_time_utc":"02:00"}`)}, ""},
	}
	for _, tc := range cases {
		got := ""
		if errs := CheckManualStart(tc.layers...); len(errs) > 0 {
			got = errs[0].Field
		}
		if got != tc.field {
			t.Errorf("%s: refused %q, want %q", tc.name, got, tc.field)
		}
	}
}
