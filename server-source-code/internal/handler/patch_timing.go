package handler

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
)

const (
	policyLoadFailed   = "Failed to load the host's policy"
	noPolicyTimingName = "Default (immediate)"
)

// runTiming is when a run a person or an assistant starts would begin, and the host policy that says so.
type runTiming struct {
	runAt      time.Time
	policyID   string
	policyName string
	// source is where the delay type comes from: the policy, the default policy or the host's own override.
	source   policy.Source
	schedule policy.ScheduleSettings
	// zone is the time zone a fixed time was worked out in.
	zone string
	// err is a fixed time that could not be read; runAt is then now.
	err error
}

func (h *PatchingHandler) manualRunTiming(ctx context.Context, hostID string) (*runTiming, error) {
	eff := &policy.Effective{}
	if h.policies != nil {
		e, err := h.policies.ForHost(ctx, hostID)
		switch {
		case errors.Is(err, policy.ErrHostNotFound):
		case err != nil:
			return nil, err
		default:
			eff = e
		}
	}
	return h.manualRunTimingFrom(ctx, hostID, eff), nil
}

func (h *PatchingHandler) manualRunTimingFrom(ctx context.Context, hostID string, eff *policy.Effective) *runTiming {
	t := &runTiming{policyID: eff.WinningPolicy.ID, policyName: eff.WinningPolicy.Name,
		source: eff.Sources["schedule.patch_delay_type"], schedule: eff.Schedule}
	if t.schedule.PatchDelayType == "" {
		t.schedule.PatchDelayType = "immediate"
	}
	t.runAt, t.zone, t.err = policy.ManualStart(t.schedule, time.Now(), h.resolveOrgTimezone(ctx))
	if t.err != nil {
		h.log.Warn("patching: the host policy's fixed time cannot be read, so a run starts at once",
			"host_id", hostID, "policy_id", t.policyID, "fixed_time_utc", t.schedule.FixedTimeUTC, "error", t.err)
	}
	return t
}

func (t *runTiming) displayName() string {
	if t.policyName == "" {
		return noPolicyTimingName
	}
	return t.policyName
}

func (t *runTiming) idPtr() *string   { return strOrNil(t.policyID) }
func (t *runTiming) namePtr() *string { return strOrNil(t.policyName) }

// snapshot is the run's policy_snapshot. It has no "source": "policy", which marks a run the scheduler made.
func (t *runTiming) snapshot() []byte {
	m := map[string]any{"patch_delay_type": t.schedule.PatchDelayType}
	if t.policyID != "" {
		m["policy_id"], m["name"], m["timing_source"] = t.policyID, t.policyName, t.source
	}
	switch t.schedule.PatchDelayType {
	case "delayed":
		m["delay_minutes"] = t.schedule.DelayMinutes
	case "fixed_time":
		m["fixed_time_utc"], m["timezone"], m["schedule_timezone"] = t.schedule.FixedTimeUTC, t.schedule.Timezone, t.zone
	}
	b, _ := json.Marshal(m)
	return b
}
