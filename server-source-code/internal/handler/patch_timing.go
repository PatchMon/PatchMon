package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
	// err says why the policy gives no start time; only a run that skips the timing may start then.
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

var errPreviewRunNotFound = errors.New("patch run not found")

// previewTiming is when a run started now, or the run in run_id if approved now, would begin.
func (h *PatchingHandler) previewTiming(r *http.Request, hostID string) (*runTiming, error) {
	runID := r.URL.Query().Get("run_id")
	if runID == "" {
		return h.manualRunTiming(r.Context(), hostID)
	}
	if !isValidPatchUUID(runID) {
		return nil, errPreviewRunNotFound
	}
	run, err := h.patchRuns.GetByID(r.Context(), runID)
	if err != nil {
		return nil, err
	}
	if run == nil || run.HostID != hostID {
		return nil, errPreviewRunNotFound
	}
	own, _, fromPolicy := policyRunTiming(run.PolicySnapshot)
	if !fromPolicy {
		return h.manualRunTiming(r.Context(), hostID)
	}
	t := &runTiming{runAt: time.Now().Add(own), policyID: stringPtrValue(runPolicyID(run)), policyName: stringPtrValue(run.PolicyName)}
	t.source = policy.Source{Kind: "run", PolicyID: t.policyID, PolicyName: t.policyName}
	t.schedule.PatchDelayType = "immediate"
	if own > 0 {
		t.schedule.PatchDelayType = "delayed"
	}
	return t, nil
}

func (h *PatchingHandler) manualRunTimingFrom(ctx context.Context, hostID string, eff *policy.Effective) *runTiming {
	t := &runTiming{policyID: eff.WinningPolicy.ID, policyName: eff.WinningPolicy.Name,
		source: eff.Sources["schedule.patch_delay_type"], schedule: eff.Schedule}
	if t.schedule.PatchDelayType == "" {
		t.schedule.PatchDelayType = "immediate"
	}
	t.runAt, t.zone, t.err = policy.ManualStart(t.schedule, time.Now(), h.resolveOrgTimezone(ctx))
	if t.err != nil {
		h.log.Warn("patching: the host policy gives no start time for manual runs", "host_id", hostID, "policy_id", t.policyID, "error", t.err)
	}
	return t
}

const manualStartUnset = "manual_start_unset"

// refusal is the answer to a run that would follow a timing the policy leaves incomplete, or nil.
func (t *runTiming) refusal() *runRequestError {
	if t.err == nil {
		return nil
	}
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": t.problem(), "code": manualStartUnset}}
}

// missing names the policy and what it leaves out.
func (t *runTiming) missing() string {
	missing := "a fixed time for manual patch runs that cannot be read"
	switch {
	case errors.Is(t.err, policy.ErrManualDelayMissing):
		missing = "a delay for manual patch runs, but no number of minutes"
	case errors.Is(t.err, policy.ErrManualTimeMissing):
		missing = "a fixed time for manual patch runs, but no time"
	}
	where := "The host policy " + t.source.PolicyName + " sets "
	if t.source.PolicyID == "" {
		where = "The host's own policy override sets "
	}
	return where + missing
}

// problem says what is missing and what a person starting a run can do.
func (t *runTiming) problem() string {
	return t.missing() + ". Set it in Host Policies, or choose to run immediately"
}

// assistantProblem is problem for an AI assistant, which can do neither.
func (t *runTiming) assistantProblem() string {
	return "No run was created. " + t.missing() + ". A user whose role has the can_manage_policies permission can set it in Host Policies"
}

// startISO is the start time for the API, nil when the policy leaves it incomplete.
func (t *runTiming) startISO() *string {
	if t.err != nil {
		return nil
	}
	s := t.runAt.UTC().Format(time.RFC3339)
	return &s
}

func (t *runTiming) problemPtr() *string {
	if t.err == nil {
		return nil
	}
	s := t.problem()
	return &s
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
func (t *runTiming) snapshot(atOnce bool) []byte {
	m := map[string]any{"patch_delay_type": t.schedule.PatchDelayType}
	if atOnce {
		m["started_at_once"] = true
	}
	if t.policyID != "" {
		m["policy_id"], m["name"], m["timing_source"] = t.policyID, t.policyName, t.source
	}
	switch t.schedule.PatchDelayType {
	case "delayed":
		m["delay_minutes"] = t.schedule.ManualDelayMinutes
	case "fixed_time":
		m["fixed_time_utc"], m["timezone"], m["schedule_timezone"] = t.schedule.ManualFixedTime, t.schedule.Timezone, t.zone
	}
	b, _ := json.Marshal(m)
	return b
}
