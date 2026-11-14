package policy_test

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

func TestNextWindowMatchesOpenWindow(t *testing.T) {
	london := zone(t, "Europe/London")
	cases := []policy.ScheduleSettings{
		sched("daily", "02:00", 60, nil, 0),
		sched("weekly", "23:30", 120, []int32{0, 3}, 0),
		sched("monthly", "01:30", 90, nil, 31),
	}
	tuesday := "patch_tuesday"
	offset := int32(2)
	pt := policy.ScheduleSettings{Trigger: "recurring", Recurrence: &tuesday, OffsetDays: &offset}
	cases = append(cases, pt)
	cases = append(cases, sched("daily", "01:30", 60, nil, 0))
	nth, weekday := policy.NthLast, int32(0)
	monthlyNth := "monthly_nth_weekday"
	cases = append(cases, policy.ScheduleSettings{Trigger: "recurring", Recurrence: &monthlyNth, Nth: &nth, Weekday: &weekday})
	from := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	for _, s := range cases {
		want := starts(s, london, from, to)
		var got []time.Time
		for now := from; ; {
			at, ok := policy.NextWindow(s, now, london)
			if !ok || !at.Before(to) {
				break
			}
			got = append(got, at)
			now = at.Add(time.Minute)
		}
		if len(got) != len(want) {
			t.Fatalf("%s: next windows %v, open windows %v", *s.Recurrence, got, want)
		}
		for i := range got {
			if !got[i].Equal(want[i]) {
				t.Fatalf("%s: window %d next %v, open %v", *s.Recurrence, i, got[i], want[i])
			}
		}
	}
}

func TestNextWindowInsideAWindowIsTheFollowingOne(t *testing.T) {
	s := sched("daily", "02:00", 60, nil, 0)
	at, ok := policy.NextWindow(s, time.Date(2026, 6, 2, 2, 30, 0, 0, time.UTC), time.UTC)
	if !ok || !at.Equal(time.Date(2026, 6, 3, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("next = %v %v", at, ok)
	}
	if at, ok := policy.NextWindow(s, time.Date(2026, 6, 2, 2, 0, 0, 0, time.UTC), time.UTC); !ok || !at.Equal(time.Date(2026, 6, 2, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("next at the start = %v %v", at, ok)
	}
}

func TestNextWindowNeedsARecurringSchedule(t *testing.T) {
	for _, trigger := range []string{"manual", "on_available", "on_available_delay"} {
		if _, ok := policy.NextWindow(policy.ScheduleSettings{Trigger: trigger}, time.Now(), time.UTC); ok {
			t.Fatalf("%s has a next window", trigger)
		}
	}
	bad := "25:99"
	daily := "daily"
	if _, ok := policy.NextWindow(policy.ScheduleSettings{Trigger: "recurring", Recurrence: &daily, WindowStart: &bad}, time.Now(), time.UTC); ok {
		t.Fatal("an unreadable window start has a next window")
	}
}

func TestLocationFallsBack(t *testing.T) {
	bad, good := "Not/AZone", "Europe/London"
	zone(t, good)
	if policy.Location(&good, "UTC").String() != good || policy.Location(&bad, good).String() != good || policy.Location(nil, "").String() != "UTC" {
		t.Fatal("location fallback")
	}
}
