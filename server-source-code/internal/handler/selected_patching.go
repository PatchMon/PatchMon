package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var errPreviewOnly = &runRequestError{Status: http.StatusOK}

// PreviewSelectedPatch runs the same checks as the UI trigger, including the host's approval rule, and creates nothing.
func (h *PatchingHandler) PreviewSelectedPatch(ctx context.Context, hostID string, names []string) (map[string]interface{}, error) {
	var plan map[string]interface{}
	_, e := h.selectedRun(ctx, hostID, names, "", nil, func(rv runReview) *runRequestError {
		p, e := h.selectedPlan(ctx, rv, names)
		if e != nil {
			return e
		}
		h.addSnapshotWarning(ctx, p, rv.notReady)
		plan = p
		return errPreviewOnly
	})
	if e != errPreviewOnly {
		return nil, selectedError(e)
	}
	w, err := h.maintenanceWindow(ctx, hostID, time.Now())
	if err != nil {
		return nil, err
	}
	plan["maintenance_window"] = w.view()
	return plan, nil
}

// SubmitSelectedPatch creates the run through createRun, refusing when the host no longer matches snapshot.
// Callers must authorise the user and persist a single-use claim before calling. beforeCreate stores what is known
// about the run just before it is created, and its error stops the run.
func (h *PatchingHandler) SubmitSelectedPatch(ctx context.Context, hostID string, names []string, runID string, snapshot json.RawMessage, beforeCreate func(map[string]interface{}) error) (map[string]interface{}, error) {
	if !isValidPatchUUID(runID) || len(snapshot) == 0 {
		return nil, errors.New("invalid patch submission")
	}
	if !isValidPatchUUID(hostID) {
		return nil, selectedError(badRunRequest("Valid host_id is required"))
	}
	w, err := h.maintenanceWindow(ctx, hostID, time.Now())
	if err != nil {
		return nil, err
	}
	if w.restricted && !w.open {
		return nil, errors.New(w.refusal())
	}
	var deadline *time.Time
	if w.restricted {
		deadline = &w.end
	}
	out, e := h.selectedRun(ctx, hostID, names, runID, deadline, func(rv runReview) *runRequestError {
		plan, e := h.selectedPlan(ctx, rv, names)
		if e != nil {
			return e
		}
		if !sameSnapshot(plan, snapshot) {
			return badRunRequest("Host inventory, targets, policy or approval rule changed; preview again")
		}
		if deadline != nil && rv.policyRunAt.After(*deadline) {
			return badRunRequest(w.lateRefusal(rv.policyRunAt, rv.policySnapshot))
		}
		known := map[string]interface{}{}
		h.addSnapshotWarning(ctx, known, rv.notReady)
		if err := beforeCreate(known); err != nil {
			return serverRunError("Unable to record the submission")
		}
		return nil
	})
	if e != nil {
		return nil, selectedError(e)
	}
	result := map[string]interface{}{
		"patch_run_id":       out.PatchRunID,
		"job_id":             out.JobID,
		"run_at":             out.RunAt.UTC().Format(time.RFC3339),
		"status":             out.Status,
		"queued":             !out.PendingApproval,
		"pending_approval":   out.PendingApproval,
		"maintenance_window": w.view(),
	}
	h.addSnapshotWarning(ctx, result, out.NotReady)
	switch {
	case out.FourEyes != "":
		result["four_eyes"] = out.FourEyes
		result["message"] = "This host's policy needs a second person to approve, so the run is waiting for approval in PatchMon"
	case out.Delayed:
		result["message"] = "Patch scheduled for " + out.RunAt.UTC().Format(time.RFC3339)
	default:
		result["message"] = "Patch queued"
	}
	return result, nil
}

func (h *PatchingHandler) selectedRun(ctx context.Context, hostID string, names []string, runID string, deadline *time.Time, review func(runReview) *runRequestError) (*triggerOutcome, *runRequestError) {
	if !isValidPatchUUID(hostID) {
		return nil, badRunRequest("Valid host_id is required")
	}
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	if userID == "" {
		return nil, &runRequestError{Status: http.StatusUnauthorized, Body: map[string]interface{}{"error": "A signed-in user is required"}}
	}
	body := &triggerBody{HostID: hostID, PatchType: "patch_package", PackageNames: names, RebootPolicy: store.RebootPolicyNever}
	if e := body.validate(); e != nil {
		return nil, e
	}
	host, err := h.hosts.GetByID(ctx, hostID)
	if err != nil || host == nil {
		return nil, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Host not found"}}
	}
	return h.createRun(ctx, host, body, nil, 0, runOrigin{by: &userID, contextHost: hostctx.TenantHostKey(ctx), runID: runID, review: review, deadline: deadline})
}

func (h *PatchingHandler) selectedPlan(ctx context.Context, rv runReview, names []string) (map[string]interface{}, *runRequestError) {
	updates, err := h.patchRuns.SelectedUpdates(ctx, rv.host.ID, names)
	if err != nil {
		return nil, badRunRequest("Unable to read selected update inventory")
	}
	if len(updates) != len(names) {
		return nil, badRunRequest("Select unique packages from this host's current update inventory")
	}
	for _, update := range updates {
		if !update.NeedsUpdate {
			return nil, badRunRequest("A selected package no longer has a reported update; preview again")
		}
	}
	targets := map[string]interface{}{
		"items":                   rv.opts.Items,
		"windows_include_updates": rv.opts.WindowsIncludeUpdates,
		"windows_include_apps":    rv.opts.WindowsIncludeApps,
		"reboot_policy":           rv.body.RebootPolicy,
	}
	return map[string]interface{}{
		"host_id": rv.host.ID, "host_name": rv.host.FriendlyName, "os": rv.host.OSType,
		"last_report": rv.host.LastUpdate, "needs_reboot": rv.host.NeedsReboot,
		"package_manager": rv.host.PackageManager, "agent_version": rv.host.AgentVersion,
		"package_names": rv.pkgNames, "targets": targets, "updates": updates,
		"policy_id": rv.policyID, "policy": json.RawMessage(rv.policySnapshot),
		"approval_required": rv.approvalRequired,
	}, nil
}

