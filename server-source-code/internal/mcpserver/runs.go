package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchfailure"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
)

const capEvidence = 400

var runStatusGroups = map[string][]string{
	"active":       {"queued", "pending_validation", "running"},
	"unsuccessful": {"failed", "timed_out", "agent_disconnected"},
}

var runStatuses = []string{
	"unsuccessful", "active", "scheduled", "queued", "pending_validation", "validated", "pending_approval", "approved", "running",
	"completed", "failed", "timed_out", "agent_disconnected", "cancelled", "declined", "skipped", "dry_run_completed",
}

type runsInput struct {
	HostID  string `json:"host_id,omitempty" jsonschema:"Only runs of this host, a UUID from list_hosts"`
	GroupID string `json:"group_id,omitempty" jsonschema:"Only runs of hosts in this group, a UUID from list_host_groups"`
	Status  string `json:"status,omitempty" jsonschema:"Only runs in this status. unsuccessful covers failed, timed_out and agent_disconnected; active covers queued, pending_validation and running"`
	Since   string `json:"since,omitempty" jsonschema:"Only runs from this time on: RFC 3339 with an offset, such as 2027-01-31T18:00:00+01:00, or a date, which means 00:00 UTC. Compared with when the run started; if it never started, when it ended; else when it was created"`
	Until   string `json:"until,omitempty" jsonschema:"Only runs before this time, in the same form as since"`
	DryRun  *bool  `json:"dry_run,omitempty" jsonschema:"Only validation runs, which install nothing (true), or only real runs (false)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"Maximum results (1 to 100; default 50)"`
	Offset  int    `json:"offset,omitempty" jsonschema:"Number of results to skip"`
}

type runText struct {
	HostName    string  `json:"host_name"`
	Hostname    *string `json:"hostname"`
	RequestedBy string  `json:"requested_by,omitempty" jsonschema:"Left out for a run that a policy started"`
	Credential  string  `json:"api_credential,omitempty" jsonschema:"The run was started with the API credential of this name, which belongs to requested_by; that person did not start it by hand"`
	ApprovedBy  string  `json:"approved_by,omitempty"`
	Evidence    *string `json:"failure_evidence,omitempty" jsonschema:"The line that shows the cause. Recognised URLs, addresses and credentials are removed"`
}

type runFacts struct {
	RunID          string     `json:"run_id"`
	HostID         string     `json:"host_id"`
	Status         string     `json:"status"`
	Type           string     `json:"type" jsonschema:"patch_all or patch_package"`
	DryRun         bool       `json:"dry_run" jsonschema:"True: a validation that installs nothing"`
	CreatedAt      time.Time  `json:"created_at"`
	ScheduledAt    *time.Time `json:"scheduled_at"`
	StartedAt      *time.Time `json:"started_at"`
	CompletedAt    *time.Time `json:"completed_at"`
	RebootRequired *bool      `json:"reboot_required"`
	UsedDryRun     bool       `json:"used_without_approval,omitempty" jsonschema:"True: this validation was used for a patch run. Its status is approved, but nobody approved it"`
	FailureCause   string     `json:"failure_cause,omitempty" jsonschema:"Likely cause, such as disk_full, package_manager_locked, network_unreachable, held_packages, repo_auth or unknown"`
}

type runView struct {
	runFacts
	Untrusted runText `json:"untrusted"`
}

type runsOutput struct {
	Runs []runView `json:"runs"`
	pageInfo
	Notice string `json:"untrusted_notice"`
}

type runItemText struct {
	Kind    string  `json:"kind"`
	Status  string  `json:"status"`
	Hresult *string `json:"hresult"`
	Title   string  `json:"title"`
}

type runItem struct {
	ResultCode     *int32      `json:"result_code"`
	ExitCode       *int64      `json:"exit_code"`
	RebootRequired bool        `json:"reboot_required"`
	Untrusted      runItemText `json:"untrusted"`
}

type runOutput struct {
	runFacts
	ApprovedRunID  string     `json:"approved_run_id,omitempty" jsonschema:"The ID asked for, when approval started a new run"`
	UsedRunID      string     `json:"used_validation_run_id,omitempty" jsonschema:"The ID asked for, when that validation was used for a patch run without an approval. This is that patch run"`
	StartDeadline  *time.Time `json:"start_deadline,omitempty" jsonschema:"A run that has not started by then is not started"`
	NextStep       string     `json:"next_step"`
	Items          []runItem  `json:"items"`
	ItemsTruncated bool       `json:"items_truncated"`
	Untrusted      runText    `json:"untrusted"`
	Notice         string     `json:"untrusted_notice"`
}

func parseRunTime(name, value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, value); err == nil {
			t = t.UTC()
			return &t, nil
		}
	}
	return nil, errors.New(name + " must be a time with an offset, such as 2027-01-31T18:00:00+01:00, or a date, such as 2027-01-31")
}

