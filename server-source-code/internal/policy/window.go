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
// does not exist on a spring-forward day moves forward by the gap.
func OpenWindow(s ScheduleSettings, now time.Time, loc *time.Location) (time.Time, bool) {
	if s.Trigger != "recurring" || s.Recurrence == nil {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	hh, mm, ss, err := windowStart(s)
	if err != nil {
		return time.Time{}, false
	}
	length := WindowLength(s)
	local := now.In(loc)
	for back := 0; back <= 1; back++ {
		day := time.Date(local.Year(), local.Month(), local.Day()-back, 12, 0, 0, 0, loc)
		if !runsOn(s, day) {
			continue
		}
		at := laterOccurrence(wallTime(day, hh, mm, ss, loc))
		if !now.Before(at) && now.Before(at.Add(length)) {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

// NextWindow returns the start of the first recurring window that starts at or after now, looking up to
// 400 days ahead.
func NextWindow(s ScheduleSettings, now time.Time, loc *time.Location) (time.Time, bool) {
	if s.Trigger != "recurring" || s.Recurrence == nil {
		return time.Time{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	hh, mm, ss, err := windowStart(s)
	if err != nil {
		return time.Time{}, false
	}
	local := now.In(loc)
	for ahead := 0; ahead <= 400; ahead++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+ahead, 12, 0, 0, 0, loc)
		if !runsOn(s, day) {
			continue
		}
		if at := laterOccurrence(wallTime(day, hh, mm, ss, loc)); !at.Before(now) {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

// WindowLength is how long each recurring window of s lasts.
func WindowLength(s ScheduleSettings) time.Duration {
	if s.WindowMinutes != nil && *s.WindowMinutes > 0 {
		return time.Duration(*s.WindowMinutes) * time.Minute
	}
	return time.Duration(DefaultWindowMinutes) * time.Minute
}

// Location is the zone a schedule's windows use: its own time zone, else org, else UTC.
func Location(tz *string, org string) *time.Location {
	names := []string{org}
	if tz != nil {
		names = []string{*tz, org}
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.UTC
}

func windowStart(s ScheduleSettings) (int, int, int, error) {
	start := "00:00"
	if s.WindowStart != nil {
		start = *s.WindowStart
	}
	return store.ParseHHMM(start)
}

func WindowOccurrences(s ScheduleSettings, from, to time.Time, loc *time.Location, limit int) []time.Time {
	if limit <= 0 {
		return nil
	}
	var out []time.Time
	EachWindowOccurrence(s, from, to, loc, func(at time.Time) bool {
		out = append(out, at)
		return len(out) < limit
	})
	return out
}

func EachWindowOccurrence(s ScheduleSettings, from, to time.Time, loc *time.Location, fn func(time.Time) bool) {
	if s.Trigger != "recurring" || s.Recurrence == nil || !from.Before(to) {
		return
	}
	if loc == nil {
		loc = time.UTC
	}
	hh, mm, ss, err := windowStart(s)
	if err != nil {
		return
	}
	length := WindowLength(s)
	first := from.Add(-length).In(loc)
	last := to.In(loc)
	for day := time.Date(first.Year(), first.Month(), first.Day()-1, 12, 0, 0, 0, loc); !day.After(last.AddDate(0, 0, 1)); day = time.Date(day.Year(), day.Month(), day.Day()+1, 12, 0, 0, 0, loc) {
		if !runsOn(s, day) {
			continue
		}
		at := laterOccurrence(wallTime(day, hh, mm, ss, loc))
		if at.Before(to) && at.Add(length).After(from) && !fn(at.UTC()) {
			return
		}
	}
}

// wallTime is hh:mm:ss on day in loc. A time skipped by a spring-forward change moves forward by the gap
// (02:30 becomes 03:30); time.Date alone moves it either way depending on the zone.
func wallTime(day time.Time, hh, mm, ss int, loc *time.Location) time.Time {
	at := time.Date(day.Year(), day.Month(), day.Day(), hh, mm, ss, 0, loc)
	if at.Hour() == hh && at.Minute() == mm && at.Second() == ss {
		return at
	}
	_, before := at.Add(-6 * time.Hour).Zone()
	return time.Date(day.Year(), day.Month(), day.Day(), hh, mm, ss, 0, time.UTC).Add(-time.Duration(before) * time.Second).In(loc)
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
	case "monthly_nth_weekday":
		if s.Nth == nil || s.Weekday == nil || int32(day.Weekday()) != *s.Weekday {
			return false
		}
		if *s.Nth == NthLast {
			return day.AddDate(0, 0, 7).Month() != day.Month()
		}
		return Nth((day.Day()-1)/7+1) == *s.Nth
	case "patch_tuesday":
		offset := 0
		if s.OffsetDays != nil {
			offset = int(*s.OffsetDays)
		}
		for back := 0; back <= 1; back++ {
			at := PatchTuesday(day.Year(), day.Month()-time.Month(back), day.Location()).AddDate(0, 0, offset)
			if at.Year() == day.Year() && at.YearDay() == day.YearDay() {
				return true
			}
		}
	}
	return false
}

// PatchTuesday returns noon on the second Tuesday of month in loc; month may be out of range, as for time.Date.
func PatchTuesday(year int, month time.Month, loc *time.Location) time.Time {
	first := time.Date(year, month, 1, 12, 0, 0, 0, loc)
	toTuesday := (int(time.Tuesday) - int(first.Weekday()) + 7) % 7
	return first.AddDate(0, 0, toTuesday+7)
}
