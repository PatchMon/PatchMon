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
	"github.com/modelcontextprotocol/go-sdk/mcp"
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
	RunID string `json:"run_id" jsonschema:"Patch run UUID returned by submit_selected_updates"`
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

func (s *Server) addPatchTools(server *mcp.Server, check func(context.Context, string) error, userID, clientID, grantID string, patchingWrite bool) {
	if s.patching == nil {
		return
	}
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)}
	mcp.AddTool(server, &mcp.Tool{Name: "preview_selected_updates", Description: "Prepare a ten-minute preview for explicit updates on one host. Does not contact or modify the host. Review host, selected packages and policy with the user before submitting. Recorded versions are informational; the package manager may resolve newer versions and dependencies at execution." + hostDataNote, Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchPreviewInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "preview_selected_updates"); err != nil {
			return nil, nil, err
		}
		if _, err := uuid.Parse(in.HostID); err != nil || len(in.PackageNames) < 1 || len(in.PackageNames) > 100 {
			return nil, nil, errors.New("provide a host UUID and 1 to 100 explicit package names")
		}
		seen := map[string]bool{}
		for _, n := range in.PackageNames {
			if n == "" || len(n) > 2048 || seen[n] {
				return nil, nil, errors.New("package names must be nonempty and unique")
			}
			seen[n] = true
		}
		snapshot, err := s.patching.PreviewSelectedPatch(context.WithValue(ctx, middleware.UserIDKey, userID), in.HostID, in.PackageNames)
		if err != nil {
			return nil, nil, err
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			return nil, nil, errors.New("unable to encode preview")
		}
		names, _ := json.Marshal(in.PackageNames)
		id := uuid.NewString()
		runID := uuid.NewString()
		expires, err := store.NewMCPPatchRequestsStore(s.db).Create(ctx, store.MCPPatchRequest{ID: id, Owner: store.MCPPatchRequestOwner{UserID: userID, ClientID: clientID, GrantID: grantID}, HostID: in.HostID, PackageNames: names, Snapshot: raw, RunID: runID})
		if err != nil {
			return nil, nil, errors.New("unable to save preview")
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
		return nil, withNotice(map[string]any{"preview_id": id, "expires_at": expires, "preview": previewView(snapshot), "execution_note": note}), nil
	})
	if patchingWrite {
		mcp.AddTool(server, &mcp.Tool{Name: "submit_selected_updates", Description: "Install the selected updates from a reviewed preview using PatchMon's existing job queue and scheduling policy. Refused outside the host policy's maintenance window. Changes the host. Only call after the user authorises that preview. Reuse the same preview_id on retries; never generate a fresh preview to work around an uncertain submission. Does not reboot." + hostDataNote, Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(true)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchSubmitInput) (*mcp.CallToolResult, any, error) {
			if err := check(ctx, "submit_selected_updates"); err != nil {
				return nil, nil, err
			}
			out, err := s.submitPatch(ctx, in.PreviewID, userID, clientID, grantID)
			if err != nil {
				return nil, nil, err
			}
			return nil, out, nil
		})
	}
	mcp.AddTool(server, &mcp.Tool{Name: "get_patch_run", Description: "Read a patch job's current status and per-item outcomes. Submission is not installation success. For a run that was approved, returns the run that approval started, with the original ID as approved_run_id. No shell output or credentials are returned." + hostDataNote, Annotations: read}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchRunInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "get_patch_run"); err != nil {
			return nil, nil, err
		}
		if _, err := uuid.Parse(in.RunID); err != nil {
			return nil, nil, errors.New("invalid run UUID")
		}
		runs := store.NewPatchRunsStore(s.db)
		run, err := runs.GetByID(ctx, in.RunID)
		if err != nil || run == nil {
			return nil, nil, errors.New("patch run not found")
		}
		out := map[string]any{}
		if run.Status == "approved" {
			execID, err := runs.ExecutionRunID(ctx, run.ID)
			if err != nil {
				return nil, nil, errors.New("unable to read patch run")
			}
			if execID != "" {
				exec, err := runs.GetByID(ctx, execID)
				if err != nil || exec == nil {
					return nil, nil, errors.New("unable to read patch run")
				}
				out["approved_run_id"] = run.ID
				run = exec
			}
		}
		items, err := runs.ListFirstItems(ctx, run.ID, 101)
		if err != nil {
			return nil, nil, errors.New("unable to read patch items")
		}
		outcomes := []map[string]any{}
		for i, it := range items {
			if i >= 100 {
				break
			}
			outcomes = append(outcomes, map[string]any{"result_code": it.ResultCode, "exit_code": it.ExitCode, "reboot_required": it.RebootRequired, "untrusted": map[string]any{"kind": clean(it.Kind, capOS), "status": clean(it.Status, capOS), "hresult": cleanPtr(it.Hresult, capOS), "title": clean(it.Title, capTitle)}})
		}
		for k, v := range map[string]any{"run_id": run.ID, "host_id": run.HostID, "status": run.Status, "scheduled_at": run.ScheduledAt, "started_at": run.StartedAt, "completed_at": run.CompletedAt, "reboot_required": run.RebootRequired, "items": outcomes, "items_truncated": len(items) > 100} {
			out[k] = v
		}
		return nil, withNotice(out), nil
	})
}

func failedSubmission(result []byte) error {
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(result, &out)
	if out.Error == "" {
		out.Error = "the submission did not complete"
	}
	detail, _ := json.Marshal(map[string]any{"untrusted": map[string]string{"error": clean(out.Error, capTitle)}})
	return errors.New("patch submission failed and no job was created. Review the host and create a new preview if you still want to install these updates. Detail (" + untrustedNotice + "): " + string(detail))
}

func (s *Server) replaySubmission(ctx context.Context, requests *store.MCPPatchRequestsStore, id string, owner store.MCPPatchRequestOwner, prior store.MCPPatchRequestState) (any, error) {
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
			return withNotice(map[string]any{"preview_id": id, "run_id": prior.RunID, "submission_state": "submitting", "replayed": true, "note": "The submission is still being dispatched. Retry this same preview ID shortly or inspect the run ID with get_patch_run; do not submit a new preview."}), nil
		}
	}
	if prior.State == "failed" {
		return nil, failedSubmission(prior.Result)
	}
	var result any
	if len(prior.Result) > 0 {
		_ = json.Unmarshal(prior.Result, &result)
	}
	out := map[string]any{"preview_id": id, "run_id": prior.RunID, "submission_state": prior.State, "untrusted": map[string]any{"result": cleanValue(result)}, "replayed": true, "note": "No additional job submitted. Inspect this run ID with get_patch_run; do not submit a new preview."}
	if awaitingApproval(result) {
		out["awaiting_approval"] = true
		out["note"] = out["note"].(string) + " " + awaitingApprovalNote
	}
	if mayLackSnapshot(result) {
		out["note"] = out["note"].(string) + " " + noSnapshotNote
	}
	return withNotice(out), nil
}

func (s *Server) submitPatch(ctx context.Context, id, userID, clientID, grantID string) (any, error) {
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
		result = map[string]interface{}{"error": submitErr.Error()}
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
	out := map[string]any{"preview_id": id, "run_id": runID, "submission_state": state, "untrusted": map[string]any{"result": cleanValue(result)}, "replayed": false}
	var notes []string
	if awaitingApproval(result) {
		out["awaiting_approval"] = true
		notes = append(notes, awaitingApprovalNote)
	}
	if mayLackSnapshot(result) {
		notes = append(notes, noSnapshotNote)
	}
	if len(notes) > 0 {
		out["note"] = strings.Join(notes, " ")
	}
	return withNotice(out), nil
}
