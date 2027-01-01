package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchfailure"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const (
	auditEventPatchRunDeclined = "patch_run_declined"
	auditEventPatchRunRetried  = "patch_run_retried"
	maxDeclineReasonRunes      = 500
)

var awaitingApprovalStatuses = map[string]bool{"pending_approval": true, "validated": true, "pending_validation": true}

var knownPatchRunStatuses = map[string]bool{
	"scheduled": true, "queued": true, "pending_validation": true, "pending_approval": true, "validated": true,
	"approved": true, "running": true, "completed": true, "failed": true, "cancelled": true, "timed_out": true,
	"agent_disconnected": true, "skipped": true, "dry_run_completed": true, "declined": true, "active": true,
}

const runGroupFilterPrefix = "group:"

var runStatusGroups = map[string][]string{
	"approval":  {"pending_approval", "validated", "pending_validation"},
	"failed":    {"failed", "timed_out", "agent_disconnected"},
	"running":   {"queued", "running"},
	"scheduled": {"scheduled"},
	"done":      {"completed", "cancelled", "declined", "approved", "dry_run_completed", "skipped"},
}

func runGroupCounts(byStatus map[string]int) map[string]int {
	out := make(map[string]int, len(runStatusGroups))
	for id, statuses := range runStatusGroups {
		for _, s := range statuses {
			out[id] += byStatus[s]
		}
	}
	return out
}

// parseStatusFilter keeps the known values of a comma-separated status filter; ok is false when
// a filter was given and none of its values is known, so the caller can answer with no runs.
func parseStatusFilter(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "", true
	}
	seen := map[string]bool{}
	var kept []string
	for _, v := range strings.Split(raw, ",") {
		v = strings.TrimSpace(v)
		values := []string{v}
		if id, ok := strings.CutPrefix(v, runGroupFilterPrefix); ok {
			values = runStatusGroups[id]
		}
		for _, s := range values {
			if knownPatchRunStatuses[s] && !seen[s] {
				seen[s] = true
				kept = append(kept, s)
			}
		}
	}
	return strings.Join(kept, ","), len(kept) > 0
}

func runFailure(status string, cause, evidence, errMsg *string, output string) map[string]interface{} {
	var c, e string
	if cause != nil && *cause != "" && patchfailure.Applies(status) {
		c, e = *cause, stringPtrValue(evidence)
	} else {
		c, e = patchfailure.Classify(status, stringPtrValue(errMsg), output)
	}
	return failureView(c, e)
}

// listRunFailure never reads the log: a failed run with no stored cause yet shows only a cause its error message names.
func listRunFailure(status string, cause, evidence, errMsg *string) map[string]interface{} {
	if cause != nil && *cause != "" && patchfailure.Applies(status) {
		return failureView(*cause, stringPtrValue(evidence))
	}
	c, e := patchfailure.Classify(status, stringPtrValue(errMsg), "")
	if status == "failed" && c == patchfailure.Unknown {
		return nil
	}
	return failureView(c, e)
}

func failureView(c, e string) map[string]interface{} {
	if c == "" {
		return nil
	}
	var ev *string
	if e != "" {
		ev = &e
	}
	return map[string]interface{}{"cause": c, "evidence": ev}
}

func cleanDeclineReason(s string) string {
	return cleanRebootReason(strings.Join(strings.Fields(s), " "))
}

func setDeclineFields(m map[string]interface{}, username *string, at pgtype.Timestamp, reason *string) {
	m["declined_by_username"] = username
	m["declined_at"] = pgTimeToISO(at)
	m["decline_reason"] = reason
}

// approvalView answers, for one request, whether its caller could approve each run it shows.
type approvalView struct {
	h         *PatchingHandler
	userID    string
	canManage bool
	canReboot bool
	// policies is set for client users, whose connection has no policies.
	policies *database.DB
	must     map[string]mustDiffer
}

type mustDiffer struct {
	on  bool
	err error
}

