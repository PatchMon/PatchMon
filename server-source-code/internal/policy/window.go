package policy

import (
	"slices"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// DefaultWindowMinutes is the length of a recurring window that does not set one.
const DefaultWindowMinutes = 60

// OpenWindow returns the start of the recurring window that contains now, if any. Windows start at
// window_start wall-clock time in loc on the days the recurrence allows and last window_minutes of
// real time, so one that starts late in the evening can run past midnight. A wall-clock start that
// does not exist on a spring-forward day moves forward as time.Date does.
func OpenWindow(s ScheduleSettings, now time.Time, loc *time.Location) (time.Time, bool) {
	if s.Trigger != "recurring" || s.Recurrence == nil {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	start := "00:00"
	if s.WindowStart != nil {
		start = *s.WindowStart
	}
	hh, mm, ss, err := store.ParseHHMM(start)
	if err != nil {
		return time.Time{}, false
	}
	length := time.Duration(DefaultWindowMinutes) * time.Minute
	if s.WindowMinutes != nil && *s.WindowMinutes > 0 {
		length = time.Duration(*s.WindowMinutes) * time.Minute
	}
	local := now.In(loc)
	for back := 0; back <= 1; back++ {
		day := time.Date(local.Year(), local.Month(), local.Day()-back, 12, 0, 0, 0, loc)
		if !runsOn(s, day) {
			continue
		}
		at := laterOccurrence(time.Date(day.Year(), day.Month(), day.Day(), hh, mm, ss, 0, loc))
		if !now.Before(at) && now.Before(at.Add(length)) {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

// laterOccurrence picks the second of a wall time that happens twice when clocks go back; time.Date
// does not say which one it returns, and it differs between zones.
func laterOccurrence(at time.Time) time.Time {
	for _, d := range []time.Duration{2 * time.Hour, time.Hour, 30 * time.Minute} {
		c := at.Add(d).In(at.Location())
		if c.Year() == at.Year() && c.YearDay() == at.YearDay() && c.Hour() == at.Hour() && c.Minute() == at.Minute() && c.Second() == at.Second() {
			return c
		}
	}
	return at
}

func runsOn(s ScheduleSettings, day time.Time) bool {
	switch *s.Recurrence {
	case "daily":
		return true
	case "weekly":
		return slices.Contains(s.Weekdays, int32(day.Weekday()))
	case "monthly":
		if s.Monthday == nil {
			return false
		}
		last := time.Date(day.Year(), day.Month()+1, 0, 12, 0, 0, 0, day.Location()).Day()
		return day.Day() == min(int(*s.Monthday), last)
	}
	return false
}