func listPatchRuns(ctx context.Context, c *caller, _ access, in runsInput) (runsOutput, error) {
	const failure = "unable to retrieve patch runs"
	var out runsOutput
	limit, err := page(in.Limit, in.Offset)
	if err != nil {
		return out, err
	}
	f := store.MCPRunFilter{HostID: in.HostID, GroupID: in.GroupID, DryRun: in.DryRun, Limit: limit, Offset: in.Offset}
	if f.Since, err = parseRunTime("since", in.Since); err != nil {
		return out, err
	}
	if f.Until, err = parseRunTime("until", in.Until); err != nil {
		return out, err
	}
	if f.Since != nil && f.Until != nil && !f.Since.Before(*f.Until) {
		return out, errors.New("since must be before until")
	}
	if in.Status != "" {
		f.Statuses = []string{in.Status}
		if group, ok := runStatusGroups[in.Status]; ok {
			f.Statuses = group
		}
	}
	if in.HostID != "" {
		if err := c.s.knownHost(ctx, in.HostID); err != nil {
			return out, err
		}
	}
	if err := c.s.knownGroup(ctx, in.GroupID, failure); err != nil {
		return out, err
	}
	list, err := c.s.inventory().PatchRuns(ctx, f)
	if err != nil {
		return out, errors.New(failure)
	}
	total, err := c.s.inventory().PatchRunCount(ctx, f)
	if err != nil {
		return out, errors.New(failure)
	}
	views := make([]runView, 0, len(list))
	for _, r := range list {
		v := runView{
			runFacts: runFacts{RunID: r.ID, HostID: r.HostID, Status: r.Status, Type: r.PatchType, DryRun: r.DryRun, CreatedAt: r.CreatedAt,
				ScheduledAt: r.ScheduledAt, StartedAt: r.StartedAt, CompletedAt: r.CompletedAt, RebootRequired: r.RebootRequired, UsedDryRun: r.UsedWithoutApproval && r.Status == "approved"},
			Untrusted: runText{HostName: clean(r.HostName, capName), Hostname: cleanPtr(r.Hostname, capName), RequestedBy: clean(r.RequestedBy, capName), Credential: clean(r.APICredential, capName), ApprovedBy: clean(r.ApprovedBy, capName)},
		}
		v.FailureCause, v.Untrusted.Evidence = runFailure(r.Status, r.FailureCause, r.FailureEvidence)
		views = append(views, v)
	}
	out.Runs, out.pageInfo = fit(views, limit, in.Offset, total)
	out.Notice = untrustedNotice
	return out, nil
}

func runFailure(status string, cause, evidence *string) (string, *string) {
	if cause == nil || !patchfailure.Applies(status) {
		return "", nil
	}
	line := wholeWords(text(evidence), patchfailure.MaxEvidenceRunes)
	return clean(*cause, capOS), cleanLinePtr(&line, capEvidence)
}

func utcTime(t pgtype.Timestamp) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nextStep(status string, dryRun bool) string {
	switch status {
	case "pending_approval":
		return "Waiting for a person to approve it in PatchMon. You cannot approve it."
	case "validated":
		return "The validation has finished and installed nothing. A person can approve the real run in PatchMon. You cannot approve it."
	case "pending_validation":
		return "PatchMon is checking what would be installed. Nothing is installed yet."
	case "approved":
		return "Approved. PatchMon starts a separate run for the installation."
	case "scheduled":
		return "Starts at scheduled_at."
	case "queued":
		return "Starts when the host's agent takes the job. If the agent is offline, it waits."
	case "running":
		return "In progress. Check again later."
	case "completed", "dry_run_completed":
		if dryRun {
			return "Finished. This was a validation: nothing was installed."
		}
		return "Finished. The host's next report shows which updates are still pending."
	case "failed", "timed_out", "agent_disconnected":
		return "Not successful. Tell the user the cause. A new attempt is a new decision for them; explain_host_patching shows whether the host can be patched now."
	}
	return "Ended. Nothing more happens with this run."
}

func usedWithoutApproval(run *db.GetPatchRunByIDRow) bool {
	var snapshot struct {
		Used bool `json:"used_without_approval"`
	}
	return run.DryRun && run.Status == "approved" && json.Unmarshal(run.PolicySnapshot, &snapshot) == nil && snapshot.Used
}