func (h *PatchingHandler) roleHas(r *http.Request, perm string) bool {
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if h.permissions == nil || role == "" {
		return false
	}
	p, err := h.permissions.GetByRole(r.Context(), role)
	if err != nil {
		h.log.Warn("patching: role permissions lookup failed", "role", role, "error", err)
		return false
	}
	return p != nil && middleware.HasPermission(p, perm)
}

func (h *PatchingHandler) newApprovalView(r *http.Request) *approvalView {
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	return &approvalView{h: h, userID: userID, canManage: h.roleHas(r, "can_manage_patching"),
		canReboot: !clientscope.IsClient(r.Context()) || h.roleHas(r, "can_reboot_hosts"), policies: clientscope.Normal(r.Context()), must: map[string]mustDiffer{}}
}

type batchApprovalPolicies interface {
	ApproverMustDifferFor(ctx context.Context, hostIDs []string) (map[string]bool, error)
}

// prefetch resolves approval.approver_must_differ for the hosts of the awaiting runs in one batch.
func (v *approvalView) prefetch(ctx context.Context, runs []*db.GetPatchRunByIDRow) {
	b, ok := v.h.policies.(batchApprovalPolicies)
	if !ok {
		return
	}
	ctx = v.policyContext(ctx)
	var ids []string
	for _, run := range runs {
		pinned := run.ApprovalRequiredByPolicy != nil && *run.ApprovalRequiredByPolicy
		if _, seen := v.must[run.HostID]; awaitingApprovalStatuses[run.Status] && !pinned && !seen {
			v.must[run.HostID] = mustDiffer{}
			ids = append(ids, run.HostID)
		}
	}
	if len(ids) == 0 {
		return
	}
	got, err := b.ApproverMustDifferFor(ctx, ids)
	for _, id := range ids {
		on, ok := got[id]
		if err == nil && !ok {
			delete(v.must, id)
			continue
		}
		v.must[id] = mustDiffer{on: on, err: err}
	}
}

func (v *approvalView) policyContext(ctx context.Context) context.Context {
	if v.policies == nil {
		return ctx
	}
	return hostctx.WithDB(ctx, v.policies)
}

func (v *approvalView) mustNow(ctx context.Context, hostID string) (bool, error) {
	if m, ok := v.must[hostID]; ok {
		return m.on, m.err
	}
	on, err := v.h.approverMustDiffer(v.policyContext(ctx), hostID)
	v.must[hostID] = mustDiffer{on: on, err: err}
	return on, err
}

// forRun says whether the caller can approve run. own only counts for client users, who are not shown every requester.
func (v *approvalView) forRun(ctx context.Context, run *db.GetPatchRunByIDRow, own bool) map[string]interface{} {
	if !awaitingApprovalStatuses[run.Status] {
		return nil
	}
	outcome, err := v.h.fourEyesWith(ctx, run, v.userID, v.mustNow)
	if err != nil {
		v.h.log.Error("patching: could not resolve the host policy for an approval check", "patch_run_id", run.ID, "error", err)
	}
	if own && outcome == fourEyesNoRequester {
		outcome = fourEyesPassed
	}
	var reason interface{}
	switch {
	case !v.canManage:
		reason = "no_permission"
	case run.DispatchDeadline.Valid && time.Now().After(run.DispatchDeadline.Time):
		reason = "window_closed"
	case err != nil:
		reason = "unknown"
	case v.policies != nil && !own:
		reason = notYourRun
	case outcome == fourEyesRefused:
		reason = "approver_is_requester"
	case v.policies != nil && outcome == fourEyesPassed:
		reason = staffApprovalRequired
	case !v.canReboot && run.RebootPolicy != "" && run.RebootPolicy != store.RebootPolicyNever:
		reason = "reboot_permission_required"
	}
	return map[string]interface{}{
		"can_approve":            reason == nil,
		"reason":                 reason,
		"second_person_required": err == nil && (outcome == fourEyesRefused || outcome == fourEyesPassed),
	}
}

