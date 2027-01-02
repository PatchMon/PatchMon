package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
)

type PatchExecutor interface {
	PreviewSelectedPatch(context.Context, string, []string) (map[string]interface{}, error)
	SubmitSelectedPatch(context.Context, string, []string, string, json.RawMessage, func(map[string]interface{}) error) (map[string]interface{}, error)
}

func (s *Server) SetPatchExecutor(executor PatchExecutor) { s.patching = executor }

type patchPreviewInput struct {
	HostID       string   `json:"host_id" jsonschema:"Exact PatchMon host UUID from inventory"`
	PackageNames []string `json:"package_names" jsonschema:"Explicit unique names from this host's reported updates; 1 to 100"`
}
type patchSubmitInput struct {
	PreviewID string `json:"preview_id" jsonschema:"Preview ID returned by preview_selected_updates; reuse this ID on retries"`
}
type patchRunInput struct {
	RunID string `json:"run_id" jsonschema:"Patch run UUID from submit_selected_updates or list_patch_runs"`
}

const (
	dispatchTimeout = 20 * time.Second
	recordTimeout   = 5 * time.Second
	submittingGrace = 2 * (dispatchTimeout + recordTimeout)
)

var trustedPreviewKeys = map[string]bool{"host_id": true, "last_report": true, "needs_reboot": true, "policy_id": true, "approval_required": true}

const awaitingApprovalNote = "The host's policy needs a second person to approve this run. It will not start until another PatchMon user approves it in PatchMon; you cannot approve it."

const noSnapshotNote = "This host was not ready for the snapshot its policy asks for before patching, so the updates may be installed without one. The reason is in snapshot_warnings."

func mayLackSnapshot(result any) bool {
	m, _ := result.(map[string]interface{})
	return m["snapshot_warnings"] != nil
}

func awaitingApproval(result any) bool {
	m, _ := result.(map[string]interface{})
	pending, _ := m["pending_approval"].(bool)
	return pending
}

func previewView(snapshot map[string]interface{}) map[string]any {
	out := map[string]any{}
	untrusted := map[string]any{}
	for k, v := range snapshot {
		if trustedPreviewKeys[k] {
			out[k] = v
		} else {
			untrusted[k] = cleanValue(v)
		}
	}
	out["untrusted"] = untrusted
	return out
}

type submitOutput struct {
	PreviewID        string         `json:"preview_id"`
	RunID            string         `json:"run_id"`
	State            string         `json:"submission_state"`
	Replayed         bool           `json:"replayed" jsonschema:"True: this preview was submitted before, and no second job was created"`
	AwaitingApproval bool           `json:"awaiting_approval,omitempty"`
	Note             string         `json:"note,omitempty"`
	Untrusted        map[string]any `json:"untrusted,omitempty"`
	Notice           string         `json:"untrusted_notice"`
}

type previewOutput struct {
	PreviewID string         `json:"preview_id" jsonschema:"Give this to submit_selected_updates after the user agrees"`
	ExpiresAt time.Time      `json:"expires_at"`
	Preview   map[string]any `json:"preview"`
	Note      string         `json:"execution_note" jsonschema:"Tell the user before submitting"`
	Notice    string         `json:"untrusted_notice"`
}

func patchingAvailable(s *Server, _ ContextSettings) bool { return s.patching != nil }

var patchTools = []tool{
	define(tool{name: "preview_selected_updates", title: "Preview updates", category: "patching", class: classPrepare, scopes: []string{HostsRead, PackagesRead, PatchingRead}, offered: patchingAvailable,
		description: "Prepare a ten-minute preview for explicit updates on one host. Does not contact or modify the host. Review host, selected packages and policy with the user before submitting. Recorded versions are informational; the package manager may resolve newer versions and dependencies at execution." + hostDataNote,
	}, nil, previewUpdates),
	define(tool{name: "submit_selected_updates", title: "Install previewed updates", category: "patching", class: classDestructive, scopes: []string{HostsRead, PackagesRead, PatchingRead, PatchingWrite},
		offered:     patchingAvailable,
		description: "Install the selected updates from a reviewed preview using PatchMon's existing job queue and scheduling policy. Refused outside the host policy's maintenance window. Changes the host. Only call after the user authorises that preview. Reuse the same preview_id on retries; never generate a fresh preview to work around an uncertain submission. Does not reboot." + hostDataNote,
	}, nil, func(ctx context.Context, c *caller, _ access, in patchSubmitInput) (*submitOutput, error) {
		return c.s.submitPatch(ctx, in.PreviewID, c.userID, c.clientID, c.grantID)
	}),
	define(tool{name: "get_patch_run", title: "Get patch run", category: "patching", class: classRead, scopes: []string{HostsRead, PatchingRead}, offered: patchingAvailable,
		description: "Read one patch run: status, likely cause of a failure with one line of evidence, times, per-item outcomes and what happens next. Submission is not installation success. For a run that was approved, returns the run that approval started, with the original ID as approved_run_id. For a validation that was used for a patch run without an approval, returns that patch run, with the original ID as used_validation_run_id. Names the API credential a run was started with; no shell output or secrets are returned." + hostDataNote,
	}, nil, getPatchRun),
	define(tool{name: "list_patch_runs", title: "List patch runs", category: "patching", class: classRead, scopes: []string{HostsRead, PatchingRead}, offered: patchingAvailable,
		description: "Find patch runs, newest first, by host, group, status and time, with the likely cause of each failure. Use it to answer what ran last night and why it failed. Validation runs (dry_run) install nothing. No shell output is returned." + hostDataNote,
	}, map[string][]string{"status": runStatuses}, listPatchRuns),
	define(tool{name: "explain_host_patching", title: "Explain a host's patching", category: "patching", class: classRead, scopes: []string{HostsRead, PatchingRead}, offered: func(s *Server, _ ContextSettings) bool { return s.sources.explainer != nil },
		description: "Explain when and how one host is patched: the host policy that applies, what PatchMon does next by itself, the maintenance window now and next, approval and reboot rules, and everything that would refuse an update right now. Changes nothing and does not contact the host." + hostDataNote,
	}, nil, explainHostPatching),
}