func sameSnapshot(plan map[string]interface{}, snapshot json.RawMessage) bool {
	current, err := json.Marshal(plan)
	if err != nil {
		return false
	}
	var a, b map[string]interface{}
	if json.Unmarshal(current, &a) != nil || json.Unmarshal(snapshot, &b) != nil {
		return false
	}
	for _, k := range []string{"last_report", "maintenance_window", "snapshot_warnings"} {
		delete(a, k)
		delete(b, k)
	}
	ca, err1 := json.Marshal(a)
	cb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(ca, cb)
}

func selectedError(e *runRequestError) error {
	if e == nil {
		return errors.New("patch request refused")
	}
	message, _ := e.Body["error"].(string)
	if message == "" {
		message = "Patch request refused"
	}
	out := &selectedRefusal{message: message, details: map[string]interface{}{}}
	for _, k := range []string{"code", "rejected", "hosts"} {
		if v, ok := e.Body[k]; ok {
			out.details[k] = v
		}
	}
	return out
}

// selectedRefusal is a refused selected-package run, with the packages or hosts that caused it.
type selectedRefusal struct {
	message string
	details map[string]interface{}
}

func (e *selectedRefusal) Error() string { return e.message }

// RefusalDetails returns what caused the refusal. It can hold text from hosts.
func (e *selectedRefusal) RefusalDetails() map[string]interface{} { return e.details }

type selectedWindow struct {
	restricted bool
	open       bool
	known      bool
	trigger    string
	policyName string
	loc        *time.Location
	start, end time.Time
}

func (h *PatchingHandler) maintenanceWindow(ctx context.Context, hostID string, now time.Time) (*selectedWindow, error) {
	if h.policies == nil {
		return &selectedWindow{}, nil
	}
	eff, err := h.policies.ForHost(ctx, hostID)
	if errors.Is(err, policy.ErrHostNotFound) {
		return &selectedWindow{}, nil
	}
	if err != nil {
		return nil, selectedError(serverRunError("Unable to read the host policy's maintenance window"))
	}
	w := &selectedWindow{trigger: eff.Schedule.Trigger}
	if eff.Schedule.Trigger != "recurring" {
		return w, nil
	}
	w.restricted = true
	w.policyName = eff.Sources["schedule.trigger"].PolicyName
	if w.policyName == "" {
		w.policyName = eff.WinningPolicy.Name
	}
	w.loc = policy.Location(eff.Schedule.Timezone, h.resolveOrgTimezone(ctx))
	length := policy.WindowLength(eff.Schedule)
	if at, ok := policy.OpenWindow(eff.Schedule, now, w.loc); ok {
		w.open, w.known, w.start, w.end = true, true, at, at.Add(length)
	} else if at, ok := policy.NextWindow(eff.Schedule, now, w.loc); ok {
		w.known, w.start, w.end = true, at, at.Add(length)
	}
	return w, nil
}

func (w *selectedWindow) view() map[string]interface{} {
	if !w.restricted {
		return map[string]interface{}{"restricted": false, "trigger": w.trigger}
	}
	out := map[string]interface{}{"restricted": true, "open": w.open, "policy_name": w.policyName, "timezone": w.loc.String()}
	if w.known {
		out["start"] = w.start.In(w.loc).Format(time.RFC3339)
		out["end"] = w.end.In(w.loc).Format(time.RFC3339)
	}
	return out
}

func (w *selectedWindow) refusal() string {
	when := "PatchMon could not work out its next window"
	if w.known {
		when = "The next window is " + w.start.In(w.loc).Format(time.RFC3339) + " to " + w.end.In(w.loc).Format(time.RFC3339) + " (" + w.loc.String() + ")"
	}
	return "No run was created: this host only allows patching during its policy's maintenance window. " + when + ". A user whose role has the can_manage_policies permission can change the window in Host Policies. Policy: " + w.policyName
}

func (w *selectedWindow) lateRefusal(runAt time.Time, timing []byte) string {
	var p struct {
		DelayType    string        `json:"patch_delay_type"`
		DelayMinutes *int32        `json:"delay_minutes"`
		FixedTimeUTC *string       `json:"fixed_time_utc"`
		ScheduleTZ   string        `json:"schedule_timezone"`
		Source       policy.Source `json:"timing_source"`
	}
	_ = json.Unmarshal(timing, &p)
	delay := p.DelayType
	switch {
	case p.DelayType == "delayed" && p.DelayMinutes != nil:
		delay = fmt.Sprintf("a delay of %d minutes", *p.DelayMinutes)
	case p.DelayType == "fixed_time" && p.FixedTimeUTC != nil:
		delay = "a fixed time of " + *p.FixedTimeUTC
		if p.ScheduleTZ != "" {
			delay += " (" + p.ScheduleTZ + ")"
		}
	}
	setBy := "Policy that sets it: " + p.Source.PolicyName
	if p.Source.PolicyID == "" {
		setBy = "It is set on the host itself"
	}
	return "No run was created: the host's policy sets " + delay + " for runs that are started by hand or by an assistant, which would start the run at " + runAt.In(w.loc).Format(time.RFC3339) + ", after the maintenance window ends at " + w.end.In(w.loc).Format(time.RFC3339) + " (" + w.loc.String() + "). A user whose role has the can_manage_policies permission can change the policy. " + setBy + ". Policy that sets the window: " + w.policyName
}