func listRowApprovalSubject(r db.ListPatchRunsRow) *db.GetPatchRunByIDRow {
	return &db.GetPatchRunByIDRow{
		ID:                        r.ID,
		HostID:                    r.HostID,
		Status:                    r.Status,
		DispatchDeadline:          r.DispatchDeadline,
		ApprovalRequiredByPolicy:  r.ApprovalRequiredByPolicy,
		TriggeredByUserID:         r.TriggeredByUserID,
		RequestedByUserIDSnapshot: r.RequestedByUserIDSnapshot,
		RebootPolicy:              r.RebootPolicy,
	}
}

func runHostName(run *db.GetPatchRunByIDRow) string {
	if run.HostFriendlyName != nil && *run.HostFriendlyName != "" {
		return *run.HostFriendlyName
	}
	if run.HostHostname != nil {
		return *run.HostHostname
	}
	return ""
}

const needsYouFailedWindow = 24 * time.Hour

// RunsNeedingYou returns GET /patching/runs/needs-you: how many runs waiting for approval the caller can
// approve, and how many runs failed in the last 24 hours.
func (h *PatchingHandler) RunsNeedingYou(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	userID, _ := ctx.Value(middleware.UserIDKey).(string)
	now := time.Now()
	c, err := h.patchRuns.RunsThatNeedYou(ctx, userID, now, now.Add(-needsYouFailedWindow))
	if err != nil {
		h.log.Error("patching: runs that need you error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch runs"})
		return
	}
	approve := 0
	if v := h.newApprovalView(r); v.canManage {
		approve = c.AwaitingFromOthers
		own := make([]*db.GetPatchRunByIDRow, len(c.OwnHostIDs))
		for i, hostID := range c.OwnHostIDs {
			own[i] = &db.GetPatchRunByIDRow{HostID: hostID, Status: "pending_approval"}
		}
		v.prefetch(ctx, own)
		for _, run := range own {
			must, err := v.mustNow(ctx, run.HostID)
			if err != nil {
				h.log.Error("patching: could not resolve the host policy for an approval check", "host_id", run.HostID, "error", err)
				continue
			}
			if !must {
				approve++
			}
		}
	}
	JSON(w, http.StatusOK, map[string]int{"approve": approve, "failed": c.FailedRecent})
}

// DeclineRun handles POST /patching/runs/:id/decline.
func (h *PatchingHandler) DeclineRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	reason := cleanDeclineReason(body.Reason)
	if reason == "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Give a reason for declining this run", "code": "reason_required"})
		return
	}
	if utf8.RuneCountInString(reason) > maxDeclineReasonRunes {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "The reason must be 500 characters or fewer", "code": "reason_too_long"})
		return
	}
	run, err := h.patchRuns.GetByID(r.Context(), id)
	if err != nil {
		h.log.Error("patching: get run for decline error", "patch_run_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return
	}
	if run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	userID := requestUserID(r)
	meta := map[string]any{"patch_run_id": id, "host_id": run.HostID, "patch_type": run.PatchType, "reason": reason,
		"requested_by": runRequester(run), "requested_by_username": run.RequestedByUsernameSnapshot}
	entry := newAuditEntry(r, auditEventPatchRunDeclined, stringPtrValue(userID), "", true, meta)
	declined, err := h.patchRuns.Decline(r.Context(), id, userID, reason, &entry)
	if errors.Is(err, clientscope.ErrAccessChanged) {
		writeRunRequestError(w, accessChanged())
		return
	}
	if errors.Is(err, store.ErrRunNotAwaitingApproval) {
		JSON(w, http.StatusConflict, map[string]string{"error": "This run is no longer waiting for approval", "code": "not_awaiting_approval"})
		return
	}
	if err != nil {
		h.log.Error("patching: decline run error", "patch_run_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to decline patch run"})
		return
	}
	if h.queueInspector != nil {
		_ = h.queueInspector.DeleteTask(queue.QueuePatching, patchRunJobIDPrefix+id)
		for _, retryID := range queue.RunPatchRetryTaskIDs(id) {
			_ = h.queueInspector.DeleteTask(queue.QueuePatching, retryID)
		}
	}
	h.notifyDeclined(r, run, declined.PreviousStatus, declined.DeclinedByUsername, reason)
	JSON(w, http.StatusOK, map[string]interface{}{"message": "Run declined", "patch_run_id": id, "status": "declined"})
}

