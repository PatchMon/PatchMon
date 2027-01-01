package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	"github.com/PatchMon/PatchMon/server-source-code/internal/config"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

const patchRunJobIDPrefix = "patch-run-"

var packageNameRegex = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._+\-]*$`)

var aptArchRegex = regexp.MustCompile(`^[a-z0-9]+(?:\-[a-z0-9]+)*$`)

// deletablePatchRunStatuses are statuses where the run can be deleted (not yet executed or cancelled).
var deletablePatchRunStatuses = map[string]bool{
	"queued":             true,
	"pending_validation": true,
	"pending_approval":   true,
	"validated":          true,
	"approved":           true,
	"scheduled":          true,
}

const activePatchRunMessage = "A patch run is already queued or in progress on this host. Wait for it to finish, or cancel it, before starting another."

const activeRunCode = "active_run"

// PatchingHandler handles patching endpoints.
type PatchingHandler struct {
	patchRuns      *store.PatchRunsStore
	patchPolicies  *store.PatchPoliciesStore
	assignments    *store.PatchPolicyAssignmentsStore
	exclusions     *store.PatchPolicyExclusionsStore
	hosts          *store.HostsStore
	settings       *store.SettingsStore
	cfg            *config.Config
	queueClient    *asynq.Client
	queueInspector *asynq.Inspector
	notify         *notifications.Emitter
	log            *slog.Logger

	// Optional collaborators for live patch-run streaming.
	// Populated via SetStreamDependencies after construction so existing
	// call-sites don't need to thread these values immediately.
	hub         *patchstream.Hub
	registry    *agentregistry.Registry
	reboots     *HostRebootsHandler
	permissions *store.PermissionsStore
	audit       *store.AuditLogsStore
	policies    effectivePolicies
	readiness   *GuestReadiness
	onRunEnd    func(ctx context.Context, hostID, apiID string)

	outputStreams  *TerminalConns
	streamSessions *store.SessionsStore
}

// WithRunEndHook runs fn once an agent has reported the end of a run and any reboot after it is recorded; it must not block.
func (h *PatchingHandler) WithRunEndHook(fn func(ctx context.Context, hostID, apiID string)) *PatchingHandler {
	h.onRunEnd = fn
	return h
}

type effectivePolicies interface {
	ForHost(ctx context.Context, hostID string) (*policy.Effective, error)
}

// WithPolicies lets ApproveRun apply the run's host policy's approval settings.
func (h *PatchingHandler) WithPolicies(p effectivePolicies) *PatchingHandler {
	h.policies = p
	return h
}

// Four-eyes outcomes recorded on patch_run_approved.
const (
	fourEyesNotRequired = "not_required"
	fourEyesNoRequester = "no_human_requester"
	fourEyesPassed      = "passed"
	fourEyesRefused     = "refused"
	// fourEyesApprovalRequired is returned on a trigger the policy turned into a run awaiting approval.
	fourEyesApprovalRequired = "approval_required"

	approvalRuleChangedCode    = "approval_rule_changed"
	approvalRuleChangedMessage = "The host's approval policy changed while this was being processed; try again"
)

// approverMustDiffer reads approval.approver_must_differ for hostID in the request's context.
func (h *PatchingHandler) approverMustDiffer(ctx context.Context, hostID string) (bool, error) {
	if h.policies == nil {
		return false, nil
	}
	eff, err := h.policies.ForHost(ctx, hostID)
	if errors.Is(err, policy.ErrHostNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return eff.Approval.ApproverMustDiffer, nil
}

// approverMustDifferOn is approverMustDiffer read through q, the transaction a run is being written in.
func (h *PatchingHandler) approverMustDifferOn(ctx context.Context, q *db.Queries, hostID string) (bool, error) {
	if h.policies == nil {
		return false, nil
	}
	p := h.policies
	if _, ok := p.(*policy.Resolver); ok {
		p = policy.NewResolver(store.PoliciesStoreOn(q))
	}
	eff, err := p.ForHost(ctx, hostID)
	if errors.Is(err, policy.ErrHostNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return eff.Approval.ApproverMustDiffer, nil
}

// fourEyesPolicy is the policy that sets approval.approver_must_differ for hostID now, or nil.
func (h *PatchingHandler) fourEyesPolicy(ctx context.Context, hostID string) (*string, *string) {
	if h.policies == nil {
		return nil, nil
	}
	eff, err := h.policies.ForHost(ctx, hostID)
	if err != nil {
		return nil, nil
	}
	src := eff.Sources["approval.approver_must_differ"]
	if src.PolicyID == "" {
		return nil, nil
	}
	return &src.PolicyID, &src.PolicyName
}

// withFourEyesPolicy records which policy asks for four-eyes at approval time.
func (h *PatchingHandler) withFourEyesPolicy(ctx context.Context, hostID, outcome string, meta map[string]any) {
	if outcome == fourEyesNotRequired {
		return
	}
	id, name := h.fourEyesPolicy(ctx, hostID)
	if id == nil {
		return
	}
	meta["four_eyes_policy_id"], meta["four_eyes_policy_name"] = *id, *name
}

// runPolicyID is the host policy recorded on the run, else its legacy patch policy, or nil.
func runPolicyID(run *db.GetPatchRunByIDRow) *string {
	var snap struct {
		PolicyID string `json:"policy_id"`
	}
	if len(run.PolicySnapshot) > 0 && json.Unmarshal(run.PolicySnapshot, &snap) == nil && snap.PolicyID != "" {
		return &snap.PolicyID
	}
	return run.PolicyID
}

// runRequester is who asked for the run: the live column, else the snapshot taken when it was created.
func runRequester(run *db.GetPatchRunByIDRow) *string {
	if run.TriggeredByUserID != nil && *run.TriggeredByUserID != "" {
		return run.TriggeredByUserID
	}
	if run.RequestedByUserIDSnapshot != nil && *run.RequestedByUserIDSnapshot != "" {
		return run.RequestedByUserIDSnapshot
	}
	return nil
}

// fourEyes checks approval.approver_must_differ: pinned on the run when it was created, or set now for its
// host in the request's context. A run nobody requested (the scheduler, a ring) can be approved by anyone.
func (h *PatchingHandler) fourEyes(ctx context.Context, run *db.GetPatchRunByIDRow, approver string) (string, error) {
	return h.fourEyesWith(ctx, run, approver, h.approverMustDiffer)
}

func (h *PatchingHandler) fourEyesWith(ctx context.Context, run *db.GetPatchRunByIDRow, approver string, mustNow func(context.Context, string) (bool, error)) (string, error) {
	required := run.ApprovalRequiredByPolicy != nil && *run.ApprovalRequiredByPolicy
	if !required {
		now, err := mustNow(ctx, run.HostID)
		if err != nil {
			return "", err
		}
		required = now
	}
	requester := runRequester(run)
	switch {
	case !required:
		return fourEyesNotRequired, nil
	case requester == nil:
		return fourEyesNoRequester, nil
	case *requester == approver:
		return fourEyesRefused, nil
	}
	return fourEyesPassed, nil
}

// selfApprovedReason is recorded when a run asked to wait for approval had no one else who could approve it.
const selfApprovedReason = "only_approver"

// onlyApprover reports whether no active user other than userID could approve a run with rebootPolicy.
func (h *PatchingHandler) onlyApprover(ctx context.Context, userID, rebootPolicy string) (bool, error) {
	withoutReboot, withReboot, err := h.patchRuns.OtherApprovers(ctx, userID)
	if err != nil {
		return false, err
	}
	if rebootPolicy == "" || rebootPolicy == store.RebootPolicyNever {
		return !withoutReboot, nil
	}
	return !withReboot, nil
}

// WithAudit records every approval in the audit log.
func (h *PatchingHandler) WithAudit(a *store.AuditLogsStore) *PatchingHandler {
	h.audit = a
	return h
}

const auditEventPatchRunApproved = "patch_run_approved"

// WithPermissions lets the handler check can_reboot_hosts for a reboot_policy other than never.
func (h *PatchingHandler) WithPermissions(p *store.PermissionsStore) *PatchingHandler {
	h.permissions = p
	return h
}

// rebootPolicyRefusal requires can_reboot_hosts for any reboot_policy that can reboot the host.
func (h *PatchingHandler) rebootPolicyRefusal(r *http.Request, policy string) *runRequestError {
	if policy == "" || policy == store.RebootPolicyNever {
		return nil
	}
	role, _ := r.Context().Value(middleware.UserRoleKey).(string)
	if h.permissions != nil && role != "" {
		if p, err := h.permissions.GetByRole(r.Context(), role); err == nil && p != nil && middleware.HasPermission(p, "can_reboot_hosts") {
			return nil
		}
	}
	return &runRequestError{Status: http.StatusForbidden, Body: map[string]interface{}{
		"error": "Rebooting after patching needs the can_reboot_hosts permission",
		"code":  "reboot_permission_required",
	}}
}

// WithReboots lets successful runs queue the reboot their reboot_policy asks for.
func (h *PatchingHandler) WithReboots(r *HostRebootsHandler) *PatchingHandler {
	h.reboots = r
	return h
}

// NewPatchingHandler creates a new patching handler.
func NewPatchingHandler(
	patchRuns *store.PatchRunsStore,
	patchPolicies *store.PatchPoliciesStore,
	assignments *store.PatchPolicyAssignmentsStore,
	exclusions *store.PatchPolicyExclusionsStore,
	hosts *store.HostsStore,
	settings *store.SettingsStore,
	cfg *config.Config,
	queueClient *asynq.Client,
	queueInspector *asynq.Inspector,
	notify *notifications.Emitter,
	log *slog.Logger,
) *PatchingHandler {
	if log == nil {
		log = slog.Default()
	}
	return &PatchingHandler{
		patchRuns:      patchRuns,
		patchPolicies:  patchPolicies,
		assignments:    assignments,
		exclusions:     exclusions,
		hosts:          hosts,
		settings:       settings,
		cfg:            cfg,
		queueClient:    queueClient,
		queueInspector: queueInspector,
		notify:         notify,
		log:            log,
	}
}

// resolveOrgTimezone returns the IANA timezone name resolved for the current
// request context. It prefers TZ / TIMEZONE env vars, then the org-wide
// settings row, then the config default. On settings-load failure it falls
// back to env+config so a transient DB hiccup never silently parks a fixed-time
// policy in the wrong zone.
func (h *PatchingHandler) resolveOrgTimezone(ctx context.Context) string {
	return orgTimezone(ctx, h.settings, h.cfg, h.log)
}

func orgTimezone(ctx context.Context, settings *store.SettingsStore, cfg *config.Config, log *slog.Logger) string {
	if settings == nil {
		return config.ResolveTimezone(nil, ContextConfig(ctx, cfg))
	}
	s, err := settings.GetFirst(ctx)
	if err != nil || s == nil {
		if err != nil && log != nil {
			log.Warn("resolve org timezone settings load failed", "error", err)
		}
		return config.ResolveTimezone(nil, ContextConfig(ctx, cfg))
	}
	return config.ResolveTimezone(s.Timezone, ContextConfig(ctx, cfg))
}

func isValidPatchUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}

func isValidPackageName(s string) bool {
	return len(s) > 0 && len(s) <= 256 && packageNameRegex.MatchString(s) && !strings.HasSuffix(s, "-")
}

// isValidAptPackageName also accepts a Debian multiarch qualifier such as libssl3:i386.
func isValidAptPackageName(s string) bool {
	base, arch, qualified := strings.Cut(s, ":")
	if !qualified {
		return isValidPackageName(s)
	}
	return len(s) <= 256 && aptArchRegex.MatchString(arch) && isValidPackageName(base)
}

// authenticateAgent resolves the host behind X-API-ID / X-API-KEY, writing the failure when it cannot.
func (h *PatchingHandler) authenticateAgent(w http.ResponseWriter, r *http.Request) (*models.Host, bool) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API ID and Key required"})
		return nil, false
	}
	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return nil, false
	}
	return host, true
}

// agentRunFromRequest loads the run named in the URL and checks it belongs to the calling host.
func (h *PatchingHandler) agentRunFromRequest(w http.ResponseWriter, r *http.Request, host *models.Host) (*db.GetPatchRunByIDRow, bool) {
	patchRunID := chi.URLParam(r, "id")
	if !isValidPatchUUID(patchRunID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid patch run ID"})
		return nil, false
	}
	run, err := h.patchRuns.GetByID(r.Context(), patchRunID)
	if err != nil {
		if h.log != nil {
			h.log.Error("agent patch run lookup failed", "patch_run_id", patchRunID, "error", err)
		}
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return nil, false
	}
	if run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return nil, false
	}
	if run.HostID != host.ID {
		JSON(w, http.StatusForbidden, map[string]string{"error": "Patch run does not belong to this host"})
		return nil, false
	}
	return run, true
}

type patchOutputReq struct {
	Stage          string                  `json:"stage"`
	Output         string                  `json:"output"`
	ErrorMessage   string                  `json:"error_message"`
	RebootRequired *bool                   `json:"reboot_required"`
	Items          []store.AgentItemReport `json:"items"`
}

type patchItemsReq struct {
	Items []store.AgentItemReport `json:"items"`
}

// ServePatchOutput handles POST /patching/runs/:id/output (agent-facing, API key auth).
func (h *PatchingHandler) ServePatchOutput(w http.ResponseWriter, r *http.Request) {
	host, ok := h.authenticateAgent(w, r)
	if !ok {
		return
	}

	var body patchOutputReq
	done, err := decodeInLane(r, patchLane, patchOutputShape, &body)
	defer done()
	if err != nil {
		status, message := agentBodyRefusal(w, err)
		JSON(w, status, map[string]string{"error": message})
		return
	}

	if body.Stage == "progress" {
		body.Output = store.CutText(body.Output, store.MaxLiveOutput)
	}

	run, ok := h.agentRunFromRequest(w, r, host)
	if !ok {
		return
	}
	patchRunID := run.ID
	if len(body.Items) > 0 && isAgentFinalStage(body.Stage) {
		h.recordFinalItems(r.Context(), run, host.ID, body.Stage, body.Items)
	}

	var ended, startApplied bool
	if body.Stage == "started" {
		startApplied, err = h.patchRuns.MarkStarted(r.Context(), patchRunID)
	} else {
		ended, err = h.patchRuns.UpdateOutput(r.Context(), patchRunID, host.OSType, body.Stage, body.Output, body.ErrorMessage)
		startApplied = err == nil
	}
	switch {
	case errors.Is(err, store.ErrHostHasActivePatchRun):
		h.log.Warn("patching: started report ignored, another patch run is active on this host", "patch_run_id", patchRunID)
		err = nil
	case errors.Is(err, store.ErrPolicyClaimLost):
		h.log.Warn("patching: report ignored, a newer run of the same rollout exists for this host", "patch_run_id", patchRunID, "stage", body.Stage)
		err = nil
	}
	if err != nil {
		h.log.Error("patching: failed to update output", "patch_run_id", patchRunID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save patch output"})
		return
	}
	if isAgentFinalStage(body.Stage) {
		if err := h.patchRuns.MarkEndedByAgent(r.Context(), patchRunID); err != nil {
			h.log.Error("patching: failed to record that the agent ended the run", "patch_run_id", patchRunID, "error", err)
		}
	}

	cutOff := body.Stage == store.StageInterrupted
	if cutOff {
		body.Stage = "failed"
	}

	// Fan-out to any live subscribers on the in-process hub. Agent-facing
	// stages translate into three kinds of events for the browser:
	//   started /     -> started   (run has begun on the agent)
	//   running
	//   progress      -> chunk     (line-buffered live stdout/stderr)
	//   completed /   -> done      (terminal state; client closes the WS)
	//   failed /
	//   cancelled /
	//   validated /
	//   dry_run_completed
	//
	// Everything else (e.g. scheduled / queued / pending_validation) is
	// written by the server itself, not by the agent, so we don't emit here.
	if h.hub != nil && (ended || !cutOff) {
		switch body.Stage {
		case "started", "running":
			if startApplied {
				h.hub.Publish(patchstream.Event{
					Type:       patchstream.EventStarted,
					PatchRunID: patchRunID,
					Stage:      body.Stage,
				})
			}
		case "progress":
			if body.Output != "" {
				h.hub.Publish(patchstream.Event{
					Type:       patchstream.EventChunk,
					PatchRunID: patchRunID,
					Stage:      body.Stage,
					Chunk:      body.Output,
				})
			}
		case "completed", "failed", "cancelled", "validated", "dry_run_completed":
			h.hub.Publish(patchstream.Event{
				Type:         patchstream.EventDone,
				PatchRunID:   patchRunID,
				Stage:        body.Stage,
				ErrorMessage: body.ErrorMessage,
			})
		}
	}
	rebootRequired := run.RebootRequired != nil && *run.RebootRequired
	verdictPending := false
	if ended && !cutOff && !run.DryRun && run.RebootRequired == nil {
		required := body.RebootRequired
		if store.IsWindowsOSType(host.OSType) && (required == nil || !*required) {
			need, err := h.patchRuns.ItemsNeedReboot(r.Context(), run.ID)
			if err != nil {
				h.log.Error("patching: failed to read run items for reboot state", "patch_run_id", run.ID, "error", err)
			} else if need {
				required = &need
			}
		}
		switch {
		case required != nil:
		case verdictFromPostPatchReport(body.Stage, run.RebootPolicy, host.OSType):
			verdictPending = true
		default:
			required = new(bool)
		}
		if required != nil {
			h.recordRunRebootRequired(r.Context(), host, run.ID, *required)
			rebootRequired = *required
		}
	}
	if ended && body.Stage == "completed" && !run.DryRun {
		if err := h.hosts.SetAwaitingPostPatchReport(r.Context(), run.HostID, &patchRunID); err != nil {
			h.log.Error("patching: failed to set awaiting post-patch report", "host_id", run.HostID, "patch_run_id", patchRunID, "error", err)
		}
		if !verdictPending {
			h.reboots.AfterPatchRun(r.Context(), hostFromRequest(r), host, run.ID, run.RebootPolicy, rebootRequired, run.PolicySnapshot)
		}
	}
	if h.onRunEnd != nil && isAgentFinalStage(body.Stage) && !verdictPending {
		h.onRunEnd(r.Context(), host.ID, host.ApiID)
	}
	// Emit patch_run_started when the agent begins execution.
	if h.notify != nil && startApplied && (body.Stage == "started" || body.Stage == "running") {
		if d := hostctx.DBFromContext(r.Context()); d != nil {
			hostName := ""
			if run.HostFriendlyName != nil && *run.HostFriendlyName != "" {
				hostName = *run.HostFriendlyName
			} else if run.HostHostname != nil && *run.HostHostname != "" {
				hostName = *run.HostHostname
			}
			title := fmt.Sprintf("Patch Run Started - %s", hostName)
			if run.DryRun {
				title = fmt.Sprintf("Dry Run Started - %s", hostName)
			}
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "patch_run_started",
				Severity:      alerts.ResolveSeverity(r.Context(), d, "patch_run_started", "informational"),
				Title:         title,
				Message:       fmt.Sprintf("Patch run started on host %s.", hostName),
				ReferenceType: "patch_run",
				ReferenceID:   patchRunID,
				Metadata: map[string]interface{}{
					"host_id":    run.HostID,
					"host_name":  hostName,
					"patch_type": run.PatchType,
					"dry_run":    run.DryRun,
				},
			})
		}
	}
	if h.notify != nil && notifiesRunEnd(body.Stage, ended) {
		if d := hostctx.DBFromContext(r.Context()); d != nil {
			// Resolve host display name
			hostName := ""
			if run.HostFriendlyName != nil && *run.HostFriendlyName != "" {
				hostName = *run.HostFriendlyName
			} else if run.HostHostname != nil && *run.HostHostname != "" {
				hostName = *run.HostHostname
			}

			// Resolve packages list
			var packages []string
			if len(run.PackageNames) > 0 {
				_ = json.Unmarshal(run.PackageNames, &packages)
			}
			if len(packages) == 0 && run.PackageName != nil && *run.PackageName != "" {
				packages = []string{*run.PackageName}
			}
			pkgSummary := "all packages"
			if len(packages) == 1 {
				pkgSummary = packages[0]
			} else if len(packages) > 1 && len(packages) <= 5 {
				pkgSummary = fmt.Sprintf("%d packages (%s)", len(packages), strings.Join(packages, ", "))
			} else if len(packages) > 5 {
				pkgSummary = fmt.Sprintf("%d packages (%s, ...)", len(packages), strings.Join(packages[:5], ", "))
			}

			policyName := ""
			if run.PolicyName != nil {
				policyName = *run.PolicyName
			}

			evType := "patch_run_completed"
			fallbackSev := "informational"
			if body.Stage == "failed" {
				evType = "patch_run_failed"
				fallbackSev = "error"
			}
			sev := alerts.ResolveSeverity(r.Context(), d, evType, fallbackSev)

			title := fmt.Sprintf("Patch Run %s - %s", strings.ToUpper(body.Stage[:1])+body.Stage[1:], hostName)
			if run.DryRun {
				title = fmt.Sprintf("Dry Run %s - %s", strings.ToUpper(body.Stage[:1])+body.Stage[1:], hostName)
			}

			var msgParts []string
			if body.Stage == "failed" {
				msgParts = append(msgParts, runFailedText(hostName, run.DryRun))
				if body.ErrorMessage != "" {
					errMsg := body.ErrorMessage
					if len(errMsg) > 300 {
						errMsg = errMsg[:300] + "…"
					}
					msgParts = append(msgParts, fmt.Sprintf("Error: %s", errMsg))
				}
			} else {
				msgParts = append(msgParts, fmt.Sprintf("Patch run completed successfully on host %s.", hostName))
			}
			msgParts = append(msgParts, fmt.Sprintf("Packages: %s", pkgSummary))
			if policyName != "" {
				msgParts = append(msgParts, fmt.Sprintf("Policy: %s", policyName))
			}
			if run.DryRun {
				msgParts = append(msgParts, "Mode: Dry Run (no changes applied)")
			}
			if h.patchedWithoutSnapshot(r.Context(), run) {
				msgParts = append(msgParts, "Patched without a snapshot")
			}

			meta := map[string]interface{}{
				"host_id":    run.HostID,
				"host_name":  hostName,
				"patch_type": run.PatchType,
				"dry_run":    run.DryRun,
				"stage":      body.Stage,
			}
			if len(packages) > 0 {
				meta["packages"] = packages
			}
			if policyName != "" {
				meta["policy_name"] = policyName
			}
			if body.ErrorMessage != "" {
				meta["error_message"] = body.ErrorMessage
			}

			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          evType,
				Severity:      sev,
				Title:         title,
				Message:       strings.Join(msgParts, "\n"),
				ReferenceType: "patch_run",
				ReferenceID:   patchRunID,
				Metadata:      meta,
			})
		}
	}
	if ended {
		h.advanceRunSteps(r.Context(), hostFromRequest(r), run)
	}
	JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func runFailedText(hostName string, dryRun bool) string {
	if dryRun {
		return fmt.Sprintf("The preview for %s failed. Nothing was installed.", hostName)
	}
	return fmt.Sprintf("Patch run failed on host %s.", hostName)
}

func isAgentFinalStage(stage string) bool {
	switch stage {
	case "completed", "failed", "cancelled", "dry_run_completed", store.StageInterrupted:
		return true
	}
	return false
}

// recordFinalItems applies items carried by a terminal report; a refusal never blocks the report itself.
func (h *PatchingHandler) recordFinalItems(ctx context.Context, run *db.GetPatchRunByIDRow, hostID, stage string, items []store.AgentItemReport) {
	_, err := h.patchRuns.RecordAgentFinalItems(ctx, run.ID, hostID, run.PatchType == "patch_all", stage, items)
	switch {
	case err == nil:
	case errors.Is(err, store.ErrRunNotAcceptingItems):
		h.log.Info("patching: items sent with a final report ignored, the run no longer takes them", "patch_run_id", run.ID, "stage", stage)
	default:
		h.log.Warn("patching: failed to record items sent with a final report", "patch_run_id", run.ID, "error", err)
	}
}

// notifiesRunEnd reports whether a terminal report should notify; a replay against a finished run must not.
func notifiesRunEnd(stage string, ended bool) bool {
	return ended && (stage == "completed" || stage == "failed")
}

const patchRestartReason = "Reboot required to finish a patch run"

// verdictFromPostPatchReport reports whether a completed run without a restart verdict waits for the host's next inventory report.
func verdictFromPostPatchReport(stage, policy, osType string) bool {
	return stage == "completed" && policy == store.RebootPolicyIfRequired && !store.IsWindowsOSType(osType)
}

// ResolvePostPatchReport records the restart verdict of a run that ended without one, from the host's first report after it.
func (h *PatchingHandler) ResolvePostPatchReport(ctx context.Context, contextHost string, host *models.Host, needsReboot bool, reportAge time.Duration) {
	if host == nil || host.AwaitingPostPatchReportRunID == nil {
		return
	}
	runID := *host.AwaitingPostPatchReportRunID
	resolved, err := h.patchRuns.ResolvePendingReboot(ctx, runID, host.ID, needsReboot, reportAge)
	if err != nil {
		h.log.Error("patching: failed to record reboot_required from post-patch report", "patch_run_id", runID, "error", err)
		return
	}
	if !resolved {
		h.keepAwaitingPostPatchReport(ctx, host.ID, runID)
		return
	}
	h.log.Info("patching: restart verdict taken from post-patch report", "patch_run_id", runID, "host_id", host.ID, "reboot_required", needsReboot)
	if !needsReboot {
		return
	}
	h.notifyRunRebootRequired(ctx, host, runID)
	if h.reboots == nil {
		return
	}
	var snapshot []byte
	if run, err := h.patchRuns.GetByID(ctx, runID); err == nil && run != nil {
		snapshot = run.PolicySnapshot
	}
	h.reboots.AfterPatchRun(ctx, contextHost, host, runID, store.RebootPolicyIfRequired, true, snapshot)
}

// KeepAwaitingPostPatchReport leaves the host awaiting a full post-patch report after a report that cannot supply the verdict.
func (h *PatchingHandler) KeepAwaitingPostPatchReport(ctx context.Context, host *models.Host) {
	if host == nil || host.AwaitingPostPatchReportRunID == nil {
		return
	}
	h.keepAwaitingPostPatchReport(ctx, host.ID, *host.AwaitingPostPatchReportRunID)
}

func (h *PatchingHandler) keepAwaitingPostPatchReport(ctx context.Context, hostID, runID string) {
	if _, err := h.hosts.RestoreAwaitingPostPatchReport(ctx, hostID, runID); err != nil {
		h.log.Error("patching: failed to keep awaiting post-patch report", "host_id", hostID, "patch_run_id", runID, "error", err)
	}
}

func (h *PatchingHandler) recordRunRebootRequired(ctx context.Context, host *models.Host, runID string, required bool) {
	if err := h.patchRuns.SetRebootRequired(ctx, runID, required); err != nil {
		h.log.Error("patching: failed to record reboot_required", "patch_run_id", runID, "error", err)
	}
	if required {
		h.notifyRunRebootRequired(ctx, host, runID)
	}
}

func (h *PatchingHandler) notifyRunRebootRequired(ctx context.Context, host *models.Host, runID string) {
	if err := h.hosts.SetPatchRebootPending(ctx, host.ID, patchRestartReason); err != nil {
		h.log.Error("patching: failed to set host reboot status", "host_id", host.ID, "error", err)
	}
	if h.notify == nil {
		return
	}
	d := hostctx.DBFromContext(ctx)
	if d == nil {
		return
	}
	hostName := host.FriendlyName
	if hostName == "" && host.Hostname != nil {
		hostName = *host.Hostname
	}
	h.notify.EmitEvent(ctx, d, hostctx.TenantHostKey(ctx), notifications.Event{
		Type:          "patch_reboot_required",
		Severity:      "warning",
		Title:         "Reboot Required - " + hostName,
		Message:       "Host \"" + hostName + "\" needs a reboot to finish a patch run.",
		ReferenceType: "host",
		ReferenceID:   host.ID,
		Metadata: map[string]interface{}{
			"host_id":      host.ID,
			"host_name":    hostName,
			"patch_run_id": runID,
		},
	})
}

// ServePatchItems handles POST /patching/runs/:id/items (agent-facing, API key auth).
func (h *PatchingHandler) ServePatchItems(w http.ResponseWriter, r *http.Request) {
	host, ok := h.authenticateAgent(w, r)
	if !ok {
		return
	}
	var body patchItemsReq
	done, err := decodeInLane(r, patchLane, patchItemsShape, &body)
	defer done()
	if err != nil {
		status, message := agentBodyRefusal(w, err)
		JSON(w, status, map[string]string{"error": message})
		return
	}
	run, ok := h.agentRunFromRequest(w, r, host)
	if !ok {
		return
	}
	res, err := h.patchRuns.RecordAgentItems(r.Context(), run.ID, host.ID, run.PatchType == "patch_all", body.Items)
	if errors.Is(err, store.ErrRunNotAcceptingItems) {
		JSON(w, http.StatusConflict, map[string]string{"error": "Patch run is not accepting item reports"})
		return
	}
	var itemErr *store.ItemReportError
	if errors.As(err, &itemErr) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid item report: " + itemErr.Error()})
		return
	}
	if err != nil {
		h.log.Error("patching: failed to record items", "patch_run_id", run.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save patch items"})
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"ok": true, "updated": res.Updated, "inserted": res.Inserted, "ignored": res.Ignored})
}

// Dashboard returns GET /patching/dashboard.
func (h *PatchingHandler) Dashboard(w http.ResponseWriter, r *http.Request) {
	total, byStatus, recent, active, err := h.patchRuns.GetDashboard(r.Context(), nil)
	if err != nil {
		h.log.Error("patching: dashboard error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patching dashboard"})
		return
	}
	allByStatus, err := h.patchRuns.CountByStatus(r.Context())
	if err != nil {
		h.log.Error("patching: dashboard group counts error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patching dashboard"})
		return
	}
	statusCounts := map[string]int{
		"scheduled": 0, "queued": 0, "running": 0, "completed": 0, "failed": 0, "cancelled": 0,
		"timed_out": 0, "agent_disconnected": 0,
		"pending_validation": 0, "pending_approval": 0, "validated": 0, "declined": 0,
	}
	for k, v := range byStatus {
		statusCounts[k] = v
	}
	summary := map[string]interface{}{
		"total_runs":         total,
		"scheduled":          statusCounts["scheduled"],
		"queued":             statusCounts["queued"],
		"running":            statusCounts["running"],
		"completed":          statusCounts["completed"],
		"failed":             statusCounts["failed"],
		"cancelled":          statusCounts["cancelled"],
		"timed_out":          statusCounts["timed_out"],
		"agent_disconnected": statusCounts["agent_disconnected"],
		"pending_validation": statusCounts["pending_validation"],
		"pending_approval":   statusCounts["pending_approval"],
		"validated":          statusCounts["validated"],
		"declined":           statusCounts["declined"],
	}
	recentResp := patchRunsToResponse(recent)
	activeResp := patchRunsActiveToResponse(active)
	all := append(append([]map[string]interface{}{}, recentResp...), activeResp...)
	if !h.markOwnRuns(w, r, all) {
		return
	}
	h.attachPackageIDs(r.Context(), all)
	JSON(w, http.StatusOK, map[string]interface{}{
		"summary":     summary,
		"run_groups":  runGroupCounts(allByStatus),
		"recent_runs": recentResp,
		"active_runs": activeResp,
	})
}

// PreviewRun returns GET /patching/preview-run?host_id=, with &run_id= for approving that run.
func (h *PatchingHandler) PreviewRun(w http.ResponseWriter, r *http.Request) {
	hostID := r.URL.Query().Get("host_id")
	if hostID == "" || !isValidPatchUUID(hostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Valid host_id is required"})
		return
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
		return
	}
	timing, err := h.previewTiming(r, hostID)
	if errors.Is(err, errPreviewRunNotFound) {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	if err != nil {
		h.log.Error("patching: preview policy error", "host_id", hostID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": policyLoadFailed})
		return
	}
	hostName := host.FriendlyName
	if hostName == "" && host.Hostname != nil {
		hostName = *host.Hostname
	}
	if hostName == "" {
		hostName = hostID
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"patch_all":        h.patchAllPlan(r.Context(), host),
		"host_id":          hostID,
		"host_name":        hostName,
		"run_at_iso":       timing.startISO(),
		"policy_name":      timing.displayName(),
		"policy_id":        timing.policyID,
		"patch_delay_type": timing.schedule.PatchDelayType,
		"timing_source":    shownSource(timing.source, apiscope.Groups(r.Context())),
		"timing_error":     timing.problemPtr(),
		"agent_connected":  agentConnectedState(r.Context(), h.registry, host.ApiID),
	})
}

func patchRunWasTried(status string) bool {
	switch status {
	case "completed", "failed", "timed_out", "agent_disconnected":
		return true
	}
	return false
}

// patchAllPlan is nil for a host that is not Windows, and when it could not be read.
func (h *PatchingHandler) patchAllPlan(ctx context.Context, host *models.Host) *store.PatchAllPlan {
	plan, err := h.hosts.PatchAllPlan(ctx, host.ID, host.OSType)
	if err != nil {
		h.log.Warn("patching: could not count what Patch all leaves out", "host_id", host.ID, "error", err)
		return nil
	}
	return plan
}

func agentConnectedState(ctx context.Context, reg *agentregistry.Registry, apiID string) *bool {
	if reg == nil {
		return nil
	}
	connected := agentConnectedHere(ctx, reg, apiID)
	return &connected
}

// agentConnectedHere reports whether the agent is connected to this request's context.
func agentConnectedHere(ctx context.Context, reg *agentregistry.Registry, apiID string) bool {
	return reg != nil && reg.IsConnected(apiID) && reg.Get(apiID).Scope == hostctx.TenantHostKey(ctx)
}

// ActiveRuns returns GET /patching/runs/active.
func (h *PatchingHandler) ActiveRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := h.patchRuns.ListActive(r.Context())
	if err != nil {
		h.log.Error("patching: active runs error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load active runs"})
		return
	}
	resp := patchRunsActiveToResponse(runs)
	h.attachPackageIDs(r.Context(), resp)
	JSON(w, http.StatusOK, map[string]interface{}{"runs": resp})
}

// ListRuns returns GET /patching/runs.
func (h *PatchingHandler) ListRuns(w http.ResponseWriter, r *http.Request) {
	limit := parseIntQuery(r, "limit", 50)
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	offset := parseIntQuery(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	hostID := r.URL.Query().Get("host_id")
	status, statusOK := parseStatusFilter(r.URL.Query().Get("status"))
	patchType := r.URL.Query().Get("patch_type")
	sortBy := r.URL.Query().Get("sort_by")
	sortDir := r.URL.Query().Get("sort_dir")
	if hostID != "" && !isValidPatchUUID(hostID) {
		hostID = ""
	}
	if patchType != "" && patchType != "patch_all" && patchType != "patch_package" {
		patchType = ""
	}
	// Validate sort params
	validSortBy := map[string]bool{"created_at": true, "started_at": true, "completed_at": true, "status": true}
	if !validSortBy[sortBy] {
		sortBy = "created_at"
	}
	if sortDir != "asc" && sortDir != "desc" {
		sortDir = "desc"
	}
	if !statusOK {
		JSON(w, http.StatusOK, map[string]interface{}{
			"runs":       []map[string]interface{}{},
			"pagination": map[string]interface{}{"total": 0, "limit": limit, "offset": offset, "pages": 0},
		})
		return
	}

	runs, total, err := h.patchRuns.List(r.Context(), hostID, status, patchType, sortBy, sortDir, limit, offset)
	if err != nil {
		h.log.Error("patching: runs list error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch runs"})
		return
	}
	pages := int(total) / limit
	if int(total)%limit > 0 {
		pages++
	}
	runsResp := patchRunsListToResponse(runs)
	if !h.markOwnRuns(w, r, runsResp) {
		return
	}
	approvals := h.newApprovalView(r)
	subjects := make([]*db.GetPatchRunByIDRow, len(runs))
	for i := range runs {
		subjects[i] = listRowApprovalSubject(runs[i])
	}
	approvals.prefetch(r.Context(), subjects)
	for i := range runs {
		runsResp[i]["approval"] = approvals.forRun(r.Context(), subjects[i], runsResp[i]["own"] == true)
	}
	h.attachPackageIDs(r.Context(), runsResp)
	h.attachDryRunUse(r.Context(), runsResp)
	JSON(w, http.StatusOK, map[string]interface{}{
		"runs": runsResp,
		"pagination": map[string]interface{}{
			"total":  total,
			"limit":  limit,
			"offset": offset,
			"pages":  pages,
		},
	})
}

// GetRun returns GET /patching/runs/:id.
func (h *PatchingHandler) GetRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return
	}
	place := placeForRun(w, r, h.patchRuns, id)
	if place == nil {
		return
	}
	defer place.done()
	run, err := h.patchRuns.GetWithOutput(r.Context(), id)
	if err != nil || run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	resp := patchRunToResponse(run)
	if !h.markOwnRuns(w, r, []map[string]interface{}{resp}) {
		return
	}
	if err := h.addPackagesRemovedForClient(r.Context(), run.ID, resp); err != nil {
		h.log.Error("patching: failed to read the packages a run removes", "patch_run_id", run.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return
	}
	items, err := h.patchRuns.ListItems(r.Context(), run.ID)
	if err != nil {
		h.log.Error("patching: failed to list run items", "patch_run_id", run.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return
	}
	resp["items"] = patchRunItemsToResponse(items)
	if err := h.addRunSteps(r.Context(), run, resp); err != nil {
		h.log.Error("patching: failed to load run steps", "patch_run_id", run.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return
	}
	resp["approval"] = h.newApprovalView(r).forRun(r.Context(), run, resp["own"] == true)
	if resp["own"] == true {
		if window := h.ClientWindow(r.Context(), run.HostID); window != nil {
			resp["maintenance_window"] = window
		}
	}
	resp["last_activity_at"] = pgTimeToISO(run.UpdatedAt)
	h.attachPackageIDs(r.Context(), []map[string]interface{}{resp})
	h.attachDryRunUse(r.Context(), []map[string]interface{}{resp})
	if hosts, ok := resp["hosts"].(map[string]interface{}); ok {
		hosts["agent_connected"] = nil
	}
	if host, err := h.hosts.GetByID(r.Context(), run.HostID); err == nil && host != nil {
		if hosts, ok := resp["hosts"].(map[string]interface{}); ok {
			hosts["agent_connected"] = agentConnectedState(r.Context(), h.registry, host.ApiID)
			hosts["awaiting_post_patch_report_run_id"] = host.AwaitingPostPatchReportRunID
			// Expose the host's last inventory report timestamp so the
			// frontend can tell when a post-patch report has arrived and
			// swap the "awaiting" pill for a "received" pill.
			if !host.LastUpdate.IsZero() {
				hosts["last_update"] = host.LastUpdate.UTC().Format(time.RFC3339)
			}
		}
		if run.PatchType == "patch_all" && !run.DryRun && patchRunWasTried(run.Status) {
			if plan := h.patchAllPlan(r.Context(), host); plan != nil {
				resp["patch_all_left_out"] = plan.LeftOut
			}
		}
	}
	place.json(resp)
}

// ApproveRun handles POST /patching/runs/:id/approve.
// Creates a NEW patch run (dry_run=false) linked to the validation run via validation_run_id.
// The validation run is marked as "approved" (terminal state) and preserved as-is.
// Accepts an optional JSON body with schedule_override ("immediate" or a policy ID).
func (h *PatchingHandler) ApproveRun(w http.ResponseWriter, r *http.Request) {
	validationID := chi.URLParam(r, "id")
	if !isValidPatchUUID(validationID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return
	}
	valRun, err := h.patchRuns.GetByID(r.Context(), validationID)
	if err != nil || valRun == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	if valRun.Status != "validated" && valRun.Status != "pending_validation" && valRun.Status != "pending_approval" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Only validated, pending-validation, or pending-approval runs can be approved"})
		return
	}
	if valRun.DispatchDeadline.Valid && time.Now().After(valRun.DispatchDeadline.Time) {
		if _, err := h.patchRuns.CloseWindow(r.Context(), validationID); err != nil {
			h.log.Warn("patching: could not time out a run whose window closed", "patch_run_id", validationID, "error", err)
		}
		msg := "The maintenance window for this run has closed. This run is not retried; start a new one when the window is open"
		if _, _, fromPolicy := policyRunTiming(valRun.PolicySnapshot); fromPolicy {
			msg = "The maintenance window for this run has closed; if the host is still on a recurring policy, the policy starts a new run in its next window"
		}
		JSON(w, http.StatusConflict, map[string]string{"error": msg, "code": "window_closed"})
		return
	}
	approver, _ := r.Context().Value(middleware.UserIDKey).(string)
	fourEyes, err := h.fourEyes(r.Context(), valRun, approver)
	if err != nil {
		h.log.Error("patching: could not resolve the host policy for approval", "validation_run_id", validationID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to check who may approve this run"})
		return
	}
	if fourEyes == fourEyesRefused {
		var by *string
		if approver != "" {
			by = &approver
		}
		meta := map[string]any{"validation_run_id": validationID, "host_id": valRun.HostID, "patch_type": valRun.PatchType,
			"four_eyes": fourEyes, "requested_by": approver, "requested_by_username": valRun.RequestedByUsernameSnapshot,
			"policy_id": runPolicyID(valRun), "error": "the approver requested this run"}
		h.withFourEyesPolicy(r.Context(), valRun.HostID, fourEyes, meta)
		h.auditApproval(r, by, false, meta)
		JSON(w, http.StatusForbidden, map[string]string{
			"error": "This host's policy needs a second person to approve: you requested this run, so someone else must approve it",
			"code":  "approver_is_requester",
		})
		return
	}

	if clientscope.IsClient(r.Context()) && fourEyes != fourEyesNotRequired {
		JSON(w, http.StatusForbidden, map[string]string{"error": staffApprovalMessage, "code": staffApprovalRequired})
		return
	}

	// Parse optional body for schedule_override.
	var body struct {
		ScheduleOverride string `json:"schedule_override"`
		RebootPolicy     string `json:"reboot_policy"`
	}
	if r.Body != nil && refusedBody(w, decodeJSON(r, &body)) {
		return
	}
	rebootPolicy := valRun.RebootPolicy
	if body.RebootPolicy != "" {
		if !store.ValidRebootPolicy(body.RebootPolicy) {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "reboot_policy must be never, if_required or always"})
			return
		}
		rebootPolicy = body.RebootPolicy
	}
	if e := h.rebootPolicyRefusal(r, rebootPolicy); e != nil {
		writeRunRequestError(w, e)
		return
	}

	host, ok := loadHost(w, r, h.hosts, valRun.HostID)
	if !ok {
		return
	}
	if refusePatchByLicence(w, r, host) {
		return
	}
	if e := selectedPatchRefusal(host, valRun.PatchType); e != nil {
		writeRunRequestError(w, e)
		return
	}
	end, e := h.ClientWindowEnd(r.Context(), host.ID)
	if e != nil {
		writeRunRequestError(w, e)
		return
	}
	if end != nil && (!valRun.DispatchDeadline.Valid || valRun.DispatchDeadline.Time.After(*end)) {
		valRun.DispatchDeadline = pgtime.From(*end)
	}

	var pkgName *string
	if valRun.PackageName != nil {
		pkgName = valRun.PackageName
	}
	var pkgNames []string
	if len(valRun.PackageNames) > 0 {
		if err := json.Unmarshal(valRun.PackageNames, &pkgNames); err != nil {
			h.log.Error("patching: failed to unmarshal package_names for approval", "validation_run_id", validationID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to read package list for run"})
			return
		}
	}

	var approveOpts *store.CreateRunOpts
	if store.IsWindowsOSType(host.OSType) {
		if verr := windowsAgentVersionError(host.AgentVersion); verr != nil {
			writeRunRequestError(w, verr)
			return
		}
		if valRun.PatchType == "patch_package" {
			valItems, err := h.patchRuns.ListItems(r.Context(), validationID)
			if err != nil {
				h.log.Error("patching: list validation items error", "validation_run_id", validationID, "error", err)
				JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to read package list for run"})
				return
			}
			items := itemsForApproval(valRun.Status, valItems)
			if len(items) == 0 {
				JSON(w, http.StatusBadRequest, map[string]string{"error": "Nothing to install: the validation found no applicable updates on this host"})
				return
			}
			pkgName = nil
			pkgNames = itemTitles(items)
			approveOpts = &store.CreateRunOpts{Items: items}
		} else {
			approveOpts = &store.CreateRunOpts{
				WindowsIncludeUpdates: valRun.WindowsIncludeUpdates,
				WindowsIncludeApps:    valRun.WindowsIncludeApps,
			}
		}
	} else if len(valRun.MacosScope) > 0 {
		if verr := macOSScopeAgentVersionError(host.AgentVersion, valRun.MacosScope); verr != nil {
			writeRunRequestError(w, verr)
			return
		}
		approveOpts = &store.CreateRunOpts{MacOSScope: valRun.MacosScope}
	}

	var policyID, policyNamePtr *string
	var policySnap []byte
	var runAt time.Time
	var delayMs int64
	own, waitAfterDue, fromPolicy := policyRunTiming(valRun.PolicySnapshot)
	if fromPolicy {
		// A run a host policy queued keeps that policy's snapshot and delay, counted from approval.
		policySnap, policyNamePtr = valRun.PolicySnapshot, valRun.PolicyName
		runAt = time.Now().Add(own)
		delayMs = own.Milliseconds()
	} else {
		timing, err := h.manualRunTiming(r.Context(), valRun.HostID)
		if err != nil {
			h.log.Error("patching: could not read the host policy's timing for approval", "validation_run_id", validationID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": policyLoadFailed})
			return
		}
		if e := timing.refusal(); e != nil && body.ScheduleOverride != "immediate" {
			writeRunRequestError(w, e)
			return
		}
		runAt = timing.runAt
		delayMs = time.Until(runAt).Milliseconds()
		policyID, policyNamePtr, policySnap = timing.idPtr(), timing.namePtr(), timing.snapshot(body.ScheduleOverride == "immediate")
	}
	policySnap = store.KeepRunClient(valRun.PolicySnapshot, policySnap)
	if delayMs < 0 {
		delayMs = 0
	}
	// Manual schedule override: "immediate" bypasses policy delay.
	if body.ScheduleOverride == "immediate" {
		delayMs = 0
	}
	if delayMs == 0 {
		runAt = time.Now()
	}
	if valRun.DispatchDeadline.Valid && runAt.After(valRun.DispatchDeadline.Time) {
		JSON(w, http.StatusConflict, map[string]string{
			"error": "Approving now would start this run at " + runAt.UTC().Format(time.RFC3339) + ", after its maintenance window ends at " + valRun.DispatchDeadline.Time.UTC().Format(time.RFC3339) + ", so it was not approved. Approve it from the Patching page with the Immediate schedule to start it now, or start a new run in a later window",
			"code":  "window_ends_first",
		})
		return
	}

	plan, e := h.snapshotPlan(r.Context(), hostFromRequest(r), valRun.HostID, false)
	if e != nil {
		writeRunRequestError(w, e)
		return
	}

	// Create the new patch run ID and job ID up-front so the task can reference it.
	newRunID := uuid.New().String()
	jobID := "patch-run-" + newRunID

	task, err := queue.NewRunPatchTask(queue.RunPatchPayload{
		HostID:       valRun.HostID,
		Host:         hostFromRequest(r),
		ApiID:        host.ApiID,
		PatchRunID:   newRunID,
		PatchType:    valRun.PatchType,
		PackageName:  pkgName,
		PackageNames: pkgNames,
		DryRun:       false,
		PolicyBatch:  fromPolicy && valRun.BatchID != nil,
	})
	if err != nil {
		h.log.Error("patching: create approve task error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create patch task"})
		return
	}

	// --- DB mutations ---
	var approvedBy *string
	if userID, _ := r.Context().Value(middleware.UserIDKey).(string); userID != "" {
		approvedBy = &userID
	}

	var schedAt *time.Time
	if delayMs > 0 {
		schedAt = &runAt
	}
	if approveOpts == nil {
		approveOpts = &store.CreateRunOpts{}
	}
	approveOpts.RebootPolicy = rebootPolicy
	approveOpts.BatchID = valRun.BatchID
	approveOpts.RunOptions = valRun.RunOptions
	approveOpts.PackageVersions = valRun.PackageVersions
	approveOpts.Actions = plan.actions
	approveOpts.APICredentialID, approveOpts.APICredentialName = valRun.ApiCredentialID, valRun.ApiCredentialName
	switch {
	case valRun.DispatchDeadline.Valid:
		deadline := valRun.DispatchDeadline.Time
		approveOpts.DispatchDeadline = &deadline
	case fromPolicy && waitAfterDue > 0:
		deadline := runAt.Add(waitAfterDue)
		approveOpts.DispatchDeadline = &deadline
	}
	auditMeta := map[string]any{"validation_run_id": validationID, "patch_run_id": newRunID, "host_id": valRun.HostID, "patch_type": valRun.PatchType, "four_eyes": fourEyes}
	if req := runRequester(valRun); req != nil {
		auditMeta["requested_by"] = *req
		if valRun.RequestedByUsernameSnapshot != nil {
			auditMeta["requested_by_username"] = *valRun.RequestedByUsernameSnapshot
		}
	}
	if policyID != nil {
		auditMeta["policy_id"] = *policyID
	}
	if policyNamePtr != nil {
		auditMeta["policy_name"] = *policyNamePtr
	}
	h.withFourEyesPolicy(r.Context(), valRun.HostID, fourEyes, auditMeta)
	approveOpts.ApprovalRequired = valRun.ApprovalRequiredByPolicy
	approveOpts.Requester = runRequester(valRun)
	approveOpts.ApprovalRecheck = func(ctx context.Context, q *db.Queries) error {
		now, err := h.fourEyesWith(ctx, valRun, approver, func(ctx context.Context, hostID string) (bool, error) {
			return h.approverMustDifferOn(ctx, q, hostID)
		})
		if err != nil {
			return err
		}
		if now != fourEyes {
			return store.ErrApprovalRuleChanged
		}
		return nil
	}
	if h.audit != nil {
		entry := newAuditEntry(r, auditEventPatchRunApproved, approver, "", true, auditMeta)
		approveOpts.Audit = &entry
	}
	if err := h.patchRuns.ApproveAndCreateRun(r.Context(), validationID, approvedBy, newRunID, valRun.HostID, jobID, valRun.PatchType, pkgName, pkgNames, valRun.TriggeredByUserID, schedAt, nil, policyNamePtr, policySnap, approveOpts); err != nil {
		switch {
		case errors.Is(err, clientscope.ErrAccessChanged):
			writeRunRequestError(w, accessChanged())
		case errors.Is(err, store.ErrValidationNotApprovable):
			JSON(w, http.StatusConflict, map[string]string{"error": "This run has already been approved or is no longer awaiting approval"})
		case errors.Is(err, store.ErrHostHasActivePatchRun):
			JSON(w, http.StatusConflict, map[string]string{"error": activePatchRunMessage})
		case errors.Is(err, store.ErrApprovalRuleChanged):
			JSON(w, http.StatusConflict, map[string]string{"error": approvalRuleChangedMessage, "code": approvalRuleChangedCode})
		case errors.Is(err, store.ErrPatchRunHostNotFound):
			JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
		default:
			h.log.Error("patching: approve and create run error", "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create patch run"})
		}
		return
	}

	enqueueOpts := []asynq.Option{}
	if delayMs > 0 {
		enqueueOpts = append(enqueueOpts, asynq.ProcessIn(time.Duration(delayMs)*time.Millisecond))
	}
	if _, err := h.queueClient.Enqueue(task, enqueueOpts...); err != nil {
		h.log.Error("patching: enqueue approve error", "error", err)
		auditMeta["error"], auditMeta["run_outcome"] = "the approved run could not be queued and was cancelled", "cancelled"
		if cerr := h.cancelOrphanedRun(r.Context(), newRunID); cerr != nil {
			auditMeta["error"], auditMeta["run_outcome"] = "the approved run could not be queued, and cancelling it failed: it is left queued", "orphaned"
		}
		h.auditApproval(r, approvedBy, false, auditMeta)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to queue approved patch"})
		return
	}

	msg := "Approved - new patch run created"
	if delayMs > 0 {
		msg = "Approved - patch scheduled for " + runAt.UTC().Format(time.RFC3339)
	}

	// Emit patch_run_approved event.
	if h.notify != nil {
		if d := hostctx.DBFromContext(r.Context()); d != nil {
			hostName := host.FriendlyName
			if hostName == "" && host.Hostname != nil {
				hostName = *host.Hostname
			}
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "patch_run_approved",
				Severity:      alerts.ResolveSeverity(r.Context(), d, "patch_run_approved", "informational"),
				Title:         fmt.Sprintf("Patch Run Approved - %s", hostName),
				Message:       fmt.Sprintf("Patch run approved for host %s. %s", hostName, msg),
				ReferenceType: "patch_run",
				ReferenceID:   newRunID,
				Metadata: map[string]interface{}{
					"host_id":           valRun.HostID,
					"host_name":         hostName,
					"patch_type":        valRun.PatchType,
					"validation_run_id": validationID,
				},
			})
		}
	}

	resp := map[string]interface{}{
		"message":           msg,
		"patch_run_id":      newRunID,
		"validation_run_id": validationID,
		"run_at":            runAt.UTC().Format(time.RFC3339),
		"four_eyes":         fourEyes,
	}
	h.addSnapshotWarning(r.Context(), resp, plan.reason)
	JSON(w, http.StatusOK, resp)
}

// LegacyPatchPoliciesReadOnly answers every write to the legacy /patching/policies routes, which stay readable
// for one release after patch policies moved into host policies.
func LegacyPatchPoliciesReadOnly(w http.ResponseWriter, _ *http.Request) {
	JSON(w, http.StatusGone, map[string]string{"error": "Patch policies moved to Host Policies; edit them there", "code": "legacy_patch_policies_read_only"})
}

// auditApproval records an approval that never committed; ApproveAndCreateRun writes the successful one itself.
func (h *PatchingHandler) auditApproval(r *http.Request, approvedBy *string, success bool, meta map[string]any) {
	if h.audit == nil {
		return
	}
	actor := ""
	if approvedBy != nil {
		actor = *approvedBy
	}
	if err := h.audit.Record(context.WithoutCancel(r.Context()), newAuditEntry(r, auditEventPatchRunApproved, actor, "", success, meta)); err != nil {
		h.log.Warn("patching: approval audit write failed", "validation_run_id", meta["validation_run_id"], "error", err)
	}
}

// policyRunTiming returns the delay a host policy recorded on its run, how long after it is due an
// on-available run may still start (0 when the run has a window instead), and whether the run came from one.
func policyRunTiming(snapshot []byte) (time.Duration, time.Duration, bool) {
	var snap struct {
		Source              string `json:"source"`
		DelayMinutes        int    `json:"delay_minutes"`
		DispatchWaitMinutes int    `json:"dispatch_wait_minutes"`
	}
	if len(snapshot) == 0 || json.Unmarshal(snapshot, &snap) != nil || snap.Source != "policy" {
		return 0, 0, false
	}
	return time.Duration(max(snap.DelayMinutes, 0)) * time.Minute, time.Duration(max(snap.DispatchWaitMinutes, 0)) * time.Minute, true
}

// cancelOrphanedRun terminates a committed run whose task never reached the
// queue; left queued it would block every later run on the host.
func (h *PatchingHandler) cancelOrphanedRun(ctx context.Context, runID string) error {
	_, err := h.patchRuns.Cancel(context.WithoutCancel(ctx), runID, "Failed to queue patch run")
	if err != nil {
		h.log.Error("patching: failed to cancel orphaned run after enqueue error", "run_id", runID, "error", err)
	}
	return err
}

// cancelOrphanedTrigger is cancelOrphanedRun for a new run; a retry also gives its source run back, and a run from a dry run that dry run.
func (h *PatchingHandler) cancelOrphanedTrigger(ctx context.Context, hostID, runID string, retryOf, dryRun *string) error {
	if dryRun != nil {
		err := h.patchRuns.CancelOrphanedDryRunUse(context.WithoutCancel(ctx), hostID, runID, *dryRun, "Failed to queue patch run")
		if err != nil {
			h.log.Error("patching: failed to cancel an orphaned run and give its dry run back", "run_id", runID, "dry_run_id", *dryRun, "error", err)
		}
		return err
	}
	if retryOf == nil {
		return h.cancelOrphanedRun(ctx, runID)
	}
	_, err := h.patchRuns.CancelOrphanedRetry(context.WithoutCancel(ctx), hostID, runID, *retryOf, "Failed to queue patch run")
	if err != nil {
		h.log.Error("patching: failed to cancel orphaned retry after enqueue error", "run_id", runID, "retry_of", *retryOf, "error", err)
	}
	return err
}

// RetryValidation handles POST /patching/runs/:id/retry-validation.
// Re-enqueues the dry-run task for a run stuck in pending_validation (e.g. host was offline).
func (h *PatchingHandler) RetryValidation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return
	}
	run, err := h.patchRuns.GetByID(r.Context(), id)
	if err != nil || run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	if run.Status != "pending_validation" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Only pending-validation runs can be retried"})
		return
	}
	host, ok := loadHost(w, r, h.hosts, run.HostID)
	if !ok {
		return
	}
	if refusePatchByLicence(w, r, host) {
		return
	}
	if e := selectedPatchRefusal(host, run.PatchType); e != nil {
		writeRunRequestError(w, e)
		return
	}
	windows := store.IsWindowsOSType(host.OSType)
	// patch_all runs cannot be dry-run on Linux/FreeBSD agents (no --dry-run support for
	// the bulk upgrade path). Re-validation only makes sense for patch_package
	// pending runs that stalled mid dry-run (e.g. host was offline). Pending
	// approval patch_all runs are just waiting for approval, not validation.
	if run.PatchType != "patch_package" && !patchAllDryRunSupported(host) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Validation retry is only supported for patch_package runs"})
		return
	}

	var pkgName *string
	if run.PackageName != nil {
		pkgName = run.PackageName
	}
	var pkgNames []string
	if len(run.PackageNames) > 0 {
		if err := json.Unmarshal(run.PackageNames, &pkgNames); err != nil {
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to read package list for run"})
			return
		}
	}

	if verr := macOSScopeAgentVersionError(host.AgentVersion, run.MacosScope); verr != nil {
		writeRunRequestError(w, verr)
		return
	}

	if windows {
		names := pkgNames
		if len(names) == 0 && pkgName != nil {
			names = []string{*pkgName}
		}
		scope := &windowsScope{Updates: run.WindowsIncludeUpdates, Apps: run.WindowsIncludeApps}
		plan, reqErr, err := h.validateWindowsRun(r.Context(), host.ID, host.AgentVersion, run.PatchType, names, scope)
		if err != nil {
			h.log.Error("patching: resolve windows targets error", "host_id", host.ID, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to resolve patch targets"})
			return
		}
		if reqErr != nil {
			writeRunRequestError(w, reqErr)
			return
		}
		if err := h.patchRuns.ReplaceItems(r.Context(), id, run.HostID, revalidationItems(run.PatchType, plan)); err != nil {
			h.log.Error("patching: reset validation items error", "patch_run_id", id, "error", err)
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to reset patch targets"})
			return
		}
	}

	task, err := queue.NewRunPatchTask(queue.RunPatchPayload{
		HostID:       run.HostID,
		Host:         hostFromRequest(r),
		ApiID:        host.ApiID,
		PatchRunID:   id,
		PatchType:    run.PatchType,
		PackageName:  pkgName,
		PackageNames: pkgNames,
		DryRun:       true,
	})
	if err != nil {
		h.log.Error("patching: create retry-validation task error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create validation task"})
		return
	}

	if _, err := h.queueClient.Enqueue(task); err != nil {
		h.log.Error("patching: enqueue retry-validation error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to queue validation retry"})
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{"message": "Validation re-queued", "patch_run_id": id})
}

// DeleteRun handles DELETE /patching/runs/:id.
// Deletes a patch run that is queued, pending_validation, validated, approved, or scheduled.
// Removes the run_patch task from the queue if present.
func (h *PatchingHandler) DeleteRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" || !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid patch run ID"})
		return
	}
	run, err := h.patchRuns.GetByID(r.Context(), id)
	if err != nil {
		h.log.Error("patching: get run for delete error", "patch_run_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load patch run"})
		return
	}
	if run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	if !deletablePatchRunStatuses[run.Status] {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Only queued, pending validation, validated, approved, or scheduled runs can be deleted"})
		return
	}
	// Remove run_patch task(s) from queue if present.
	if h.queueInspector != nil {
		_ = h.queueInspector.DeleteTask(queue.QueuePatching, patchRunJobIDPrefix+id)
		for _, retryID := range queue.RunPatchRetryTaskIDs(id) {
			_ = h.queueInspector.DeleteTask(queue.QueuePatching, retryID)
		}
	}
	err = h.patchRuns.Delete(r.Context(), id, run.HostID, actorID(r))
	if errors.Is(err, store.ErrRunNotDeletable) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "The run has started or ended meanwhile, so it was not deleted"})
		return
	}
	if err != nil {
		h.log.Error("patching: delete run error", "patch_run_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to delete patch run"})
		return
	}

	// Emit patch_run_cancelled event.
	if h.notify != nil {
		if d := hostctx.DBFromContext(r.Context()); d != nil {
			hostName := ""
			if run.HostFriendlyName != nil && *run.HostFriendlyName != "" {
				hostName = *run.HostFriendlyName
			} else if run.HostHostname != nil && *run.HostHostname != "" {
				hostName = *run.HostHostname
			}
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "patch_run_cancelled",
				Severity:      alerts.ResolveSeverity(r.Context(), d, "patch_run_cancelled", "informational"),
				Title:         fmt.Sprintf("Patch Run Cancelled - %s", hostName),
				Message:       fmt.Sprintf("Patch run cancelled on host %s (was %s).", hostName, run.Status),
				ReferenceType: "patch_run",
				ReferenceID:   id,
				Metadata: map[string]interface{}{
					"host_id":         run.HostID,
					"host_name":       hostName,
					"patch_type":      run.PatchType,
					"previous_status": run.Status,
				},
			})
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{"message": "Patch run deleted"})
}

func (h *PatchingHandler) Trigger(w http.ResponseWriter, r *http.Request) {
	var body triggerBody
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if body.HostID == "" || !isValidPatchUUID(body.HostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Valid host_id is required"})
		return
	}
	if e := body.validate(); e != nil {
		writeRunRequestError(w, e)
		return
	}
	if e := h.rebootPolicyRefusal(r, body.RebootPolicy); e != nil {
		writeRunRequestError(w, e)
		return
	}
	host, ok := loadHost(w, r, h.hosts, body.HostID)
	if !ok {
		return
	}
	out, e := h.createTriggeredRun(r, host, &body, nil, 0)
	if e != nil {
		writeRunRequestError(w, e)
		return
	}
	resp := triggerResponse(out, body.DryRun)
	h.addSnapshotWarning(r.Context(), resp, out.NotReady)
	JSON(w, http.StatusOK, resp)
}

func triggerResponse(out *triggerOutcome, dryRun bool) map[string]interface{} {
	if out.PendingApproval {
		resp := map[string]interface{}{
			"message":          "Submitted for approval",
			"patch_run_id":     out.PatchRunID,
			"job_id":           out.JobID,
			"run_at":           out.RunAt.UTC().Format(time.RFC3339),
			"queued":           false,
			"pending_approval": true,
			"status":           out.Status,
		}
		if out.FourEyes != "" {
			resp["four_eyes"] = out.FourEyes
			resp["message"] = "This host's policy needs a second person to approve, so the run is waiting for approval"
		}
		return resp
	}
	msg := "Patch queued"
	if dryRun {
		msg = "Dry run queued"
	} else if out.Delayed {
		msg = "Patch scheduled for " + out.RunAt.UTC().Format(time.RFC3339)
	}
	resp := map[string]interface{}{
		"message":      msg,
		"patch_run_id": out.PatchRunID,
		"job_id":       out.JobID,
		"run_at":       out.RunAt.UTC().Format(time.RFC3339),
		"queued":       true,
		"status":       out.Status,
	}
	if out.SelfApproved {
		resp["self_approved"] = true
		resp["message"] = "No one else can approve this run, so it was approved in your name. " + msg
	}
	return resp
}

const (
	maxBulkPatchHosts        = 500
	maxBulkPatchConcurrency  = 50
	defaultBulkPatchParallel = 5
)

// TriggerBulk handles POST /patching/trigger/bulk: one run per host, sharing a concurrency limit.
func (h *PatchingHandler) TriggerBulk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		triggerBody
		HostIDs        []string `json:"host_ids"`
		MaxConcurrent  *int     `json:"max_concurrent"`
		StaggerSeconds *int     `json:"stagger_seconds"`
		BatchID        *string  `json:"batch_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if body.HostID != "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Use host_ids, not host_id, for a bulk trigger"})
		return
	}
	ids, e := uniqueHostIDs(body.HostIDs, maxBulkPatchHosts)
	if e != nil {
		writeRunRequestError(w, e)
		return
	}
	if e := body.validate(); e != nil {
		writeRunRequestError(w, e)
		return
	}
	if e := h.rebootPolicyRefusal(r, body.RebootPolicy); e != nil {
		writeRunRequestError(w, e)
		return
	}
	maxConcurrent := defaultBulkPatchParallel
	if body.MaxConcurrent != nil {
		if *body.MaxConcurrent < 1 || *body.MaxConcurrent > maxBulkPatchConcurrency {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "max_concurrent must be between 1 and 50"})
			return
		}
		maxConcurrent = *body.MaxConcurrent
	}
	stagger, e := parseRebootDelay(body.StaggerSeconds, "stagger_seconds")
	if e != nil {
		writeRunRequestError(w, e)
		return
	}
	hosts, err := h.hosts.GetByIDs(r.Context(), ids)
	if err != nil {
		h.log.Error("patching: bulk host lookup failed", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load hosts"})
		return
	}
	byID := make(map[string]*models.Host, len(hosts))
	for i := range hosts {
		byID[hosts[i].ID] = &hosts[i]
	}
	batch, offset, e := h.resolveBatch(r, body.BatchID, maxConcurrent, stagger, len(ids))
	if e != nil {
		writeRunRequestError(w, e)
		return
	}
	batchID := batch.ID
	created := []map[string]interface{}{}
	skipped := []any{}
	runs := h.createBatchRuns(r, ids, byID, batch, offset, func(*models.Host) (*triggerBody, *runRequestError) {
		perHost := body.triggerBody
		return &perHost, nil
	})
	for _, run := range runs {
		id, out, e := run.hostID, run.out, run.refusal
		if e != nil {
			if e.notReady != nil {
				skipped = append(skipped, skippedNotReady{Code: hypervisor.SnapshotNotReady, notReadyHost: h.notReadyFor(r.Context(), *e.notReady)[0]})
				continue
			}
			skipped = append(skipped, map[string]string{"host_id": id, "reason": runRequestErrorMessage(e)})
			continue
		}
		row := map[string]interface{}{"host_id": id, "patch_run_id": out.PatchRunID, "status": out.Status, "run_at": out.RunAt.UTC().Format(time.RFC3339)}
		if out.FourEyes != "" {
			row["four_eyes"] = out.FourEyes
		}
		if out.SelfApproved {
			row["self_approved"] = true
		}
		h.addSnapshotWarning(r.Context(), row, out.NotReady)
		created = append(created, row)
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"batch_id": batchID,
		"batch":    map[string]interface{}{"id": batchID, "max_concurrent": batch.MaxConcurrent, "stagger_seconds": batch.StaggerSeconds},
		"created":  created,
		"skipped":  skipped,
	})
}