func previewUpdates(ctx context.Context, c *caller, _ access, in patchPreviewInput) (previewOutput, error) {
	var out previewOutput
	if _, err := uuid.Parse(in.HostID); err != nil || len(in.PackageNames) < 1 || len(in.PackageNames) > 100 {
		return out, errors.New("provide a host UUID and 1 to 100 explicit package names")
	}
	seen := map[string]bool{}
	for _, n := range in.PackageNames {
		if n == "" || len(n) > 2048 || seen[n] {
			return out, errors.New("package names must be nonempty and unique")
		}
		seen[n] = true
	}
	snapshot, err := c.s.patching.PreviewSelectedPatch(context.WithValue(ctx, middleware.UserIDKey, c.userID), in.HostID, in.PackageNames)
	if err != nil {
		return out, untrustedError("no preview was created", refusalFields(err))
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return out, errors.New("unable to encode preview")
	}
	names, _ := json.Marshal(in.PackageNames)
	id := uuid.NewString()
	expires, err := store.NewMCPPatchRequestsStore(c.s.db).Create(ctx, store.MCPPatchRequest{ID: id, Owner: store.MCPPatchRequestOwner{UserID: c.userID, ClientID: c.clientID, GrantID: c.grantID}, HostID: in.HostID, PackageNames: names, Snapshot: raw, RunID: uuid.NewString()})
	if err != nil {
		return out, errors.New("unable to save preview")
	}
	note := "Uses the effective scheduling policy. No reboot is requested. Package managers may install dependencies; preview versions are not pinned."
	if required, _ := snapshot["approval_required"].(bool); required {
		note += " " + awaitingApprovalNote
	}
	if mayLackSnapshot(snapshot) {
		note += " " + noSnapshotNote + " Tell the user before submitting."
	}
	if w, _ := snapshot["maintenance_window"].(map[string]interface{}); w["restricted"] == true {
		if w["open"] == true {
			note += " The host's policy maintenance window is open now (see maintenance_window); a run that has not started by the end of the window is not started."
		} else {
			note += " The host's policy only allows patching in its maintenance window, which is closed now (see maintenance_window). Submitting before it opens is refused and creates no run."
		}
	}
	return previewOutput{PreviewID: id, ExpiresAt: expires, Preview: previewView(snapshot), Note: note, Notice: untrustedNotice}, nil
}

const maxRefusedItems = 20

func refusalFields(err error) map[string]any {
	out := map[string]any{"error": err.Error()}
	var refusal interface{ RefusalDetails() map[string]interface{} }
	if !errors.As(err, &refusal) || len(refusal.RefusalDetails()) == 0 {
		return out
	}
	details, _ := cleanValue(refusal.RefusalDetails()).(map[string]any)
	for k, v := range details {
		if list, ok := v.([]any); ok && len(list) > maxRefusedItems {
			details[k], details[k+"_total"] = list[:maxRefusedItems], len(list)
		}
	}
	if len(details) > 0 {
		out["details"] = details
	}
	return out
}

func untrustedError(summary string, fields map[string]any) error {
	detail, _ := json.Marshal(map[string]any{"untrusted": cleanValue(fields)})
	return errors.New(summary + ". Detail (" + untrustedNotice + "): " + string(detail))
}

func failedSubmission(result []byte) error {
	fields := map[string]any{}
	_ = json.Unmarshal(result, &fields)
	if message, _ := fields["error"].(string); message == "" {
		fields["error"] = "the submission did not complete"
	}
	return untrustedError("patch submission failed and no job was created. Review the host and create a new preview if you still want to install these updates", fields)
}