func (h *PatchingHandler) notifyDeclined(r *http.Request, run *db.GetPatchRunByIDRow, previous, by, reason string) {
	if h.notify == nil {
		return
	}
	d := hostctx.DBFromContext(r.Context())
	if d == nil {
		return
	}
	if by == "" {
		by = "an unknown user"
	}
	hostName := runHostName(run)
	h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
		Type:          "patch_run_cancelled",
		Severity:      alerts.ResolveSeverity(r.Context(), d, "patch_run_cancelled", "informational"),
		Title:         fmt.Sprintf("Patch Run Declined - %s", hostName),
		Message:       fmt.Sprintf("Patch run for %s was declined by %s: %s", hostName, by, reason),
		ReferenceType: "patch_run",
		ReferenceID:   run.ID,
		Metadata: map[string]interface{}{
			"host_id":         run.HostID,
			"host_name":       hostName,
			"patch_type":      run.PatchType,
			"previous_status": previous,
			"declined":        true,
			"reason":          reason,
		},
	})
}

// RetryRun handles POST /patching/runs/:id/retry: a new run with the failed run's parameters, requested by the caller.
func (h *PatchingHandler) RetryRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	out := h.retryRun(w, r, id)
	if out == nil {
		return
	}
	resp := triggerResponse(out, false)
	h.addSnapshotWarning(r.Context(), resp, out.NotReady)
	resp["retry_of"] = id
	JSON(w, http.StatusOK, resp)
}

// retryRun creates the run that retries run id. It answers a refusal itself and then returns nil.
func (h *PatchingHandler) retryRun(w http.ResponseWriter, r *http.Request, id string) *triggerOutcome {
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return nil
	}
	src, err := h.patchRuns.GetByID(r.Context(), id)
	if err != nil {
		h.log.Error("patching: get run for retry error", "patch_run_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return nil
	}
	if src == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return nil
	}
	if src.DryRun {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "A dry run cannot be retried as a patch run; start a new dry run instead", "code": "use_retry_validation"})
		return nil
	}
	if !store.IsRetryableRunStatus(src.Status) {
		writeRunRequestError(w, notRetryable())
		return nil
	}
	if src.RetriedAsRunID != nil {
		writeRunRequestError(w, alreadyRetried(src.RetriedAsRunID))
		return nil
	}
	if _, _, fromPolicy := policyRunTiming(src.PolicySnapshot); fromPolicy {
		JSON(w, http.StatusConflict, map[string]string{
			"error": "This run was started by a host policy or rollout, which starts its next run itself. Start a new run from the host if you need one now",
			"code":  "policy_run",
		})
		return nil
	}
	var opts struct {
		ScheduleOverride string `json:"schedule_override"`
	}
	if r.Body != nil && refusedBody(w, decodeJSON(r, &opts)) {
		return nil
	}
	body, e := retryTriggerBody(src)
	if e != nil {
		writeRunRequestError(w, e)
		return nil
	}
	body.ScheduleOverride = opts.ScheduleOverride
	body.retryOf = &src.ID
	if e := body.validate(); e != nil {
		writeRunRequestError(w, e)
		return nil
	}
	if e := h.rebootPolicyRefusal(r, body.RebootPolicy); e != nil {
		writeRunRequestError(w, e)
		return nil
	}
	host, ok := loadHost(w, r, h.hosts, src.HostID)
	if !ok {
		return nil
	}
	if store.IsWindowsOSType(host.OSType) && body.PatchType == "patch_package" {
		left, err := h.stillPendingWindowsNames(r.Context(), host.ID, host.AgentVersion, body.PackageNames)
		if err != nil {
			h.log.Error("patching: resolve windows targets for retry error", "patch_run_id", id, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to resolve patch targets"})
			return nil
		}
		if len(left) == 0 {
			JSON(w, http.StatusConflict, map[string]string{"error": "Nothing is left to install: every update in this run is already installed", "code": "nothing_to_install"})
			return nil
		}
		body.PackageNames, body.PackageName = left, ""
	}
	out, e := h.createTriggeredRun(r, host, body, nil, 0)
	if e != nil {
		if code, _ := e.Body["code"].(string); code == alreadyRetriedCode {
			if again, err := h.patchRuns.GetByID(r.Context(), id); err == nil && again != nil {
				e = alreadyRetried(again.RetriedAsRunID)
			}
		}
		writeRunRequestError(w, e)
		return nil
	}
	if h.audit != nil {
		meta := map[string]any{"source_run_id": id, "patch_run_id": out.PatchRunID, "host_id": src.HostID, "patch_type": src.PatchType}
		if err := h.audit.Record(context.WithoutCancel(r.Context()), newAuditEntry(r, auditEventPatchRunRetried, stringPtrValue(requestUserID(r)), "", true, meta)); err != nil {
			h.log.Warn("patching: retry audit write failed", "patch_run_id", out.PatchRunID, "error", err)
		}
	}
	return out
}