// batchRun is what became of one host of a batch: a run or why there is none.
type batchRun struct {
	hostID  string
	out     *triggerOutcome
	refusal *runRequestError
}

// createBatchRuns creates one run per host in a batch, each one stagger step after the one before it.
func (h *PatchingHandler) createBatchRuns(r *http.Request, ids []string, byID map[string]*models.Host, batch *db.PatchBatch, offset int, bodyFor func(*models.Host) (*triggerBody, *runRequestError)) []batchRun {
	runs, created := make([]batchRun, 0, len(ids)), 0
	create := func(id string) (*triggerOutcome, *runRequestError) {
		host := byID[id]
		if host == nil {
			return nil, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Host not found"}}
		}
		busy, err := h.patchRuns.HostHasActiveRun(r.Context(), id)
		if err != nil {
			h.log.Error("patching: bulk active run lookup failed", "host_id", id, "error", err)
			return nil, serverRunError("Failed to check the host's patch runs")
		}
		if busy {
			return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": activePatchRunMessage, "code": activeRunCode}}
		}
		body, e := bodyFor(host)
		if e != nil {
			return nil, e
		}
		body.HostID = id
		return h.createTriggeredRun(r, host, body, &batch.ID, time.Duration((offset+created)*int(batch.StaggerSeconds))*time.Second)
	}
	for _, id := range ids {
		out, e := create(id)
		if e == nil {
			created++
		}
		runs = append(runs, batchRun{hostID: id, out: out, refusal: e})
	}
	return runs
}