func getPatchRun(ctx context.Context, c *caller, _ access, in patchRunInput) (runOutput, error) {
	var out runOutput
	if _, err := uuid.Parse(in.RunID); err != nil {
		return out, errors.New("invalid run UUID")
	}
	runs := store.NewPatchRunsStore(c.s.db)
	run, err := runs.GetByID(ctx, in.RunID)
	if err != nil && !isNoRows(err) {
		return out, errors.New("unable to read patch run")
	}
	if err != nil || run == nil {
		return out, errors.New("patch run not found; call list_patch_runs to find runs")
	}
	used := usedWithoutApproval(run)
	if run.Status == "approved" {
		execID, err := runs.ExecutionRunID(ctx, run.ID)
		if err != nil {
			return out, errors.New("unable to read patch run")
		}
		if execID != "" {
			exec, err := runs.GetByID(ctx, execID)
			if err != nil || exec == nil {
				return out, errors.New("unable to read patch run")
			}
			if used {
				out.UsedRunID = run.ID
			} else {
				out.ApprovedRunID = run.ID
			}
			run, used = exec, false
		}
	}
	items, err := runs.ListFirstItems(ctx, run.ID, 101)
	if err != nil {
		return out, errors.New("unable to read patch items")
	}
	out.ItemsTruncated = len(items) > 100
	views := make([]runItem, 0, len(items))
	for _, it := range items[:min(len(items), 100)] {
		views = append(views, runItem{ResultCode: it.ResultCode, ExitCode: it.ExitCode, RebootRequired: it.RebootRequired,
			Untrusted: runItemText{Kind: clean(it.Kind, capOS), Status: clean(it.Status, capOS), Hresult: cleanPtr(it.Hresult, capOS), Title: clean(it.Title, capTitle)}})
	}
	kept, _ := fit(views, 100, 0, len(views))
	out.Items, out.ItemsTruncated = kept, out.ItemsTruncated || len(kept) < len(views)
	out.runFacts = runFacts{RunID: run.ID, HostID: run.HostID, Status: run.Status, Type: run.PatchType, DryRun: run.DryRun, CreatedAt: run.CreatedAt.Time,
		ScheduledAt: utcTime(run.ScheduledAt), StartedAt: utcTime(run.StartedAt), CompletedAt: utcTime(run.CompletedAt), RebootRequired: run.RebootRequired, UsedDryRun: used}
	requestedBy := text(run.TriggeredByUsername)
	if requestedBy == "" {
		requestedBy = text(run.RequestedByUsernameSnapshot)
	}
	out.Untrusted = runText{HostName: clean(text(run.HostFriendlyName), capName), Hostname: cleanPtr(run.HostHostname, capName), RequestedBy: clean(requestedBy, capName), Credential: clean(text(run.ApiCredentialName), capName), ApprovedBy: clean(text(run.ApprovedByUsername), capName)}
	out.FailureCause, out.Untrusted.Evidence = runFailure(run.Status, run.FailureCause, run.FailureEvidence)
	out.StartDeadline, out.NextStep, out.Notice = utcTime(run.DispatchDeadline), nextStep(run.Status, run.DryRun), untrustedNotice
	if used {
		out.NextStep = "This validation was used for a patch run. Nobody had to approve it. Call list_patch_runs for this host to find the run."
	}
	return out, nil
}

type windowView struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

type explainPolicy struct {
	ID      string `json:"id,omitempty"`
	Via     string `json:"via,omitempty" jsonschema:"How the policy reaches the host: host (assigned to it), group or default"`
	GroupID string `json:"group_id,omitempty"`
}

type explainNext struct {
	Kind          string     `json:"kind" jsonschema:"window: in a maintenance window; available: when updates are found; run: a run already exists; reboot: a planned restart comes first; no start means it is due now; see window_next for patching; approval: a run waits for a person; validation: a validation is under way; halted: a staged rollout has stopped; none: nothing is planned"`
	RunID         string     `json:"run_id,omitempty"`
	Start         *time.Time `json:"start,omitempty"`
	End           *time.Time `json:"end,omitempty"`
	MayStartLater bool       `json:"may_start_later" jsonschema:"A staged rollout or a coordination rule can move the start to later, never to earlier"`
	NeedsApproval bool       `json:"needs_approval"`
	SecurityOnly  bool       `json:"security_only"`
}

type explainReason struct {
	Code      string        `json:"code"`
	Message   string        `json:"message"`
	RunID     string        `json:"run_id,omitempty"`
	Untrusted *reasonDetail `json:"untrusted,omitempty"`
}

type reasonDetail struct {
	Detail string `json:"detail"`
}

type explainText struct {
	PolicyName string `json:"policy_name"`
	GroupName  string `json:"group_name,omitempty"`
}