// stillPendingWindowsNames drops the updates a failed run already installed, which no longer resolve as pending.
func (h *PatchingHandler) stillPendingWindowsNames(ctx context.Context, hostID string, agentVersion *string, names []string) ([]string, error) {
	rows, err := h.patchRuns.ResolveWindowsPatchTargets(ctx, hostID, names)
	if err != nil {
		return nil, err
	}
	_, rejects := classifyWindowsTargets(names, rows, agentVersion)
	gone := map[string]bool{}
	for _, rj := range rejects {
		if rj.Reason == rejectNotPending {
			gone[rj.Name] = true
		}
	}
	left := make([]string, 0, len(names))
	for _, n := range names {
		if !gone[n] {
			left = append(left, n)
		}
	}
	return left, nil
}

const alreadyRetriedCode = "already_retried"

func dryRunNotUsable() *runRequestError {
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{
		"error": "Only a dry run of this host that has passed and was not used yet can be used. Start a new dry run", "code": "dry_run_not_usable",
	}}
}

func notRetryable() *runRequestError {
	return &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{
		"error": "Only a failed, timed out, disconnected or cancelled run can be retried", "code": "not_retryable",
	}}
}

func alreadyRetried(runID *string) *runRequestError {
	body := map[string]interface{}{"error": "This run has already been retried", "code": alreadyRetriedCode}
	if runID != nil {
		body["patch_run_id"] = *runID
	}
	return &runRequestError{Status: http.StatusConflict, Body: body}
}

func retryTriggerBody(src *db.GetPatchRunByIDRow) (*triggerBody, *runRequestError) {
	body := &triggerBody{HostID: src.HostID, PatchType: src.PatchType, RebootPolicy: src.RebootPolicy}
	if src.PackageName != nil {
		body.PackageName = *src.PackageName
	}
	if len(src.PackageNames) > 0 {
		if err := json.Unmarshal(src.PackageNames, &body.PackageNames); err != nil {
			return nil, serverRunError("Failed to read package list for run")
		}
	}
	if src.WindowsIncludeUpdates != nil || src.WindowsIncludeApps != nil {
		body.WindowsScope = &windowsScope{Updates: src.WindowsIncludeUpdates, Apps: src.WindowsIncludeApps}
	}
	if len(src.MacosScope) > 0 {
		var scope macOSScope
		if err := json.Unmarshal(src.MacosScope, &scope); err != nil {
			return nil, serverRunError("Failed to read the run's macOS scope")
		}
		body.MacOSScope = &scope
	}
	return body, nil
}