// resolveBatch creates a batch, or checks that batch_id names an unfinished one the caller created in this context,
// then reserves one stagger position per host so parallel calls never share an offset.
func (h *PatchingHandler) resolveBatch(r *http.Request, requested *string, maxConcurrent, stagger, hosts int) (*db.PatchBatch, int, *runRequestError) {
	ctx := r.Context()
	userID := requestUserID(r)
	var id string
	if requested == nil {
		id = uuid.New().String()
		if err := h.patchRuns.CreateBatch(ctx, id, userID, maxConcurrent, stagger); err != nil {
			h.log.Error("patching: create batch failed", "error", err)
			return nil, 0, serverRunError("Failed to create patch batch")
		}
	} else {
		if !isValidPatchUUID(*requested) {
			return nil, 0, badRunRequest("batch_id must be a valid batch ID")
		}
		id = *requested
	}
	b, err := h.patchRuns.GetBatch(ctx, id)
	if err != nil {
		h.log.Error("patching: load batch failed", "error", err)
		return nil, 0, serverRunError("Failed to load patch batch")
	}
	if b == nil {
		return nil, 0, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Patch batch not found"}}
	}
	if requested != nil {
		if b.CreatedByUserID == nil || userID == nil || *b.CreatedByUserID != *userID {
			return nil, 0, &runRequestError{Status: http.StatusForbidden, Body: map[string]interface{}{"error": "You can only add hosts to a patch batch you started"}}
		}
		open, err := h.patchRuns.BatchHasOpenWork(ctx, b.ID)
		if err != nil {
			h.log.Error("patching: batch state lookup failed", "error", err)
			return nil, 0, serverRunError("Failed to load patch batch")
		}
		if !open {
			return nil, 0, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": "This patch batch has finished; start a new one"}}
		}
	}
	first, err := h.patchRuns.ReserveBatchSlots(ctx, b.ID, hosts)
	if err != nil {
		h.log.Error("patching: reserve batch slots failed", "error", err)
		return nil, 0, serverRunError("Failed to update patch batch")
	}
	return b, first, nil
}

