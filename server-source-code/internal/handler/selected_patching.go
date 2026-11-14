package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

var errPreviewOnly = &runRequestError{Status: http.StatusOK}

// PreviewSelectedPatch runs the same checks as the UI trigger, including the host's approval rule, and creates nothing.
func (h *PatchingHandler) PreviewSelectedPatch(ctx context.Context, hostID string, names []string) (map[string]interface{}, error) {
	var plan map[string]interface{}
	_, e := h.selectedRun(ctx, hostID, names, "", func(rv runReview) *runRequestError {
		p, e := h.selectedPlan(ctx, rv, names)
		if e != nil {
			return e
		}
		plan = p
		return errPreviewOnly
	})
	if e == errPreviewOnly {
		return plan, nil
	}
	return nil, selectedError(e)
}

// SubmitSelectedPatch creates the run through createRun, refusing when the host no longer matches snapshot.
// Callers must authorise the user and persist a single-use claim before calling.
func (h *PatchingHandler) SubmitSelectedPatch(ctx context.Context, hostID string, names []string, runID string, snapshot json.RawMessage) (map[string]interface{}, error) {
	if !isValidPatchUUID(runID) || len(snapshot) == 0 {
		return nil, errors.New("invalid patch submission")
	}
	out, e := h.selectedRun(ctx, hostID, names, runID, func(rv runReview) *runRequestError {
		plan, e := h.selectedPlan(ctx, rv, names)
		if e != nil {
			return e
		}
		if !sameSnapshot(plan, snapshot) {
			return badRunRequest("Host inventory, targets, policy or approval rule changed; preview again")
		}
		return nil
	})
	if e != nil {
		return nil, selectedError(e)
	}
	result := map[string]interface{}{
		"patch_run_id":     out.PatchRunID,
		"job_id":           out.JobID,
		"run_at":           out.RunAt.UTC().Format(time.RFC3339),
		"status":           out.Status,
		"queued":           !out.PendingApproval,
		"pending_approval": out.PendingApproval,
	}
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

func (h *PatchingHandler) selectedRun(ctx context.Context, hostID string, names []string, runID string, review func(runReview) *runRequestError) (*triggerOutcome, *runRequestError) {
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
	return h.createRun(ctx, host, body, nil, 0, runOrigin{by: &userID, contextHost: hostctx.TenantHostKey(ctx), runID: runID, review: review})
}

func (h *PatchingHandler) selectedPlan(ctx context.Context, rv runReview, names []string) (map[string]interface{}, *runRequestError) {
	if rv.policyErr != nil {
		return nil, badRunRequest("Unable to resolve scheduling policy")
	}
	if rv.scheduleErr != nil {
		return nil, badRunRequest("Invalid scheduling policy; ask an operator to correct it")
	}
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
	delete(a, "last_report")
	delete(b, "last_report")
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
	return errors.New(message)
}
