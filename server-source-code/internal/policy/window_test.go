package policy_test

import (
	"testing"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

func sched(recurrence, start string, minutes int32, weekdays []int32, monthday int32) policy.ScheduleSettings {
	s := policy.ScheduleSettings{Trigger: "recurring", Recurrence: &recurrence, WindowStart: &start, WindowMinutes: &minutes, Weekdays: weekdays}
	if monthday > 0 {
		s.Monthday = &monthday
	}
	return s
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("no tzdata for %s: %v", name, err)
	}
	return loc
}

// starts scans every minute from from to to and returns each distinct window start found.
func starts(s policy.ScheduleSettings, loc *time.Location, from, to time.Time) []time.Time {
	var out []time.Time
	for now := from; now.Before(to); now = now.Add(time.Minute) {
		if at, ok := policy.OpenWindow(s, now, loc); ok && (len(out) == 0 || !out[len(out)-1].Equal(at)) {
			out = append(out, at)
		}
	}
	return out
}

func TestOpenWindowDaily(t *testing.T) {
	london := zone(t, "Europe/London")
	s := sched("daily", "03:00", 60, nil, 0)
	if at, ok := policy.OpenWindow(s, time.Date(2026, 7, 1, 2, 30, 0, 0, time.UTC), london); !ok || !at.Equal(time.Date(2026, 7, 1, 2, 0, 0, 0, time.UTC)) {
		t.Errorf("summer 03:00 London = %v %v, want 02:00 UTC", at, ok)
	}
	if at, ok := policy.OpenWindow(s, time.Date(2026, 12, 1, 3, 59, 0, 0, time.UTC), london); !ok || !at.Equal(time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("winter 03:00 London = %v %v, want 03:00 UTC", at, ok)
	}
	if _, ok := policy.OpenWindow(s, time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC), london); ok {
		t.Error("the window must close after 60 minutes")
	}
	if _, ok := policy.OpenWindow(s, time.Date(2026, 12, 1, 2, 59, 0, 0, time.UTC), london); ok {
		t.Error("the window must not open early")
	}
}

func TestOpenWindowAcrossDSTChanges(t *testing.T) {
	cases := []struct {
		zone, start string
		day         time.Time
	}{
		{"Europe/London", "01:30", time.Date(2026, 3, 29, 0, 0, 0, 0, time.UTC)},
		{"Europe/London", "01:30", time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)},
		{"America/New_York", "02:30", time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)},
		{"America/New_York", "01:30", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		{"America/New_York", "23:00", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		loc := zone(t, c.zone)
		s := sched("daily", c.start, 30, nil, 0)
		got := starts(s, loc, c.day.Add(-12*time.Hour), c.day.Add(36*time.Hour))
		if len(got) != 2 {
			t.Errorf("%s %s around %s: %d windows %v, want one a day", c.zone, c.start, c.day.Format("2006-01-02"), len(got), got)
			continue
		}
		if d := got[1].Sub(got[0]); d < 23*time.Hour || d > 25*time.Hour {
			t.Errorf("%s %s: windows %v apart", c.zone, c.start, d)
		}
	}
	london := zone(t, "Europe/London")
	at, ok := policy.OpenWindow(sched("daily", "01:30", 30, nil, 0), time.Date(2026, 3, 29, 1, 40, 0, 0, time.UTC), london)
	if !ok || !at.Equal(time.Date(2026, 3, 29, 1, 30, 0, 0, time.UTC)) {
		t.Errorf("01:30 does not exist in London on 29 March; it moves to 02:30 BST (01:30 UTC): got %v %v", at, ok)
	}
}

func TestOpenWindowAcrossMidnight(t *testing.T) {
	s := sched("daily", "23:30", 120, nil, 0)
	at, ok := policy.OpenWindow(s, time.Date(2026, 5, 2, 0, 45, 0, 0, time.UTC), time.UTC)
	if !ok || !at.Equal(time.Date(2026, 5, 1, 23, 30, 0, 0, time.UTC)) {
		t.Errorf("after midnight inside yesterday's window: %v %v", at, ok)
	}
	w := sched("weekly", "23:00", 180, []int32{0}, 0)
	monday := time.Date(2026, 5, 4, 1, 0, 0, 0, time.UTC)
	if at, ok := policy.OpenWindow(w, monday, time.UTC); !ok || at.Weekday() != time.Sunday {
		t.Errorf("a Sunday window running into Monday: %v %v", at, ok)
	}
}

func TestOpenWindowWeeklyAndMonthly(t *testing.T) {
	w := sched("weekly", "04:00", 60, []int32{1, 4}, 0)
	got := starts(w, time.UTC, time.Date(2026, 5, 3, 0, 0, 0, 0, time.UTC), time.Date(2026, 5, 17, 0, 0, 0, 0, time.UTC))
	var days []time.Weekday
	for _, g := range got {
		days = append(days, g.Weekday())
	}
	if len(days) != 4 || days[0] != time.Monday || days[1] != time.Thursday || days[2] != time.Monday || days[3] != time.Thursday {
		t.Errorf("weekly Monday and Thursday: %v", got)
	}
	m := sched("monthly", "05:00", 60, nil, 31)
	got = starts(m, time.UTC, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))
	if len(got) != 3 || got[0].Day() != 31 || got[1].Day() != 28 || got[2].Day() != 31 {
		t.Errorf("monthday 31 runs on the month's last day when it is shorter: %v", got)
	}
	if _, ok := policy.OpenWindow(policy.ScheduleSettings{Trigger: "manual"}, time.Now(), time.UTC); ok {
		t.Error("a manual schedule has no window")
	}
}

func TestAmbiguousAutumnTimeFiresOnceAtTheLaterOccurrence(t *testing.T) {
	cases := []struct {
		zone string
		day  time.Time
		want time.Time
	}{
		{"Europe/London", time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)},
		{"America/New_York", time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC)},
	}
	for _, c := range cases {
		loc := zone(t, c.zone)
		s := sched("daily", "01:30", 30, nil, 0)
		var fired []time.Time
		for now := c.day; now.Before(c.day.Add(12 * time.Hour)); now = now.Add(time.Minute) {
			if at, ok := policy.OpenWindow(s, now, loc); ok && (len(fired) == 0 || !fired[len(fired)-1].Equal(at)) {
				fired = append(fired, at)
			}
		}
		if len(fired) != 1 || !fired[0].Equal(c.want) {
			t.Errorf("%s: windows %v, want only %v", c.zone, fired, c.want)
		}
	}
}
