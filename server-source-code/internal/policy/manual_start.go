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

// ManualStart is when a run a person starts at now begins under s: at once, ManualDelayMinutes later, or at the next
// ManualFixedTime on the clock of s's time zone (else org). zone is set only for a fixed time. The trigger and
// window do not hold such a run. With an error at is now, and a run must not start on it.
func ManualStart(s ScheduleSettings, now time.Time, org string) (at time.Time, zone string, err error) {
	now = now.UTC()
	switch s.PatchDelayType {
	case "delayed":
		if s.ManualDelayMinutes == nil {
			return now, "", ErrManualDelayMissing
		}
		return now.Add(time.Duration(*s.ManualDelayMinutes) * time.Minute), "", nil
	case "fixed_time":
		loc := Location(s.Timezone, org)
		if s.ManualFixedTime == nil || *s.ManualFixedTime == "" {
			return now, loc.String(), ErrManualTimeMissing
		}
		at, err := store.NextFixedWallClockUTC(now, *s.ManualFixedTime, loc)
		if err != nil {
			return now, loc.String(), err
		}
		return at, loc.String(), nil
	}
	return now, "", nil
}

// manualFields returns the first patch_delay_type of the layers, highest first, with the number or time that goes with
// it: the first one set by that layer or one above it.
func manualFields(layers []*Settings) (kind string, minutes *int32, at *string) {
	for _, l := range layers {
		sc := l.schedule()
		if minutes == nil {
			minutes = sc.DelayMinutes
		}
		if at == nil {
			at = sc.FixedTimeUTC
		}
		if sc.PatchDelayType != nil {
			kind = *sc.PatchDelayType
			break
		}
	}
	if kind != "delayed" {
		minutes = nil
	}
	if kind != "fixed_time" {
		at = nil
	}
	return kind, minutes, at
}

// TouchesManualStart says whether s sets anything that decides when a manual run starts.
func TouchesManualStart(s *Settings) bool {
	sc := s.schedule()
	return sc.PatchDelayType != nil || sc.DelayMinutes != nil || sc.FixedTimeUTC != nil
}

// CheckManualStart refuses a delayed or fixed_time manual start, as the layers combine, without its number or time.
func CheckManualStart(layers ...*Settings) []FieldError {
	kind, minutes, at := manualFields(layers)
	switch {
	case kind == "delayed" && minutes == nil:
		return []FieldError{{Field: "schedule.delay_minutes", Message: "is required when manual patch runs start after a delay"}}
	case kind == "fixed_time" && at == nil:
		return []FieldError{{Field: "schedule.fixed_time_utc", Message: "is required when manual patch runs start at a fixed time"}}
	}
	return nil
}