type triggerBody struct {
	HostID           string        `json:"host_id"`
	PatchType        string        `json:"patch_type"`
	PackageName      string        `json:"package_name"`
	PackageNames     []string      `json:"package_names"`
	DryRun           bool          `json:"dry_run"`
	PendingApproval  bool          `json:"pending_approval"`
	ScheduleOverride string        `json:"schedule_override"`
	WindowsScope     *windowsScope `json:"windows_scope"`
	MacOSScope       *macOSScope   `json:"macos_scope"`
	RebootPolicy     string        `json:"reboot_policy"`
	retryOf          *string
	// passedDryRun is the dry run that this run uses up.
	passedDryRun *string
}

func (b *triggerBody) validate() *runRequestError {
	if b.PatchType != "patch_all" && b.PatchType != "patch_package" {
		return badRunRequest("patch_type must be patch_all or patch_package")
	}
	if b.DryRun && b.PendingApproval {
		return badRunRequest("dry_run and pending_approval are mutually exclusive")
	}
	if b.RebootPolicy == "" {
		b.RebootPolicy = store.RebootPolicyNever
	}
	if !store.ValidRebootPolicy(b.RebootPolicy) {
		return badRunRequest("reboot_policy must be never, if_required or always")
	}
	return nil
}

type triggerOutcome struct {
	PatchRunID      string
	JobID           string
	RunAt           time.Time
	Delayed         bool
	PendingApproval bool
	Status          string
	// FourEyes is "approval_required" when the host's policy turned the run into one awaiting approval.
	FourEyes string
	// SelfApproved is set when approval was asked for but no one else could give it, so the requester approved it.
	SelfApproved bool
	// NotReady is why the run may patch without the snapshot its policy asks for.
	NotReady *hypervisor.Reason
}