func (s *Server) replaySubmission(ctx context.Context, requests *store.MCPPatchRequestsStore, id string, owner store.MCPPatchRequestOwner, prior store.MCPPatchRequestState) (*submitOutput, error) {
	if prior.State == "submitting" {
		run, err := store.NewPatchRunsStore(s.db).GetByID(ctx, prior.RunID)
		if err == nil && run != nil {
			// The submit stores what it knows before it creates the run, so only a read made after finding the run has it.
			if prior, err = requests.State(ctx, id, owner); err != nil {
				return nil, errors.New("unable to read the submission; retry this same preview ID")
			}
		}
		switch {
		case prior.State != "submitting":
		case err == nil && run != nil && run.Status == "cancelled":
			raw, _ := json.Marshal(map[string]any{"error": "the patch run was cancelled before it started"})
			if err := requests.Finish(ctx, id, "failed", raw); err != nil {
				return nil, errors.New("unable to record submission outcome; retry this same preview ID")
			}
			return nil, failedSubmission(raw)
		case err == nil && run != nil:
			resolved := map[string]any{"run_id": prior.RunID, "resolved_from": "patch_runs", "pending_approval": run.Status == "pending_approval"}
			var known map[string]any
			if _ = json.Unmarshal(prior.Result, &known); mayLackSnapshot(known) {
				resolved["snapshot_warnings"] = known["snapshot_warnings"]
			}
			raw, _ := json.Marshal(resolved)
			if err := requests.Finish(ctx, id, "submitted", raw); err != nil {
				return nil, errors.New("unable to record submission outcome; inspect the run ID with get_patch_run")
			}
			prior.State, prior.Result = "submitted", raw
		case err == nil && time.Since(prior.UpdatedAt) > submittingGrace:
			raw, _ := json.Marshal(map[string]any{"error": "the submission did not complete"})
			if err := requests.Finish(ctx, id, "failed", raw); err != nil {
				return nil, errors.New("unable to record submission outcome; retry this same preview ID")
			}
			return nil, failedSubmission(raw)
		default:
			return &submitOutput{PreviewID: id, RunID: prior.RunID, State: "submitting", Replayed: true, Notice: untrustedNotice, Note: "The submission is still being dispatched. Retry this same preview ID shortly or inspect the run ID with get_patch_run; do not submit a new preview."}, nil
		}
	}
	if prior.State == "failed" {
		return nil, failedSubmission(prior.Result)
	}
	var result any
	if len(prior.Result) > 0 {
		_ = json.Unmarshal(prior.Result, &result)
	}
	out := &submitOutput{PreviewID: id, RunID: prior.RunID, State: prior.State, Untrusted: map[string]any{"result": cleanValue(result)}, Replayed: true, Notice: untrustedNotice,
		Note: "No additional job submitted. Inspect this run ID with get_patch_run; do not submit a new preview."}
	if awaitingApproval(result) {
		out.AwaitingApproval = true
		out.Note += " " + awaitingApprovalNote
	}
	if mayLackSnapshot(result) {
		out.Note += " " + noSnapshotNote
	}
	return out, nil
}

func (s *Server) submitPatch(ctx context.Context, id, userID, clientID, grantID string) (*submitOutput, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, errors.New("invalid preview UUID")
	}
	requests := store.NewMCPPatchRequestsStore(s.db)
	owner := store.MCPPatchRequestOwner{UserID: userID, ClientID: clientID, GrantID: grantID}
	// The claim is committed before dispatch so a lost response cannot submit twice.
	claim, err := requests.Claim(ctx, id, owner)
	if err != nil {
		prior, err := requests.State(ctx, id, owner)
		if err != nil {
			return nil, errors.New("preview not found")
		}
		if prior.State == "preview" {
			return nil, errors.New("preview expired or unavailable; create a new preview")
		}
		return s.replaySubmission(ctx, requests, id, owner, prior)
	}
	hostID, runID := claim.HostID, claim.RunID
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dispatchTimeout)
	defer cancel()
	var names []string
	if err := json.Unmarshal(claim.PackageNames, &names); err != nil {
		raw, _ := json.Marshal(map[string]any{"error": "invalid stored preview"})
		_ = requests.Finish(dctx, id, "failed", raw)
		return nil, failedSubmission(raw)
	}
	result, submitErr := s.patching.SubmitSelectedPatch(context.WithValue(dctx, middleware.UserIDKey, userID), hostID, names, runID, claim.Snapshot, func(known map[string]interface{}) error {
		raw, err := json.Marshal(known)
		if err != nil {
			return err
		}
		return requests.RecordBeforeRun(dctx, id, raw)
	})
	rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer rcancel()
	state := "submitted"
	if submitErr != nil {
		state = "failed"
		result = refusalFields(submitErr)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		raw, _ = json.Marshal(map[string]any{"run_id": runID})
	}
	if err = requests.Finish(rctx, id, state, raw); err != nil {
		return nil, errors.New("unable to record submission outcome; retry this same preview ID")
	}
	if submitErr != nil {
		return nil, failedSubmission(raw)
	}
	out := &submitOutput{PreviewID: id, RunID: runID, State: state, Untrusted: map[string]any{"result": cleanValue(result)}, Notice: untrustedNotice}
	var notes []string
	if awaitingApproval(result) {
		out.AwaitingApproval = true
		notes = append(notes, awaitingApprovalNote)
	}
	if mayLackSnapshot(result) {
		notes = append(notes, noSnapshotNote)
	}
	out.Note = strings.Join(notes, " ")
	return out, nil
}
