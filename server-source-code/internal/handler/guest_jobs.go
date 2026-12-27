package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/hypervisor"
	"github.com/PatchMon/PatchMon/server-source-code/internal/pgtime"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// MaxGuestJobResult is the longest answer of a node to a guest job.
const MaxGuestJobResult = 64 << 10

// WithGuestJobs lets the handler verify links and take results of guest jobs.
func (h *HypervisorsHandler) WithGuestJobs(jobs *store.GuestSnapshotsStore, q *asynq.Client) *HypervisorsHandler {
	h.jobs, h.queue = jobs, q
	return h
}

// advance queues what a change made possible. The sweep does it within a minute when this fails.
func (h *HypervisorsHandler) advance(ctx context.Context, runID string) {
	if h.queue == nil {
		return
	}
	if err := queue.EnqueueRunSteps(h.queue, hostctx.TenantHostKey(ctx), runID); err != nil {
		slog.Warn("hypervisor: could not queue the next step; the sweep will", "patch_run_id", runID, "error", err)
	}
}

// JobResult handles POST /hosts/guest-jobs/{jobId}/result from the node a job was sent to.
func (h *HypervisorsHandler) JobResult(w http.ResponseWriter, r *http.Request) {
	apiID, apiKey := r.Header.Get("X-API-ID"), r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		Error(w, http.StatusUnauthorized, "API ID and Key required")
		return
	}
	host := AuthenticateAgentKey(r.Context(), w, h.hosts, apiID, apiKey)
	if host == nil {
		return
	}
	var body store.GuestJobResult
	r.Body = http.MaxBytesReader(w, r.Body, MaxGuestJobResult)
	if err := decodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	_, _ = io.Copy(io.Discard, r.Body)
	id := chi.URLParam(r, "jobId")
	var end *store.GuestJobEnd
	var err error
	switch body.Status {
	case "started":
		err = h.jobs.Started(r.Context(), id, host.ID)
	case "succeeded", "failed":
		end, err = h.jobs.Finish(r.Context(), id, host.ID, body, h.now().UTC())
	default:
		Error(w, http.StatusBadRequest, "status must be started, succeeded or failed")
		return
	}
	if errors.Is(err, store.ErrJobNotActive) {
		JSON(w, http.StatusConflict, map[string]string{"error": "This job is not active", "code": hypervisor.JobNotActive})
		return
	}
	if matchingBusy(w, err) {
		return
	}
	if err != nil {
		slog.Error("hypervisor: could not store a job result", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to store the result")
		return
	}
	if end != nil {
		runID := ""
		if end.PatchRunID != nil {
			runID = *end.PatchRunID
		}
		h.advance(r.Context(), runID)
	}
	JSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// VerifyLink handles POST /hosts/{hostId}/hypervisor-link/verify.
func (h *HypervisorsHandler) VerifyLink(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	blocked, err := h.cannotProve(r, []string{host.ID})
	if err != nil {
		slog.Error("hypervisor: could not check the agents for a verification", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to start the verification")
		return
	}
	if why, ok := blocked[host.ID]; ok {
		h.refuseVerify(w, r, why)
		return
	}
	id, err := h.jobs.Verify(r.Context(), host.ID, linkAudit(r).ActorUserID, h.now().UTC())
	if errors.Is(err, hypervisor.ErrNotVerified) {
		JSON(w, http.StatusConflict, map[string]string{"error": "This link cannot be verified now. The host must be linked to a guest on a node that allows snapshots.", "code": hypervisor.NotLinked})
		return
	}
	if matchingBusy(w, err) {
		return
	}
	if err != nil && !errors.Is(err, store.ErrVerifyRunning) {
		slog.Error("hypervisor: could not start a verification", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to start the verification")
		return
	}
	h.advance(r.Context(), "")
	JSON(w, http.StatusAccepted, map[string]string{"job_id": id})
}

// linkAgents says which agents are connected to the context of a request.
type linkAgents struct {
	h   *HypervisorsHandler
	ctx context.Context
}

func (a linkAgents) Online(apiID string) bool { return a.h.online(a.ctx, apiID) }

func (a linkAgents) HasCapability(apiID, capability string) bool {
	return a.Online(apiID) && a.h.agents.Get(apiID).HasCapability(capability)
}

func (h *HypervisorsHandler) cannotProve(r *http.Request, hostIDs []string) (map[string]hypervisor.Reason, error) {
	return h.jobs.CannotProve(r.Context(), linkAgents{h: h, ctx: r.Context()}, hostIDs)
}

func (h *HypervisorsHandler) refuseVerify(w http.ResponseWriter, r *http.Request, why hypervisor.Reason) {
	names := h.mayViewHosts(r)
	JSON(w, http.StatusConflict, map[string]any{"error": why.Message(names), "code": why.Code, "params": why.Params(names)})
}

// VerifyAll handles POST /hosts/{hostId}/guests/verify-all.
func (h *HypervisorsHandler) VerifyAll(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	ids, err := h.jobs.HostsToVerify(r.Context(), host.ID)
	var blocked map[string]hypervisor.Reason
	if err == nil {
		blocked, err = h.cannotProve(r, ids)
	}
	started, left := 0, []hypervisor.Reason{}
	for _, id := range ids {
		if err != nil {
			break
		}
		if why, ok := blocked[id]; ok {
			if why.Code == hypervisor.NodeOffline || why.Code == hypervisor.NodeAgentTooOld {
				h.refuseVerify(w, r, why)
				return
			}
			left = append(left, why)
			continue
		}
		switch _, verr := h.jobs.Verify(r.Context(), id, linkAudit(r).ActorUserID, h.now().UTC()); {
		case verr == nil, errors.Is(verr, store.ErrVerifyRunning):
			started++
		case !errors.Is(verr, hypervisor.ErrNotVerified):
			err = verr
		}
	}
	if matchingBusy(w, err) {
		return
	}
	if err != nil {
		slog.Error("hypervisor: could not verify all guests", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to start the verifications")
		return
	}
	h.advance(r.Context(), "")
	JSON(w, http.StatusAccepted, map[string]any{"queued": started, "not_ready": notReadyJSON(left, h.mayViewHosts(r))})
}

// ConfirmLink handles POST /hosts/{hostId}/hypervisor-link/confirm.
func (h *HypervisorsHandler) ConfirmLink(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	var body struct {
		GuestID    string `json:"guest_id"`
		ExternalID string `json:"external_id"`
	}
	if err := decodeJSON(r, &body); err != nil || body.GuestID == "" || body.ExternalID == "" {
		Error(w, http.StatusBadRequest, "guest_id and external_id are required")
		return
	}
	err := h.jobs.Confirm(r.Context(), host.ID, body.GuestID, body.ExternalID, linkAudit(r), h.now().UTC())
	switch {
	case errors.Is(err, store.ErrConfirmMismatch):
		JSON(w, http.StatusBadRequest, map[string]string{"error": "That is not the ID of the linked guest", "code": "confirm_mismatch"})
	case errors.Is(err, store.ErrConfirmNoEvidence):
		JSON(w, http.StatusConflict, map[string]string{"error": "The host and the guest share no hardware ID or MAC address, so the link cannot be confirmed", "code": "confirm_no_match"})
	case errors.Is(err, store.ErrConfirmAmbiguous):
		JSON(w, http.StatusConflict, map[string]string{"error": "More than one guest matches this host, so the link cannot be confirmed by hand. Use Verify instead", "code": "confirm_ambiguous"})
	case errors.Is(err, store.ErrConfirmOtherHost):
		JSON(w, http.StatusConflict, map[string]string{"error": "Another host matches this guest, so the link cannot be confirmed by hand. Use Verify instead", "code": "confirm_other_host"})
	case errors.Is(err, hypervisor.ErrNotVerified):
		JSON(w, http.StatusConflict, map[string]string{"error": "The link has changed. Load it again", "code": hypervisor.LinkChanged})
	default:
		h.writeChanged(w, r, host.ID, err)
	}
}

type snapshotResponse struct {
	ID              string     `json:"id"`
	HostID          *string    `json:"host_id"`
	HostName        string     `json:"host_name"`
	NodeHostID      *string    `json:"node_host_id"`
	PatchRunID      *string    `json:"patch_run_id"`
	Name            string     `json:"name"`
	NodeName        string     `json:"node_name"`
	ExternalID      string     `json:"external_id"`
	Kind            string     `json:"kind"`
	Platform        string     `json:"platform"`
	IDLabel         string     `json:"id_label"`
	State           string     `json:"state"`
	TakenAt         *time.Time `json:"taken_at"`
	DeleteAfter     time.Time  `json:"delete_after"`
	DeletedAt       *time.Time `json:"deleted_at"`
	Healthy         *bool      `json:"healthy"`
	Frozen          *bool      `json:"frozen"`
	UncoveredMounts *int32     `json:"uncovered_mounts"`
	Attempts        int32      `json:"attempts"`
	LastCode        *string    `json:"last_code"`
	LastError       *string    `json:"last_error"`
	StuckCode       *string    `json:"stuck_code"`
	StuckAt         *time.Time `json:"stuck_at"`
	// Thawed is what the node last said about the guest's file systems, null when it does not know.
	Thawed *bool `json:"thawed"`
	// Clustered is null when the node is no longer in PatchMon.
	Clustered *bool `json:"clustered"`
}

func snapshotJSON(s db.GuestSnapshot, clustered map[string]bool) snapshotResponse {
	if s.StuckAnswers < 2 {
		s.StuckCode, s.StuckAt = nil, pgtype.Timestamptz{}
	}
	var inCluster *bool
	if s.NodeHostID != nil {
		if c, known := clustered[*s.NodeHostID]; known {
			inCluster = &c
		}
	}
	return snapshotResponse{Clustered: inCluster, ID: s.ID, HostID: s.HostID, HostName: s.HostName, NodeHostID: s.NodeHostID, PatchRunID: s.PatchRunID, Name: s.Name, NodeName: s.NodeName, ExternalID: s.ExternalID, Kind: s.Kind, Platform: s.Platform, IDLabel: s.IDLabel,
		UncoveredMounts: s.UncoveredMounts, Attempts: s.Attempts,
		State: s.State, TakenAt: pgtime.PtrTz(s.TakenAt), DeleteAfter: s.DeleteAfter.Time.UTC(), DeletedAt: pgtime.PtrTz(s.DeletedAt), Healthy: s.Healthy, Frozen: s.Frozen, LastCode: s.LastCode, LastError: s.LastError, StuckCode: s.StuckCode, StuckAt: pgtime.PtrTz(s.StuckAt), Thawed: s.Thawed}
}

// ListSnapshots handles GET /hosts/{hostId}/guest-snapshots.
func (h *HypervisorsHandler) ListSnapshots(w http.ResponseWriter, r *http.Request) {
	host := h.loadHost(w, r)
	if host == nil {
		return
	}
	rows, err := h.jobs.Snapshots(r.Context(), host.ID)
	var here []db.GuestSnapshot
	if err == nil {
		here, err = h.jobs.OnNode(r.Context(), host.ID)
	}
	var clustered map[string]bool
	if err == nil {
		clustered, err = h.jobs.Clustered(r.Context(), slices.Concat(rows, here)...)
	}
	if err != nil {
		slog.Error("hypervisor: could not list snapshots", "host_id", host.ID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load snapshots")
		return
	}
	out := make([]snapshotResponse, len(rows))
	for i, s := range rows {
		out[i] = snapshotJSON(s, clustered)
	}
	open := make([]snapshotResponse, len(here))
	for i, s := range here {
		open[i] = snapshotJSON(s, clustered)
	}
	JSON(w, http.StatusOK, map[string]any{"snapshots": out, "open_on_node": open})
}

// ConfirmThawed handles POST /guest-snapshots/{snapshotId}/confirm-thawed.
func (h *HypervisorsHandler) ConfirmThawed(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "snapshotId")
	if !isValidPatchUUID(id) {
		Error(w, http.StatusNotFound, "Snapshot not found")
		return
	}
	err := h.jobs.ConfirmThawed(r.Context(), id, linkAudit(r), h.now().UTC())
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		Error(w, http.StatusNotFound, "Snapshot not found")
	case errors.Is(err, store.ErrNotToConfirm):
		JSON(w, http.StatusConflict, map[string]string{"error": "There is nothing to confirm for this guest, or its hypervisor says that its file systems are still frozen", "code": "thaw_not_confirmable"})
	case err != nil:
		slog.Error("hypervisor: could not confirm that a guest is thawed", "snapshot_id", id, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to store the confirmation")
	default:
		h.advance(r.Context(), "")
		JSON(w, http.StatusOK, map[string]string{"id": id})
	}
}

// DeleteSnapshot handles DELETE /guest-snapshots/{snapshotId}.
func (h *HypervisorsHandler) DeleteSnapshot(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "snapshotId")
	if !isValidPatchUUID(id) {
		Error(w, http.StatusNotFound, "Snapshot not found")
		return
	}
	snap, err := h.jobs.Snapshot(r.Context(), id)
	if err == nil && snap == nil {
		Error(w, http.StatusNotFound, "Snapshot not found")
		return
	}
	state := ""
	if err == nil {
		state, err = h.jobs.Remove(r.Context(), id, linkAudit(r), h.now().UTC())
	}
	var may *store.GuestMayExistError
	if errors.As(err, &may) {
		JSON(w, http.StatusConflict, map[string]string{"error": may.Message(h.mayViewHosts(r)), "code": may.Code})
		return
	}
	if matchingBusy(w, err) {
		return
	}
	if errors.Is(err, store.ErrSnapshotInUse) {
		JSON(w, http.StatusConflict, map[string]string{"error": "This snapshot is not there, a patch run is using it, or its guest is still locked, paused or frozen", "code": "snapshot_in_use"})
		return
	}
	if err != nil {
		slog.Error("hypervisor: could not remove a snapshot", "snapshot_id", id, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to remove the snapshot")
		return
	}
	h.advance(r.Context(), "")
	status := http.StatusAccepted
	if state == "missing" {
		status = http.StatusOK
	}
	JSON(w, status, map[string]string{"id": id, "state": state})
}

func (h *PatchingHandler) runSteps(ctx context.Context) *store.GuestSnapshotsStore {
	if h.readiness == nil {
		return nil
	}
	return store.NewGuestSnapshotsStore(h.readiness.db)
}

type runStepResponse struct {
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Code       *string         `json:"code"`
	Detail     *string         `json:"detail"`
	Params     json.RawMessage `json:"params"`
	StartedAt  *time.Time      `json:"started_at"`
	FinishedAt *time.Time      `json:"finished_at"`
}

// addRunSteps adds the phase, steps and snapshot of a run to its response.
func (h *PatchingHandler) addRunSteps(ctx context.Context, run *db.GetPatchRunByIDRow, resp map[string]interface{}) error {
	steps := []runStepResponse{}
	resp["phase"], resp["guest_snapshot"] = run.Phase, nil
	if s := h.runSteps(ctx); s != nil && len(run.Actions) > 0 {
		rows, snap, err := s.RunSteps(ctx, run.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			steps = append(steps, runStepResponse{Kind: r.Kind, Status: r.Status, Code: r.Code, Detail: r.Detail, Params: r.Params, StartedAt: pgtime.PtrTz(r.StartedAt), FinishedAt: pgtime.PtrTz(r.FinishedAt)})
		}
		if snap != nil {
			clustered, err := s.Clustered(ctx, *snap)
			if err != nil {
				return err
			}
			resp["guest_snapshot"] = snapshotJSON(*snap, clustered)
		}
	}
	resp["steps"] = steps
	return nil
}

func (h *PatchingHandler) patchedWithoutSnapshot(ctx context.Context, run *db.GetPatchRunByIDRow) bool {
	s := h.runSteps(ctx)
	if s == nil || len(run.Actions) == 0 {
		return false
	}
	rows, _, err := s.RunSteps(ctx, run.ID)
	return err == nil && slices.ContainsFunc(rows, func(r db.PatchRunStep) bool { return r.Status == "warned" })
}

// advanceRunSteps queues the step after a run with actions changed. The sweep picks it up when this fails.
func (h *PatchingHandler) advanceRunSteps(_ context.Context, contextHost string, run *db.GetPatchRunByIDRow) {
	if len(run.Actions) == 0 || h.queueClient == nil {
		return
	}
	if err := queue.EnqueueRunSteps(h.queueClient, contextHost, run.ID); err != nil {
		h.log.Warn("patching: could not queue the next step; the sweep will", "patch_run_id", run.ID, "error", err)
	}
}