func serverRunError(msg string) *runRequestError {
	return &runRequestError{Status: http.StatusInternalServerError, Body: map[string]interface{}{"error": msg}}
}

// runOrigin says who asked for a run and in which context. fixed, when set, replaces the host policy's
// manual timing and snapshot (the policy scheduler decides both itself).
type runOrigin struct {
	by          *string
	contextHost string
	// request is set for a run a person asked for directly, not with an API credential; only such a run can be approved by its requester on submission.
	request  *http.Request
	fixed    *fixedRunTiming
	runID    string
	review   func(runReview) *runRequestError
	deadline *time.Time
}

type runReview struct {
	host             *models.Host
	body             *triggerBody
	pkgNames         []string
	opts             *store.CreateRunOpts
	policyID         *string
	policySnapshot   []byte
	approvalRequired bool
	policyRunAt      time.Time
	notReady         *hypervisor.Reason
}

type fixedRunTiming struct {
	runID      string
	claim      *store.PolicyClaim
	deadline   *time.Time
	runOptions []byte
	// packageVersions pins the run's packages, name to version, as JSON.
	packageVersions []byte
	delay           time.Duration
	policyName      string
	snapshot        []byte
}

// createTriggeredRun validates body against host, creates the run and queues it.
// extraDelay postpones dispatch on top of the host policy's timing; batchID ties the run to a bulk trigger.
func (h *PatchingHandler) createTriggeredRun(r *http.Request, host *models.Host, body *triggerBody, batchID *string, extraDelay time.Duration) (*triggerOutcome, *runRequestError) {
	origin := runOrigin{by: requestUserID(r), contextHost: hostFromRequest(r), request: r}
	if credential, _ := apiscope.CredentialOf(r.Context()); credential != nil {
		origin.request = nil
	}
	return h.createRun(r.Context(), host, body, batchID, extraDelay, origin)
}

