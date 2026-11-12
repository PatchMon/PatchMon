package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// PatchExecutor is supplied by the application's existing patching service.
// Authentication and intent ownership are enforced here; execution retains the
// UI's platform validation, licence gates, scheduling and queue behaviour.
type PatchExecutor interface {
	PreviewSelectedPatch(context.Context, string, []string) (map[string]interface{}, error)
	SubmitSelectedPatch(context.Context, string, []string, string, json.RawMessage) (map[string]interface{}, error)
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

func (s *Server) addPatchTools(server *mcp.Server, check func(context.Context, string, ...string) error, userID, clientID, grantID string) {
	if s.patching == nil {
		return
	}
	read := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false), IdempotentHint: true, OpenWorldHint: boolPtr(false)}
	mcp.AddTool(server, &mcp.Tool{Name: "preview_selected_updates", Description: "Prepare a ten-minute preview for explicit updates on one host. Does not contact or modify the host. Review host, selected packages and policy with the user before submitting. Recorded versions are informational; the package manager may resolve newer versions and dependencies at execution.", Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchPreviewInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "preview_selected_updates", HostsRead, PackagesRead, PatchingRead); err != nil {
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
		snapshot, err := s.patching.PreviewSelectedPatch(ctx, in.HostID, in.PackageNames)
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
		var expires time.Time
		err = s.db.DB(ctx).RawQueryRow(ctx, `INSERT INTO mcp_patch_requests(id,user_id,client_id,grant_id,host_id,package_names,snapshot,run_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING expires_at`, id, userID, clientID, grantID, in.HostID, names, raw, runID).Scan(&expires)
		if err != nil {
			return nil, nil, errors.New("unable to save preview")
		}
		return nil, map[string]any{"preview_id": id, "expires_at": expires, "preview": snapshot, "execution_note": "Uses the effective scheduling policy. No reboot is requested. Package managers may install dependencies; preview versions are not pinned."}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "submit_selected_updates", Description: "Install the selected updates from a reviewed preview using PatchMon's existing job queue and scheduling policy. Changes the host. Only call after the user authorizes that preview. Reuse the same preview_id on retries; never generate a fresh preview to work around an uncertain submission. Does not reboot.", Annotations: &mcp.ToolAnnotations{DestructiveHint: boolPtr(true), IdempotentHint: true, OpenWorldHint: boolPtr(true)}}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchSubmitInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "submit_selected_updates", HostsRead, PackagesRead, PatchingRead, PatchingWrite); err != nil {
			return nil, nil, err
		}
		out, err := s.submitPatch(ctx, in.PreviewID, userID, clientID, grantID)
		return nil, out, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_patch_run", Description: "Read a patch job's current status and per-item outcomes. Submission is not installation success. No shell output or credentials are returned.", Annotations: read}, func(ctx context.Context, _ *mcp.CallToolRequest, in patchRunInput) (*mcp.CallToolResult, any, error) {
		if err := check(ctx, "get_patch_run", HostsRead, PatchingRead); err != nil {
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
		items, err := runs.ListItems(ctx, in.RunID)
		if err != nil {
			return nil, nil, errors.New("unable to read patch items")
		}
		outcomes := []map[string]any{}
		for i, it := range items {
			if i >= 100 {
				break
			}
			outcomes = append(outcomes, map[string]any{"kind": it.Kind, "title": it.Title, "status": it.Status, "result_code": it.ResultCode, "hresult": it.Hresult, "exit_code": it.ExitCode, "reboot_required": it.RebootRequired})
		}
		return nil, map[string]any{"run_id": run.ID, "host_id": run.HostID, "status": run.Status, "scheduled_at": run.ScheduledAt, "started_at": run.StartedAt, "completed_at": run.CompletedAt, "reboot_required": run.RebootRequired, "items": outcomes, "items_truncated": len(items) > 100}, nil
	})
}

func (s *Server) submitPatch(ctx context.Context, id, userID, clientID, grantID string) (any, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, errors.New("invalid preview UUID")
	}
	d := s.db.DB(ctx)
	// An atomic claim is committed BEFORE dispatch. A timeout, process crash or
	// lost response cannot cause this intent to invoke the queue twice.
	var hostID, runID string
	var namesRaw, snapshot []byte
	err := d.RawQueryRow(ctx, `UPDATE mcp_patch_requests SET state='submitting',updated_at=now() WHERE id=$1 AND user_id=$2 AND client_id=$3 AND grant_id=$4 AND state='preview' AND expires_at>now() RETURNING host_id,run_id,package_names,snapshot`, id, userID, clientID, grantID).Scan(&hostID, &runID, &namesRaw, &snapshot)
	if err != nil {
		var state string
		var result []byte
		err = d.RawQueryRow(ctx, `SELECT state,run_id,result FROM mcp_patch_requests WHERE id=$1 AND user_id=$2 AND client_id=$3 AND grant_id=$4`, id, userID, clientID, grantID).Scan(&state, &runID, &result)
		if err != nil {
			return nil, errors.New("preview not found")
		}
		if state == "preview" {
			return nil, errors.New("preview expired or unavailable; create a new preview")
		}
		var prior any
		if len(result) > 0 {
			_ = json.Unmarshal(result, &prior)
		}
		return map[string]any{"preview_id": id, "run_id": runID, "submission_state": state, "result": prior, "replayed": true, "note": "No additional job submitted. If submitting, inspect this run ID or ask an operator; do not submit a new preview."}, nil
	}
	var names []string
	if err := json.Unmarshal(namesRaw, &names); err != nil {
		return nil, errors.New("invalid stored preview; ask an operator to inspect the request")
	}
	ctx = context.WithValue(ctx, middleware.UserIDKey, userID)
	result, submitErr := s.patching.SubmitSelectedPatch(ctx, hostID, names, runID, snapshot)
	state := "submitted"
	if submitErr != nil {
		state = "failed"
		result = map[string]interface{}{"error": submitErr.Error()}
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, errors.New("unable to record submission outcome; inspect the run ID before retrying")
	}
	if _, err = d.Exec(ctx, `UPDATE mcp_patch_requests SET state=$2,result=$3,updated_at=now() WHERE id=$1 AND state='submitting'`, id, state, raw); err != nil {
		return nil, errors.New("unable to record submission outcome; retry this same preview ID")
	}
	return map[string]any{"preview_id": id, "run_id": runID, "submission_state": state, "result": result, "replayed": false}, nil
}
