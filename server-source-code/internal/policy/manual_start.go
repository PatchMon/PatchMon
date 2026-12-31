package policy

import (
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// Why ManualStart cannot say when a run starts.
var (
	ErrManualDelayMissing = errors.New("the policy delays runs people start but sets no number of minutes")
	ErrManualTimeMissing  = errors.New("the policy starts runs people start at a fixed time but sets no time")
)

// ManualStart is when a run a person starts at now begins under s: at once, delay_minutes later, or at the next
// fixed_time_utc on the clock of s's time zone (else org). zone is set only for a fixed time. The trigger and
// window do not hold such a run. With an error at is now, and a run must not start on it.
func ManualStart(s ScheduleSettings, now time.Time, org string) (at time.Time, zone string, err error) {
	now = now.UTC()
	switch s.PatchDelayType {
	case "delayed":
		if s.DelayMinutes == nil {
			return now, "", ErrManualDelayMissing
		}
		return now.Add(time.Duration(*s.DelayMinutes) * time.Minute), "", nil
	case "fixed_time":
		loc := Location(s.Timezone, org)
		if s.FixedTimeUTC == nil || *s.FixedTimeUTC == "" {
			return now, loc.String(), ErrManualTimeMissing
		}
		at, err := store.NextFixedWallClockUTC(now, *s.FixedTimeUTC, loc)
		if err != nil {
			return now, loc.String(), err
		}
		return at, loc.String(), nil
	}
	return now, "", nil
}

// CheckManualStart refuses a delayed or fixed_time manual start, as the layers combine, without its number or
// time. It names only fields the document in layers[0] can put right.
func CheckManualStart(layers ...*Settings) []FieldError {
	var kind, at *string
	var minutes *int32
	for _, l := range layers {
		sc := l.schedule()
		if kind == nil {
			kind = sc.PatchDelayType
		}
		if minutes == nil {
			minutes = sc.DelayMinutes
		}
		if at == nil {
			at = sc.FixedTimeUTC
		}
	}
	switch {
	case kind == nil:
	case *kind == "delayed" && minutes == nil:
		return []FieldError{{Field: "schedule.delay_minutes", Message: "is required when manual patch runs start after a delay"}}
	case *kind == "fixed_time" && at == nil:
		return []FieldError{{Field: "schedule.fixed_time_utc", Message: "is required when manual patch runs start at a fixed time"}}
	}
	return nil
}