func (h *PatchingHandler) createRun(ctx context.Context, host *models.Host, body *triggerBody, batchID *string, extraDelay time.Duration, origin runOrigin) (*triggerOutcome, *runRequestError) {
	if e := selectedPatchRefusal(host, body.PatchType); e != nil {
		return nil, e
	}
	windows := store.IsWindowsOSType(host.OSType)

	if body.DryRun && body.PatchType != "patch_package" && !patchAllDryRunSupported(host) {
		return nil, badRunRequest("dry_run is only supported for patch_package")
	}
	if e := patchLicenceRefusalError(ctx, host); e != nil {
		return nil, e
	}

	var pkgName *string
	var pkgNames []string
	var createOpts *store.CreateRunOpts
	if windows {
		names := body.PackageNames
		if len(names) == 0 && body.PackageName != "" {
			names = []string{body.PackageName}
		}
		plan, reqErr, err := h.validateWindowsRun(ctx, host.ID, host.AgentVersion, body.PatchType, names, body.WindowsScope)
		if err != nil {
			h.log.Error("patching: resolve windows targets error", "host_id", host.ID, "error", err)
			return nil, serverRunError("Failed to resolve patch targets")
		}
		if reqErr != nil {
			return nil, reqErr
		}
		if body.PatchType == "patch_package" {
			pkgNames = itemTitles(plan.Items)
		}
		createOpts = &store.CreateRunOpts{
			Items:                 plan.Items,
			WindowsIncludeUpdates: plan.IncludeUpdates,
			WindowsIncludeApps:    plan.IncludeApps,
		}
	} else if scope, reqErr := resolveMacOSScope(host, body.PatchType, body.MacOSScope); reqErr != nil {
		return nil, reqErr
	} else if verr := macOSScopeAgentVersionError(host.AgentVersion, scope); verr != nil {
		return nil, verr
	} else if scope != nil {
		createOpts = &store.CreateRunOpts{MacOSScope: scope}
	} else if body.PatchType == "patch_package" {
		validName := packageNameValidator(host)
		switch {
		case len(body.PackageNames) > 0:
			for _, n := range body.PackageNames {
				if !validName(n) {
					return nil, badRunRequest("Every package_names entry must be a valid package name")
				}
			}
			if len(body.PackageNames) > maxPatchTargets {
				return nil, badRunRequest("package_names limited to 100 packages per run")
			}
			pkgNames = body.PackageNames
		case body.PackageName != "" && validName(body.PackageName):
			name := body.PackageName
			pkgName = &name
		default:
			return nil, badRunRequest("Valid package_name or non-empty package_names is required for patch_package")
		}
	}
	if createOpts == nil {
		createOpts = &store.CreateRunOpts{}
	}
	createOpts.RebootPolicy = body.RebootPolicy
	createOpts.BatchID = batchID
	createOpts.RetryOf = body.retryOf
	createOpts.ValidationRunID = body.passedDryRun
	createOpts.APICredentialID, createOpts.APICredentialName = apiscope.CredentialOf(ctx)
	if origin.fixed != nil {
		createOpts.PolicyClaim = origin.fixed.claim
		createOpts.DispatchDeadline = origin.fixed.deadline
		createOpts.RunOptions = origin.fixed.runOptions
		createOpts.PackageVersions = origin.fixed.packageVersions
	} else if origin.deadline != nil {
		createOpts.DispatchDeadline = origin.deadline
	}
	var clientEnd *time.Time
	if !body.DryRun {
		end, e := h.ClientWindowEnd(ctx, host.ID)
		if e != nil {
			return nil, e
		}
		clientEnd = end
	}
	fourEyes := ""
	selfApproved := false
	if origin.by != nil && *origin.by != "" {
		must, err := h.approverMustDiffer(ctx, host.ID)
		if err != nil {
			h.log.Error("patching: could not resolve the host policy for approval", "host_id", host.ID, "error", err)
			return nil, serverRunError("Failed to check whether this run needs approval")
		}
		createOpts.ApprovalRequired = &must
		createOpts.ApprovalRecheck = func(ctx context.Context, q *db.Queries) error {
			now, err := h.approverMustDifferOn(ctx, q, host.ID)
			if err != nil {
				return err
			}
			if now != must {
				return store.ErrApprovalRuleChanged
			}
			return nil
		}
		if must && !body.DryRun {
			body.PendingApproval = true
			fourEyes = fourEyesApprovalRequired
		} else if !must && body.PendingApproval && origin.request != nil && h.audit != nil {
			only, err := h.onlyApprover(ctx, *origin.by, body.RebootPolicy)
			if err != nil {
				h.log.Error("patching: could not check who else can approve", "host_id", host.ID, "error", err)
				return nil, serverRunError("Failed to check who can approve this run")
			}
			if only {
				body.PendingApproval = false
				selfApproved = true
				createOpts.ApprovedByUserID = origin.by
			}
		}
	}

	var runAt time.Time
	var policyID, policyNamePtr *string
	var policySnapshot []byte
	if origin.fixed != nil {
		runAt = time.Now().Add(origin.fixed.delay)
		policyNamePtr, policySnapshot = &origin.fixed.policyName, origin.fixed.snapshot
	} else {
		timing, err := h.manualRunTiming(ctx, host.ID)
		if err != nil {
			h.log.Error("patching: could not read the host policy's timing", "host_id", host.ID, "error", err)
			return nil, serverRunError(policyLoadFailed)
		}
		if timing.err != nil && origin.review != nil {
			return nil, badRunRequest(timing.assistantProblem())
		}
		if e := timing.refusal(); e != nil && !body.DryRun && !body.PendingApproval && body.ScheduleOverride != "immediate" {
			return nil, e
		}
		runAt = timing.runAt
		policyID, policyNamePtr, policySnapshot = timing.idPtr(), timing.namePtr(), timing.snapshot(body.ScheduleOverride == "immediate" && !body.DryRun && !body.PendingApproval)
	}
	policyRunAt := runAt
	delay := time.Until(runAt)
	// Dry runs fire at once and pending-approval runs wait for ApproveRun, so neither takes the policy delay.
	if delay < 0 || body.DryRun || body.PendingApproval || body.ScheduleOverride == "immediate" {
		delay = 0
	}
	if !body.PendingApproval {
		delay += extraDelay
	}
	delay = delay.Truncate(time.Millisecond)
	switch {
	case delay == 0:
		runAt = time.Now()
	case extraDelay > 0 && !body.PendingApproval:
		runAt = time.Now().Add(delay)
	}
	if clientEnd != nil && !body.PendingApproval {
		if runAt.After(*clientEnd) {
			return nil, windowEndsFirst(*clientEnd)
		}
		createOpts.DispatchDeadline = clientEnd
	}

	patchRunID := uuid.New().String()
	if origin.fixed != nil && origin.fixed.runID != "" {
		patchRunID = origin.fixed.runID
	} else if origin.runID != "" {
		patchRunID = origin.runID
	}
	jobID := patchRunJobIDPrefix + patchRunID
	var scheduledAt *time.Time
	if delay > 0 {
		scheduledAt = &runAt
	}
	plan, e := h.snapshotPlan(ctx, origin.contextHost, host.ID, body.DryRun)
	if e != nil {
		return nil, e
	}
	createOpts.Actions = plan.actions
	if origin.review != nil {
		if e := origin.review(runReview{host: host, body: body, pkgNames: pkgNames, opts: createOpts, policyID: policyID, policySnapshot: policySnapshot, approvalRequired: fourEyes != "", policyRunAt: policyRunAt, notReady: plan.reason}); e != nil {
			return nil, e
		}
	}
	var selfMeta map[string]any
	if selfApproved {
		selfMeta = map[string]any{"patch_run_id": patchRunID, "host_id": host.ID, "patch_type": body.PatchType, "four_eyes": fourEyesNotRequired,
			"requested_by": *origin.by, "self_approved": true, "reason": selfApprovedReason}
		if policyID != nil {
			selfMeta["policy_id"] = *policyID
		}
		entry := newAuditEntry(origin.request, auditEventPatchRunApproved, *origin.by, "", true, selfMeta)
		createOpts.Audit = &entry
	}
	status := "queued"
	switch {
	case body.PendingApproval:
		createOpts.InitialStatus = "pending_approval"
		status = "pending_approval"
	case body.DryRun:
		status = "pending_validation"
	case scheduledAt != nil:
		status = "scheduled"
	}
	_, err := h.patchRuns.CreateRun(ctx, patchRunID, host.ID, jobID, body.PatchType, pkgName, pkgNames, origin.by, body.DryRun, scheduledAt, nil, policyNamePtr, policySnapshot, createOpts)
	if errors.Is(err, store.ErrHostHasActivePatchRun) {
		return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": activePatchRunMessage, "code": activeRunCode}}
	}
	if errors.Is(err, store.ErrPolicyClaimLost) {
		return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": err.Error(), "code": policyClaimLostCode}}
	}
	if errors.Is(err, store.ErrApprovalRuleChanged) {
		return nil, &runRequestError{Status: http.StatusConflict, Body: map[string]interface{}{"error": approvalRuleChangedMessage, "code": approvalRuleChangedCode}}
	}
	if errors.Is(err, clientscope.ErrAccessChanged) {
		return nil, accessChanged()
	}
	if errors.Is(err, store.ErrRunAlreadyRetried) {
		return nil, alreadyRetried(nil)
	}
	if errors.Is(err, store.ErrRunNotRetryable) {
		return nil, notRetryable()
	}
	if errors.Is(err, store.ErrRetrySourceNotFound) {
		return nil, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Patch run not found"}}
	}
	if errors.Is(err, store.ErrDryRunNotUsable) {
		return nil, dryRunNotUsable()
	}
	if errors.Is(err, store.ErrPatchRunHostNotFound) || errors.Is(err, store.ErrOutsideHostGroups) {
		return nil, &runRequestError{Status: http.StatusNotFound, Body: map[string]interface{}{"error": "Host not found"}}
	}
	if err != nil {
		h.log.Error("patching: create run error", "error", err)
		return nil, serverRunError("Failed to create patch run")
	}
	out := &triggerOutcome{PatchRunID: patchRunID, JobID: jobID, RunAt: runAt, Delayed: delay > 0, PendingApproval: body.PendingApproval, Status: status, FourEyes: fourEyes, SelfApproved: selfApproved, NotReady: plan.reason}
	if body.PendingApproval {
		return out, nil
	}

	task, err := queue.NewRunPatchTask(queue.RunPatchPayload{
		HostID:       host.ID,
		Host:         origin.contextHost,
		ApiID:        host.ApiID,
		PatchRunID:   patchRunID,
		PatchType:    body.PatchType,
		PackageName:  pkgName,
		PackageNames: pkgNames,
		DryRun:       body.DryRun,
		PolicyBatch:  origin.fixed != nil && batchID != nil,
	})
	if err != nil {
		h.log.Error("patching: create task error", "error", err)
		h.unqueuedSelfApproval(origin, selfMeta, h.cancelOrphanedTrigger(ctx, host.ID, patchRunID, body.retryOf, body.passedDryRun))
		return nil, serverRunError("Patch queue is not available")
	}
	opts := []asynq.Option{}
	if delay > 0 {
		opts = append(opts, asynq.ProcessIn(delay))
	}
	if _, err := h.queueClient.Enqueue(task, opts...); err != nil {
		h.log.Error("patching: enqueue error", "error", err)
		h.unqueuedSelfApproval(origin, selfMeta, h.cancelOrphanedTrigger(ctx, host.ID, patchRunID, body.retryOf, body.passedDryRun))
		return nil, serverRunError("Failed to queue patch")
	}
	if selfApproved {
		h.notifySelfApproved(ctx, host, patchRunID, body.PatchType)
	}
	return out, nil
}