// Preflight returns GET /patching/preflight?host_id=: what a patch run on the host would do and whether the caller can start one.
func (h *PatchingHandler) Preflight(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	hostID := r.URL.Query().Get("host_id")
	if !isValidPatchUUID(hostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Valid host_id is required"})
		return
	}
	host, ok := loadHost(w, r, h.hosts, hostID)
	if !ok {
		return
	}
	stats, err := h.hosts.PackageStats(ctx, hostID)
	if err != nil {
		h.log.Error("patching: preflight package stats error", "host_id", hostID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load the host's updates"})
		return
	}
	active, err := h.patchRuns.ActiveRunForHost(ctx, hostID)
	if err != nil {
		h.log.Error("patching: preflight active run error", "host_id", hostID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load the host's patch runs"})
		return
	}
	eff := &policy.Effective{}
	if h.policies != nil {
		e, err := h.policies.ForHost(ctx, hostID)
		switch {
		case errors.Is(err, policy.ErrHostNotFound):
		case err != nil:
			h.log.Error("patching: preflight policy error", "host_id", hostID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": policyLoadFailed})
			return
		default:
			eff = e
		}
	}

	timing := h.manualRunTimingFrom(ctx, hostID, eff)
	schedule := map[string]interface{}{"run_at": timing.startISO(), "delayed": time.Until(timing.runAt) > 0, "timing_error": timing.problemPtr(),
		"policy_id": timing.policyID, "policy_name": timing.displayName(), "patch_delay_type": timing.schedule.PatchDelayType, "timing_source": shownSource(timing.source, apiscope.Groups(ctx))}

	rebootDefault := eff.Reboot.RebootPolicy
	if rebootDefault == "" {
		rebootDefault = store.RebootPolicyNever
	}
	var rebootSource, approvalPolicy *string
	if src := eff.Sources["reboot.reboot_policy"]; src.PolicyName != "" {
		rebootSource = &src.PolicyName
	}
	var hostAllows *bool
	if allowed, ok := eff.HostLocks["allow_reboot"]; ok {
		hostAllows = &allowed
	}
	approvalRequired := requestUserID(r) != nil && eff.Approval.ApproverMustDiffer
	if src := eff.Sources["approval.approver_must_differ"]; approvalRequired && src.PolicyName != "" {
		approvalPolicy = &src.PolicyName
	}
	canManage := h.roleHas(r, "can_manage_patching")
	var othersWithoutReboot, othersWithReboot *bool
	if by := requestUserID(r); by != nil && canManage {
		without, with, err := h.patchRuns.OtherApprovers(ctx, *by)
		if err != nil {
			h.log.Warn("patching: preflight could not check who else can approve", "host_id", hostID, "error", err)
		} else {
			othersWithoutReboot, othersWithReboot = &without, &with
		}
	}

	var activeRun, blocked interface{}
	if active != nil {
		activeRun = map[string]string{"id": active.ID, "status": active.Status}
	}
	switch licence := patchLicenceRefusalError(ctx, host); {
	case !canManage:
		blocked = map[string]string{"code": "no_permission", "message": "Your role cannot start patch runs"}
	case licence != nil:
		msg, _ := licence.Body["error"].(string)
		blocked = map[string]string{"code": "licence", "message": msg}
	case active != nil:
		blocked = map[string]string{"code": "active_run", "message": activePatchRunMessage}
	}

	hostName := host.FriendlyName
	if hostName == "" && host.Hostname != nil {
		hostName = *host.Hostname
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"host_id":          hostID,
		"host_name":        hostName,
		"os_type":          host.OSType,
		"agent_connected":  agentConnectedState(ctx, h.registry, host.ApiID),
		"pending_updates":  stats.Outdated,
		"security_updates": stats.Security,
		"active_run":       activeRun,
		"schedule":         schedule,
		"reboot": map[string]interface{}{
			"default_policy":     rebootDefault,
			"source_policy_name": rebootSource,
			"can_reboot":         h.roleHas(r, "can_reboot_hosts"),
			"host_allows":        hostAllows,
		},
		"approval": map[string]interface{}{"required": approvalRequired, "policy_name": approvalPolicy,
			"others_can_approve": othersWithoutReboot, "others_can_approve_reboot": othersWithReboot},
		"can_patch": blocked == nil,
		"blocked":   blocked,
	})
}