type explainOutput struct {
	HostID              string          `json:"host_id"`
	Policy              explainPolicy   `json:"policy" jsonschema:"The host policy that applies"`
	Trigger             string          `json:"trigger" jsonschema:"manual: PatchMon starts nothing by itself; on_available or on_available_delay: when updates are found; recurring: in maintenance windows"`
	Scope               string          `json:"scope,omitempty" jsonschema:"Which updates the policy's own runs install"`
	Next                explainNext     `json:"next" jsonschema:"What PatchMon does next to this host by itself"`
	Window              *windowView     `json:"window_now,omitempty" jsonschema:"The maintenance window that is open now"`
	NextWindow          *windowView     `json:"window_next,omitempty"`
	SecondPersonApprove bool            `json:"second_person_must_approve" jsonschema:"True: a run that a person or an assistant asks for waits until another person approves it"`
	RebootPolicy        string          `json:"reboot_policy,omitempty" jsonschema:"What the policy's own runs do after patching: never, if_required or always. Runs from an assistant never reboot"`
	AssistantRunStarts  *time.Time      `json:"assistant_run_would_start,omitempty" jsonschema:"When a run submitted now would start under the policy, if nothing blocks it. Left out when another person must approve it first"`
	CanPatchNow         bool            `json:"can_submit_now" jsonschema:"False when blockers is not empty. The user's role and the patching switch are not part of this"`
	Blockers            []explainReason `json:"blockers"`
	Warnings            []explainReason `json:"warnings"`
	Untrusted           explainText     `json:"untrusted"`
	Notice              string          `json:"untrusted_notice"`
}

var explainMessages = map[string]string{
	"read_only_host":              "The host is read-only because the plan's host limit is exceeded, so it cannot be patched.",
	"licence_refused":             "The licence refused this host's last check-in, so it cannot be patched.",
	"macos_not_licensed":          "macOS hosts need a licence with the macOS module.",
	"unsupported_package_manager": "This host's package manager does not support selected updates, so an assistant cannot patch it.",
	"agent_too_old":               "The host's agent is too old to patch Windows. Update the agent first.",
	"active_run":                  "Another patch run is in progress on this host.",
	"other_run_active":            "Another patch run is in progress on this host. This does not stop a new run, which would wait for its approval or its start time.",
	"outside_maintenance_window":  "The host may only be patched in its maintenance window, which is closed. See window_next.",
	"starts_after_window":         "The policy delays runs that are started by hand, so a run submitted now would start after the window ends.",
	"start_time_not_set":          "The policy delays runs that are started by hand but does not say when they start. A person has to correct the policy.",
	"snapshot_not_ready":          "The policy needs a snapshot before patching, and none can be taken now.",
	"snapshot_may_be_missing":     "The policy asks for a snapshot before patching but allows patching without one, and none can be taken now.",
}

func explainHostPatching(ctx context.Context, c *caller, _ access, in hostInput) (explainOutput, error) {
	var out explainOutput
	if err := c.s.knownHost(ctx, in.HostID); err != nil {
		return out, err
	}
	e, err := c.s.sources.explainer.ExplainHostPatching(ctx, in.HostID)
	if errors.Is(err, policy.ErrHostNotFound) {
		return out, errNoHost
	}
	if err != nil {
		c.s.log.Error("MCP: could not explain a host's patching", "host_id", in.HostID, "error", err)
		return out, errors.New("unable to work out how this host is patched")
	}
	return explainOutput{
		HostID: e.HostID, Policy: explainPolicy{ID: e.PolicyID, Via: e.PolicyVia, GroupID: e.PolicyGroupID}, Trigger: e.Trigger, Scope: e.Scope,
		Next:   explainNext{Kind: e.Next.Kind, RunID: e.Next.RunID, Start: e.Next.Start, End: e.Next.End, MayStartLater: e.Next.NotBefore, NeedsApproval: e.Next.NeedsApproval, SecurityOnly: e.Next.SecurityOnly},
		Window: windowOf(e.Window), NextWindow: windowOf(e.NextWindow), SecondPersonApprove: e.SecondPerson, RebootPolicy: e.RebootPolicy, AssistantRunStarts: e.AssistantRunStarts,
		CanPatchNow: len(e.Blockers) == 0, Blockers: explainReasons(e.Blockers), Warnings: explainReasons(e.Warnings),
		Untrusted: explainText{PolicyName: clean(e.PolicyName, capName), GroupName: clean(e.PolicyGroupName, capName)}, Notice: untrustedNotice,
	}, nil
}

func windowOf(w *models.HostPatchWindow) *windowView {
	if w == nil {
		return nil
	}
	loc, err := time.LoadLocation(w.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return &windowView{Start: w.Start.In(loc).Format(time.RFC3339), End: w.End.In(loc).Format(time.RFC3339), Timezone: loc.String()}
}

func explainReasons(list []models.HostPatchBlocker) []explainReason {
	out := make([]explainReason, 0, len(list))
	for _, b := range list {
		r := explainReason{Code: b.Code, Message: explainMessages[b.Code], RunID: b.RunID}
		if b.Detail != "" {
			r.Untrusted = &reasonDetail{cleanLine(b.Detail, capValue)}
		}
		out = append(out, r)
	}
	return out
}