// unqueuedSelfApproval records that a run approved in its requester's name never reached the queue.
func (h *PatchingHandler) unqueuedSelfApproval(origin runOrigin, meta map[string]any, cancelErr error) {
	if meta == nil {
		return
	}
	failed := maps.Clone(meta)
	failed["error"], failed["run_outcome"] = "the approved run could not be queued and was cancelled", "cancelled"
	if cancelErr != nil {
		failed["error"], failed["run_outcome"] = "the approved run could not be queued, and cancelling it failed: it is left queued", "orphaned"
	}
	h.auditApproval(origin.request, origin.by, false, failed)
}

func (h *PatchingHandler) notifySelfApproved(ctx context.Context, host *models.Host, runID, patchType string) {
	d := hostctx.DBFromContext(ctx)
	if h.notify == nil || d == nil {
		return
	}
	hostName := host.FriendlyName
	if hostName == "" && host.Hostname != nil {
		hostName = *host.Hostname
	}
	h.notify.EmitEvent(ctx, d, hostctx.TenantHostKey(ctx), notifications.Event{
		Type:          "patch_run_approved",
		Severity:      alerts.ResolveSeverity(ctx, d, "patch_run_approved", "informational"),
		Title:         fmt.Sprintf("Patch Run Approved - %s", hostName),
		Message:       fmt.Sprintf("Patch run approved for host %s by the person who asked for it, as no one else can approve it.", hostName),
		ReferenceType: "patch_run",
		ReferenceID:   runID,
		Metadata: map[string]interface{}{
			"host_id":       host.ID,
			"host_name":     hostName,
			"patch_type":    patchType,
			"self_approved": true,
			"reason":        selfApprovedReason,
		},
	})
}

// ListPolicies returns GET /patching/policies.
func (h *PatchingHandler) ListPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := h.patchPolicies.List(r.Context())
	if err != nil {
		h.log.Error("patching: policies list error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load policies"})
		return
	}
	// Include counts for assignments and exclusions
	out := make([]map[string]interface{}, len(policies))
	for i, p := range policies {
		assignments, _ := h.assignments.ListByPolicy(r.Context(), p.ID)
		exclusions, _ := h.exclusions.ListByPolicy(r.Context(), p.ID)
		out[i] = map[string]interface{}{
			"id":               p.ID,
			"name":             p.Name,
			"description":      p.Description,
			"patch_delay_type": p.PatchDelayType,
			"delay_minutes":    p.DelayMinutes,
			"fixed_time_utc":   p.FixedTimeUtc,
			"timezone":         p.Timezone,
			"created_at":       pgTimeToISO(p.CreatedAt),
			"updated_at":       pgTimeToISO(p.UpdatedAt),
			"_count":           map[string]int{"assignments": len(assignments), "exclusions": len(exclusions)},
		}
	}
	JSON(w, http.StatusOK, out)
}

// GetPolicy returns GET /patching/policies/:id.
func (h *PatchingHandler) GetPolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	policy, err := h.patchPolicies.GetByID(r.Context(), id)
	if err != nil || policy == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Policy not found"})
		return
	}
	assignments, _ := h.assignments.ListByPolicy(r.Context(), id)
	exclRows, _ := h.exclusions.ListByPolicy(r.Context(), id)
	exclusions := make([]map[string]interface{}, len(exclRows))
	for i, e := range exclRows {
		exclusions[i] = map[string]interface{}{
			"id":         e.ID,
			"host_id":    e.HostID,
			"created_at": pgTimeToISO(e.CreatedAt),
			"updated_at": pgTimeToISO(e.UpdatedAt),
			"hosts": map[string]interface{}{
				"id":            e.HostID,
				"friendly_name": e.HostFriendlyName,
				"hostname":      e.HostHostname,
			},
		}
	}
	assignmentsResp := make([]map[string]interface{}, len(assignments))
	for i, a := range assignments {
		assignmentsResp[i] = map[string]interface{}{
			"id":          a.ID,
			"target_type": a.TargetType,
			"target_id":   a.TargetID,
			"created_at":  pgTimeToISO(a.CreatedAt),
			"updated_at":  pgTimeToISO(a.UpdatedAt),
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"id":               policy.ID,
		"name":             policy.Name,
		"description":      policy.Description,
		"patch_delay_type": policy.PatchDelayType,
		"delay_minutes":    policy.DelayMinutes,
		"fixed_time_utc":   policy.FixedTimeUtc,
		"timezone":         policy.Timezone,
		"created_at":       pgTimeToISO(policy.CreatedAt),
		"updated_at":       pgTimeToISO(policy.UpdatedAt),
		"assignments":      assignmentsResp,
		"exclusions":       exclusions,
	})
}

// validatePolicyInput enforces shared rules for CreatePolicy and UpdatePolicy.
// Returns a 400 error string when input is malformed; empty string on success.
// fixed_time_utc must parse as HH:MM or HH:MM:SS (range-validated). The
// per-policy timezone field is intentionally accepted but ignored — see
// CreatePolicy / UpdatePolicy where it is forced to nil before persistence.
func validatePolicyInput(name, patchDelayType string, delayMinutes *int32, fixedTimeUtc *string) string {
	if name == "" {
		return "name is required"
	}
	if patchDelayType != "immediate" && patchDelayType != "delayed" && patchDelayType != "fixed_time" {
		return "patch_delay_type must be immediate, delayed, or fixed_time"
	}
	if patchDelayType == "delayed" && (delayMinutes == nil || *delayMinutes < 0) {
		return "delay_minutes is required for delayed policy"
	}
	if patchDelayType == "fixed_time" {
		if fixedTimeUtc == nil || *fixedTimeUtc == "" {
			return "fixed_time_utc is required for fixed_time policy"
		}
		if _, _, _, err := store.ParseHHMM(*fixedTimeUtc); err != nil {
			return "fixed_time_utc must be HH:MM or HH:MM:SS"
		}
	}
	return ""
}

// CreatePolicy handles POST /patching/policies.
func (h *PatchingHandler) CreatePolicy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name           string  `json:"name"`
		Description    string  `json:"description"`
		PatchDelayType string  `json:"patch_delay_type"`
		DelayMinutes   *int32  `json:"delay_minutes"`
		FixedTimeUtc   *string `json:"fixed_time_utc"`
		// Timezone is accepted for backward compatibility with older clients
		// but ignored — fixed-time scheduling now uses the org-resolved
		// timezone. The DB column is persisted as NULL.
		Timezone *string `json:"timezone"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if msg := validatePolicyInput(body.Name, body.PatchDelayType, body.DelayMinutes, body.FixedTimeUtc); msg != "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	if body.Timezone != nil && *body.Timezone != "" {
		// Make the silent deprecation observable. The submitted value comes
		// from an authenticated can_manage_patching user, so logging it is
		// fine; slog escapes control chars in attribute values.
		h.log.Info("patching: ignoring deprecated per-policy timezone on create",
			"policy_name", body.Name, "submitted_timezone", *body.Timezone)
	}

	id, err := h.patchPolicies.Create(r.Context(), body.Name, body.Description, body.PatchDelayType, body.DelayMinutes, body.FixedTimeUtc, nil)
	if err != nil {
		h.log.Error("patching: create policy error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to create policy"})
		return
	}
	policy, _ := h.patchPolicies.GetByID(r.Context(), id)
	resp := map[string]interface{}{
		"id":               id,
		"name":             body.Name,
		"description":      body.Description,
		"patch_delay_type": body.PatchDelayType,
		"delay_minutes":    body.DelayMinutes,
		"fixed_time_utc":   body.FixedTimeUtc,
		"timezone":         nil,
		"created_at":       time.Now().UTC().Format(time.RFC3339),
		"updated_at":       time.Now().UTC().Format(time.RFC3339),
	}
	if policy != nil {
		resp["created_at"] = pgTimeToISO(policy.CreatedAt)
		resp["updated_at"] = pgTimeToISO(policy.UpdatedAt)
	}
	JSON(w, http.StatusCreated, resp)
}

// UpdatePolicy handles PUT /patching/policies/:id.
func (h *PatchingHandler) UpdatePolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	var body struct {
		Name           string  `json:"name"`
		Description    string  `json:"description"`
		PatchDelayType string  `json:"patch_delay_type"`
		DelayMinutes   *int32  `json:"delay_minutes"`
		FixedTimeUtc   *string `json:"fixed_time_utc"`
		// Timezone is accepted for backward compatibility but ignored — see
		// CreatePolicy. The DB column is overwritten with NULL on every
		// update so the column eventually drains across the fleet.
		Timezone *string `json:"timezone"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if msg := validatePolicyInput(body.Name, body.PatchDelayType, body.DelayMinutes, body.FixedTimeUtc); msg != "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": msg})
		return
	}
	if body.Timezone != nil && *body.Timezone != "" {
		h.log.Info("patching: ignoring deprecated per-policy timezone on update",
			"policy_id", id, "submitted_timezone", *body.Timezone)
	}

	if err := h.patchPolicies.Update(r.Context(), id, body.Name, body.Description, body.PatchDelayType, body.DelayMinutes, body.FixedTimeUtc, nil); err != nil {
		h.log.Error("patching: update policy error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to update policy"})
		return
	}
	policy, _ := h.patchPolicies.GetByID(r.Context(), id)
	resp := map[string]interface{}{
		"id":               id,
		"name":             body.Name,
		"description":      body.Description,
		"patch_delay_type": body.PatchDelayType,
		"delay_minutes":    body.DelayMinutes,
		"fixed_time_utc":   body.FixedTimeUtc,
		"timezone":         nil,
	}
	if policy != nil {
		resp["created_at"] = pgTimeToISO(policy.CreatedAt)
		resp["updated_at"] = pgTimeToISO(policy.UpdatedAt)
	}
	JSON(w, http.StatusOK, resp)
}

// DeletePolicy handles DELETE /patching/policies/:id.
func (h *PatchingHandler) DeletePolicy(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	if err := h.patchPolicies.Delete(r.Context(), id); err != nil {
		h.log.Error("patching: delete policy error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to delete policy"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListPolicyAssignments returns GET /patching/policies/:id/assignments.
func (h *PatchingHandler) ListPolicyAssignments(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "id")
	if !isValidPatchUUID(policyID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	assignments, err := h.assignments.ListByPolicy(r.Context(), policyID)
	if err != nil {
		h.log.Error("patching: list assignments error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load assignments"})
		return
	}
	out := make([]map[string]interface{}, len(assignments))
	for i, a := range assignments {
		out[i] = map[string]interface{}{
			"id":          a.ID,
			"target_type": a.TargetType,
			"target_id":   a.TargetID,
			"created_at":  pgTimeToISO(a.CreatedAt),
			"updated_at":  pgTimeToISO(a.UpdatedAt),
		}
	}
	JSON(w, http.StatusOK, out)
}

// AddPolicyAssignment handles POST /patching/policies/:id/assignments.
func (h *PatchingHandler) AddPolicyAssignment(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "id")
	if !isValidPatchUUID(policyID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	var body struct {
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if body.TargetType != "host" && body.TargetType != "host_group" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "target_type must be host or host_group"})
		return
	}
	if body.TargetID == "" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "target_id is required"})
		return
	}
	id, err := h.assignments.Create(r.Context(), policyID, body.TargetType, body.TargetID)
	if err != nil {
		h.log.Error("patching: add assignment error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to add assignment"})
		return
	}
	a, _ := h.assignments.GetByID(r.Context(), id)
	resp := map[string]interface{}{
		"id":          id,
		"target_type": body.TargetType,
		"target_id":   body.TargetID,
	}
	if a != nil {
		resp["created_at"] = pgTimeToISO(a.CreatedAt)
		resp["updated_at"] = pgTimeToISO(a.UpdatedAt)
	}
	JSON(w, http.StatusCreated, resp)
}

