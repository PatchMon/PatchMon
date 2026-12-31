package policy

import (
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

// ManualStart is when a run a person starts at now begins under s: at once, delay_minutes later, or at the next
// fixed_time_utc on the clock of s's time zone (else org). zone is set only for a fixed time. The trigger and
// window do not hold such a run. An unreadable fixed time returns now and the error.
func ManualStart(s ScheduleSettings, now time.Time, org string) (at time.Time, zone string, err error) {
	now = now.UTC()
	switch {
	case s.PatchDelayType == "delayed" && s.DelayMinutes != nil:
		return now.Add(time.Duration(*s.DelayMinutes) * time.Minute), "", nil
	case s.PatchDelayType == "fixed_time" && s.FixedTimeUTC != nil && *s.FixedTimeUTC != "":
		loc := Location(s.Timezone, org)
		at, err := store.NextFixedWallClockUTC(now, *s.FixedTimeUTC, loc)
		if err != nil {
			return now, loc.String(), err
		}
		return at, loc.String(), nil
	}
	return now, "", nil
}