// RemovePolicyAssignment handles DELETE /patching/policies/:id/assignments/:assignmentId.
func (h *PatchingHandler) RemovePolicyAssignment(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "id")
	assignmentID := chi.URLParam(r, "assignmentId")
	if !isValidPatchUUID(policyID) || !isValidPatchUUID(assignmentID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
		return
	}
	a, _ := h.assignments.GetByID(r.Context(), assignmentID)
	if a == nil || a.PatchPolicyID != policyID {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Assignment not found"})
		return
	}
	if err := h.assignments.Delete(r.Context(), assignmentID); err != nil {
		h.log.Error("patching: remove assignment error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to remove assignment"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AddPolicyExclusion handles POST /patching/policies/:id/exclusions.
func (h *PatchingHandler) AddPolicyExclusion(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "id")
	if !isValidPatchUUID(policyID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	var body struct {
		HostID string `json:"host_id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if body.HostID == "" || !isValidPatchUUID(body.HostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Valid host_id is required"})
		return
	}
	id, err := h.exclusions.Create(r.Context(), policyID, body.HostID)
	if err != nil {
		h.log.Error("patching: add exclusion error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to add exclusion"})
		return
	}
	JSON(w, http.StatusCreated, map[string]interface{}{
		"id":         id,
		"host_id":    body.HostID,
		"created_at": time.Now().UTC().Format(time.RFC3339),
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	})
}

// RemovePolicyExclusion handles DELETE /patching/policies/:id/exclusions/:hostId.
func (h *PatchingHandler) RemovePolicyExclusion(w http.ResponseWriter, r *http.Request) {
	policyID := chi.URLParam(r, "id")
	hostID := chi.URLParam(r, "hostId")
	if !isValidPatchUUID(policyID) || !isValidPatchUUID(hostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid ID"})
		return
	}
	if err := h.exclusions.Delete(r.Context(), policyID, hostID); err != nil {
		h.log.Error("patching: remove exclusion error", "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to remove exclusion"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func pgTimeToISO(t pgtype.Timestamp) string {
	if t.Valid {
		return t.Time.UTC().Format(time.RFC3339)
	}
	return ""
}

// runStopping reports whether a run was asked to stop and the agent has not reported yet that the package manager ended.
func runStopping(status string, agentEndPending, dryRun bool) bool {
	return agentEndPending && !dryRun && (status == "running" || status == "cancelled")
}

func patchRunToResponse(r *db.GetPatchRunByIDRow) map[string]interface{} {
	m := map[string]interface{}{
		"stopping":              runStopping(r.Status, r.AgentEndPending, r.DryRun),
		"id":                    r.ID,
		"host_id":               r.HostID,
		"job_id":                r.JobID,
		"patch_type":            r.PatchType,
		"package_name":          r.PackageName,
		"status":                r.Status,
		"shell_output":          r.ShellOutput,
		"error_message":         r.ErrorMessage,
		"started_at":            pgTimeToISO(r.StartedAt),
		"completed_at":          pgTimeToISO(r.CompletedAt),
		"scheduled_at":          pgTimeToISO(r.ScheduledAt),
		"created_at":            pgTimeToISO(r.CreatedAt),
		"updated_at":            pgTimeToISO(r.UpdatedAt),
		"triggered_by_username": r.TriggeredByUsername,
		"approved_by_username":  r.ApprovedByUsername,
		"dry_run":               r.DryRun,
		"validation_run_id":     r.ValidationRunID,
		"policy_id":             runPolicyID(r),
		"policy_name":           r.PolicyName,
		"reboot_required":       r.RebootRequired,
		"reboot_policy":         r.RebootPolicy,
		"batch_id":              r.BatchID,
		"retried_as_run_id":     r.RetriedAsRunID,
		"api_credential_id":     r.ApiCredentialID,
		"api_credential_name":   r.ApiCredentialName,
		"windows_scope":         windowsScopeResponse(r.WindowsIncludeUpdates, r.WindowsIncludeApps),
		"macos_scope":           macOSScopeResponse(r.MacosScope),
		"failure":               runFailure(r.Status, r.FailureCause, r.FailureEvidence, r.ErrorMessage, r.ShellOutput),
	}
	setDeclineFields(m, r.DeclinedByUsername, r.DeclinedAt, r.DeclineReason)
	if len(r.PolicySnapshot) > 0 {
		var snap map[string]interface{}
		if json.Unmarshal(r.PolicySnapshot, &snap) == nil {
			m["policy_snapshot"] = snap
		}
	}
	if len(r.PackageNames) > 0 {
		var names []string
		_ = json.Unmarshal(r.PackageNames, &names)
		m["package_names"] = names
	}
	if len(r.PackagesAffected) > 0 {
		var pkgs []string
		_ = json.Unmarshal(r.PackagesAffected, &pkgs)
		m["packages_affected"] = pkgs
	}
	setPackagesRemoved(m, r.ShellOutput)
	m["hosts"] = map[string]interface{}{
		"id":            r.HostID,
		"friendly_name": r.HostFriendlyName,
		"hostname":      r.HostHostname,
		"os_type":       r.HostOsType,
	}
	return m
}

func (h *PatchingHandler) attachPackageIDs(ctx context.Context, runs []map[string]interface{}) {
	ids, err := h.patchRuns.PackageIDsByName(ctx, uniqueRunPackageNames(runs))
	if err != nil {
		h.log.Warn("patching: package ID lookup failed", "error", err)
		return
	}
	setRunPackageIDs(runs, ids)
}

// attachDryRunUse says which run came of an approved dry run, and whether nobody approved it because a run used it directly.
func (h *PatchingHandler) attachDryRunUse(ctx context.Context, runs []map[string]interface{}) {
	byID, ids := map[string][]map[string]interface{}{}, []string{}
	for _, m := range runs {
		if id, _ := m["id"].(string); m["dry_run"] == true && m["status"] == "approved" {
			byID[id], ids = append(byID[id], m), append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	used, err := h.patchRuns.ApprovedDryRuns(ctx, ids)
	if err != nil {
		h.log.Warn("patching: could not read which runs came of dry runs", "error", err)
		return
	}
	for _, u := range used {
		for _, m := range byID[u.ID] {
			m["used_by_run_id"] = strOrNil(u.UsedByRunID)
			m["used_without_approval"] = u.WithoutApproval
		}
	}
}

func uniqueRunPackageNames(runs []map[string]interface{}) []string {
	seen := make(map[string]struct{})
	var names []string
	for _, m := range runs {
		for _, n := range runPackageNames(m) {
			if _, ok := seen[n]; !ok {
				seen[n] = struct{}{}
				names = append(names, n)
			}
		}
	}
	return names
}

func setRunPackageIDs(runs []map[string]interface{}, ids map[string]string) {
	for _, m := range runs {
		own := make(map[string]string)
		for _, n := range runPackageNames(m) {
			if id, ok := ids[n]; ok {
				own[n] = id
			}
		}
		m["package_ids"] = own
	}
}

func runPackageNames(m map[string]interface{}) []string {
	var out []string
	if p, ok := m["package_name"].(*string); ok && p != nil && *p != "" {
		out = append(out, *p)
	}
	for _, key := range []string{"package_names", "packages_affected"} {
		if names, ok := m[key].([]string); ok {
			out = append(out, names...)
		}
	}
	return out
}

func windowsScopeResponse(updates, apps *bool) map[string]bool {
	if updates == nil && apps == nil {
		return nil
	}
	return map[string]bool{
		"updates": updates == nil || *updates,
		"apps":    apps == nil || *apps,
	}
}

func pgTimeToISOPtr(t pgtype.Timestamp) *string {
	if !t.Valid {
		return nil
	}
	s := t.Time.UTC().Format(time.RFC3339)
	return &s
}

func patchRunItemsToResponse(items []db.PatchRunItem) []map[string]interface{} {
	out := make([]map[string]interface{}, len(items))
	for i, it := range items {
		out[i] = map[string]interface{}{
			"id":              it.ID,
			"kind":            it.Kind,
			"identifier":      it.Identifier,
			"revision_number": it.RevisionNumber,
			"title":           it.Title,
			"kb":              it.Kb,
			"status":          it.Status,
			"result_code":     it.ResultCode,
			"hresult":         it.Hresult,
			"exit_code":       it.ExitCode,
			"reboot_required": it.RebootRequired,
			"download_bytes":  it.DownloadBytes,
			"message":         it.Message,
			"started_at":      pgTimeToISOPtr(it.StartedAt),
			"completed_at":    pgTimeToISOPtr(it.CompletedAt),
			"updated_at":      pgTimeToISOPtr(it.UpdatedAt),
		}
	}
	return out
}

// setAffectedPackages adds the names a list has, which can be only the first of a long list, and how many there are.
func setAffectedPackages(m map[string]interface{}, names []byte, count int32) {
	m["packages_affected_count"] = count
	if len(names) > 0 {
		var pkgs []string
		_ = json.Unmarshal(names, &pkgs)
		m["packages_affected"] = pkgs
	}
}

func nonEmptyText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func patchRunsToResponse(rows []db.ListRecentPatchRunsRow) []map[string]interface{} {
	out := make([]map[string]interface{}, len(rows))
	for i, r := range rows {
		m := patchRunRowToMap(r.ID, r.HostID, r.JobID, r.PatchType, r.PackageName, r.PackageNames, r.Status, nonEmptyText(r.ErrorMessage), r.StartedAt, r.CompletedAt, r.ScheduledAt, r.CreatedAt, r.UpdatedAt, r.HostFriendlyName, r.HostHostname, r.HostOsType, r.TriggeredByUsername)
		m["dry_run"] = r.DryRun
		m["stopping"] = runStopping(r.Status, r.AgentEndPending, r.DryRun)
		m["api_credential_id"], m["api_credential_name"] = r.ApiCredentialID, r.ApiCredentialName
		setAffectedPackages(m, r.PackagesAffected, r.PackagesAffectedCount)
		out[i] = m
	}
	return out
}

func patchRunsActiveToResponse(rows []db.ListActivePatchRunsRow) []map[string]interface{} {
	out := make([]map[string]interface{}, len(rows))
	for i, r := range rows {
		m := patchRunRowToMap(r.ID, r.HostID, r.JobID, r.PatchType, r.PackageName, r.PackageNames, r.Status, nonEmptyText(r.ErrorMessage), r.StartedAt, r.CompletedAt, r.ScheduledAt, r.CreatedAt, r.UpdatedAt, r.HostFriendlyName, r.HostHostname, r.HostOsType, r.TriggeredByUsername)
		m["dry_run"] = r.DryRun
		m["stopping"] = runStopping(r.Status, r.AgentEndPending, r.DryRun)
		m["api_credential_id"], m["api_credential_name"] = r.ApiCredentialID, r.ApiCredentialName
		setAffectedPackages(m, r.PackagesAffected, r.PackagesAffectedCount)
		out[i] = m
	}
	return out
}

func patchRunsListToResponse(rows []db.ListPatchRunsRow) []map[string]interface{} {
	out := make([]map[string]interface{}, len(rows))
	for i, r := range rows {
		m := patchRunRowToMap(r.ID, r.HostID, r.JobID, r.PatchType, r.PackageName, r.PackageNames, r.Status, nonEmptyText(r.ErrorMessage), r.StartedAt, r.CompletedAt, r.ScheduledAt, r.CreatedAt, r.UpdatedAt, r.HostFriendlyName, r.HostHostname, r.HostOsType, r.TriggeredByUsername)
		m["dry_run"] = r.DryRun
		m["stopping"] = runStopping(r.Status, r.AgentEndPending, r.DryRun)
		m["api_credential_id"], m["api_credential_name"] = r.ApiCredentialID, r.ApiCredentialName
		m["validation_run_id"] = r.ValidationRunID
		m["windows_scope"] = windowsScopeResponse(r.WindowsIncludeUpdates, r.WindowsIncludeApps)
		m["macos_scope"] = macOSScopeResponse(r.MacosScope)
		m["failure"] = listRunFailure(r.Status, r.FailureCause, r.FailureEvidence, nonEmptyText(r.ErrorMessage))
		setDeclineFields(m, r.DeclinedByUsername, r.DeclinedAt, r.DeclineReason)
		setAffectedPackages(m, r.PackagesAffected, r.PackagesAffectedCount)
		out[i] = m
	}
	return out
}

func patchRunRowToMap(id, hostID, jobID, patchType string, pkgName *string, pkgNames []byte, status string, errMsg *string, startedAt, completedAt, scheduledAt pgtype.Timestamp, createdAt, updatedAt pgtype.Timestamp, hostFriendly, hostHostname, hostOSType, triggeredByUsername *string) map[string]interface{} {
	m := map[string]interface{}{
		"id":                    id,
		"host_id":               hostID,
		"job_id":                jobID,
		"patch_type":            patchType,
		"package_name":          pkgName,
		"status":                status,
		"error_message":         errMsg,
		"started_at":            pgTimeToISO(startedAt),
		"completed_at":          pgTimeToISO(completedAt),
		"scheduled_at":          pgTimeToISO(scheduledAt),
		"created_at":            pgTimeToISO(createdAt),
		"updated_at":            pgTimeToISO(updatedAt),
		"triggered_by_username": triggeredByUsername,
		"hosts": map[string]interface{}{
			"id":            hostID,
			"friendly_name": hostFriendly,
			"hostname":      hostHostname,
			"os_type":       hostOSType,
		},
	}
	if len(pkgNames) > 0 {
		var names []string
		_ = json.Unmarshal(pkgNames, &names)
		m["package_names"] = names
	}
	return m
}

func selectedPatchRefusal(host *models.Host, patchType string) *runRequestError {
	if store.RefusesSelectedPatch(host.PackageManager, patchType) {
		return badRunRequest(store.PacmanSelectedPatchUnsupported)
	}
	return nil
}

type patchLicenceBlock int

const (
	patchLicenceAllowed patchLicenceBlock = iota
	patchLicenceHostRefused
	patchLicenceHostReadOnly
	patchLicenceMacOS
)

func patchLicenceCheck(ctx context.Context, host *models.Host) patchLicenceBlock {
	switch {
	case host == nil:
		return patchLicenceAllowed
	case host.ReadOnlyAt != nil:
		return patchLicenceHostReadOnly
	case host.LicenseRefusedPlatform != nil:
		return patchLicenceHostRefused
	case isMacOSHost(host) && !macOSAgentsEnabled(ctx):
		return patchLicenceMacOS
	}
	return patchLicenceAllowed
}

func refusePatchByLicence(w http.ResponseWriter, r *http.Request, host *models.Host) bool {
	if e := patchLicenceRefusalError(r.Context(), host); e != nil {
		writeRunRequestError(w, e)
		return true
	}
	return false
}

func patchLicenceRefusalError(ctx context.Context, host *models.Host) *runRequestError {
	check := patchLicenceCheck(ctx, host)
	if check != patchLicenceAllowed && clientscope.IsClient(ctx) {
		return hostNotAvailable()
	}
	switch check {
	case patchLicenceHostRefused:
		return &runRequestError{Status: http.StatusPaymentRequired, Body: map[string]interface{}{
			"error":    "The licence refused this host's last check-in, so it cannot be patched",
			"code":     "host_license_refused",
			"platform": *host.LicenseRefusedPlatform,
		}}
	case patchLicenceHostReadOnly:
		return &runRequestError{Status: http.StatusPaymentRequired, Body: readOnlyHostBody()}
	case patchLicenceMacOS:
		return &runRequestError{Status: http.StatusPaymentRequired, Body: macOSAgentsDisabledBody(ctx)}
	}
	return nil
}

// PatchLicenceRefusal explains why the licence stops a patch run on host now, or returns "".
func PatchLicenceRefusal(ctx context.Context, host *models.Host) string {
	switch patchLicenceCheck(ctx, host) {
	case patchLicenceHostRefused:
		return "Refused by the licence: the licence refused this host's last check-in"
	case patchLicenceHostReadOnly:
		return "Refused by the licence: this host is read-only because the plan's host limit is exceeded"
	case patchLicenceMacOS:
		return "Refused by the licence: macOS agents need a licence with the macOS module"
	}
	return ""
}
