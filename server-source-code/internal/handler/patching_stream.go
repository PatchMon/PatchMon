package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/patchstream"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"
)

// patchStreamUpgrader is the WebSocket upgrader used for patch-run live streams.
var patchStreamUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin:     middleware.SameOrigin,
}

// patchStreamWriteTimeout bounds any single write to a connected browser so a
// stuck client can't pin a goroutine indefinitely.
const patchStreamWriteTimeout = 10 * time.Second

// patchStreamPingInterval is how often we send a ping frame to keep the
// connection alive through intermediaries.
const patchStreamPingInterval = 30 * time.Second

// ServeRunStream handles GET /patching/runs/{id}/stream.
// It upgrades to a WebSocket, sends an initial snapshot of the current run
// (stage + persisted shell_output), then forwards every live event published
// to the in-process hub for this patch run.
//
// Authentication is handled by the outer Auth middleware (JWT cookie / bearer).
// RBAC is enforced by RequirePermission("can_view_hosts") on the route.
// Because runs belong to a tenant-scoped host, the tenant middleware that
// precedes this handler already limits the patchRuns store to the caller's
// tenant, so looking up by ID will fail for cross-tenant access.
func (h *PatchingHandler) ServeRunStream(w http.ResponseWriter, r *http.Request) {
	if h.hub == nil {
		http.Error(w, "Streaming not available", http.StatusServiceUnavailable)
		return
	}
	patchRunID := chi.URLParam(r, "id")
	if !isValidPatchUUID(patchRunID) {
		http.Error(w, "Invalid run ID", http.StatusBadRequest)
		return
	}

	// Tenant-scoped lookup. If the run doesn't exist in this tenant's DB we
	// reject the upgrade instead of completing it.
	place := placeForRun(w, r, h.patchRuns, patchRunID)
	if place == nil {
		return
	}
	defer place.done()
	run, err := h.patchRuns.GetWithOutput(r.Context(), patchRunID)
	if err != nil || run == nil {
		http.Error(w, "Patch run not found", http.StatusNotFound)
		return
	}

	// Subscribe before upgrading so we never miss an event that fires
	// between snapshot-send and the first read of the hub channel.
	events, unsubscribe := h.hub.Subscribe(patchRunID)
	defer unsubscribe()

	conn, err := patchStreamUpgrader.Upgrade(w, r, nil)
	if err != nil {
		h.log.Debug("patching stream upgrade failed", "patch_run_id", patchRunID, "error", err)
		return
	}
	defer func() { _ = conn.Close() }()

	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	remove := h.outputStreams.add(r.Context(), userID, requestSessionID(r), func(reason string) {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, reason), time.Now().Add(time.Second))
		_ = conn.Close()
	})
	defer remove()
	// The account may have changed between the session check and add.
	if h.streamSessions != nil {
		if st, err := h.streamSessions.GetAuthState(r.Context(), requestSessionID(r), userID); err != nil || st == nil {
			return
		}
	}

	// Close the connection as soon as the client goes away. We don't parse
	// incoming frames (the client is read-only for live output today), but
	// we still read so gorilla/websocket can process control frames and
	// detect disconnect promptly.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		conn.SetReadLimit(1024)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	// Send the initial snapshot: current stage + whatever output is already
	// persisted in the database. The frontend uses this to prime the terminal
	// buffer before the first live chunk arrives.
	snapshot := map[string]any{
		"type":          "snapshot",
		"patch_run_id":  patchRunID,
		"stage":         run.Status,
		"shell_output":  run.ShellOutput,
		"error_message": stringPtrValue(run.ErrorMessage),
	}
	place.send(func() { err = writeJSONWithDeadline(conn, snapshot) })
	if err != nil {
		return
	}
	place.done()

	// If the run is already in a terminal state when the client connects,
	// there is nothing live to wait for; emit a synthetic done and return.
	// A run that is stopping still sends output until its agent reports the end.
	if isTerminalPatchStatus(run.Status) && !runStopping(run.Status, run.AgentEndPending, run.DryRun) {
		_ = writeJSONWithDeadline(conn, map[string]any{
			"type":         "done",
			"patch_run_id": patchRunID,
			"stage":        run.Status,
		})
		return
	}

	pingTicker := time.NewTicker(patchStreamPingInterval)
	defer pingTicker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-readDone:
			return
		case <-pingTicker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(patchStreamWriteTimeout))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case ev, ok := <-events:
			if !ok {
				return
			}
			if err := writeJSONWithDeadline(conn, ev); err != nil {
				return
			}
			if ev.Type == patchstream.EventDone {
				return
			}
		}
	}
}

// StopRun handles POST /patching/runs/{id}/stop.
// Authoritative DB-side cancel: marks the run cancelled in the database first
// and only then sends a courtesy patch_run_stop to the agent (when connected)
// so the subprocess can be SIGINT'd. With this ordering, an offline / stale /
// crashed agent can't leave the row stuck in "running" forever.
func (h *PatchingHandler) StopRun(w http.ResponseWriter, r *http.Request) {
	patchRunID := chi.URLParam(r, "id")
	if !isValidPatchUUID(patchRunID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid run ID"})
		return
	}
	if h.registry == nil {
		JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Agent registry unavailable"})
		return
	}

	run, err := h.patchRuns.GetByID(r.Context(), patchRunID)
	if err != nil || run == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Patch run not found"})
		return
	}
	if isTerminalPatchStatus(run.Status) {
		JSON(w, http.StatusConflict, map[string]string{"error": "Run already finished"})
		return
	}

	host, err := h.hosts.GetByID(r.Context(), run.HostID)
	if err != nil || host == nil {
		JSON(w, http.StatusNotFound, map[string]string{"error": "Host not found"})
		return
	}

	// Apply DB-side cancellation first. The Cancel store method's underlying
	// query has a status guard, so a zero-row result means another path
	// (sweeper, agent disconnect handler, late agent message) already
	// terminated this run since we read it above.
	reason := "Cancelled by user"
	if key := middleware.GetApiToken(r.Context()); key != nil {
		reason = "Stopped by API credential " + strconv.Quote(key.TokenName)
	}
	rows, err := h.patchRuns.Cancel(r.Context(), patchRunID, reason)
	if errors.Is(err, clientscope.ErrAccessChanged) {
		writeRunRequestError(w, accessChanged())
		return
	}
	if err != nil {
		h.log.Error("patching: failed to mark run cancelled", "patch_run_id", patchRunID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to cancel run"})
		return
	}
	if rows == 0 {
		JSON(w, http.StatusConflict, map[string]string{"error": "Run already finished"})
		return
	}

	h.advanceRunSteps(r.Context(), hostFromRequest(r), run)

	cancelledVia := "db_only"
	if agentConnectedHere(r.Context(), h.registry, host.ApiID) {
		msg, mErr := json.Marshal(map[string]any{
			"type":         "patch_run_stop",
			"patch_run_id": patchRunID,
		})
		if mErr != nil {
			// We've already marked the row cancelled in the DB; the courtesy
			// signal failure shouldn't fail the request.
			h.log.Warn("patching: failed to encode patch_run_stop", "patch_run_id", patchRunID, "error", mErr)
		} else {
			// Serialised write with a bounded deadline that is reset automatically
			// so we don't poison subsequent writers on this shared agent connection.
			if sendErr := h.registry.SendMessageScopedWithTimeout(host.ApiID, hostctx.TenantHostKey(r.Context()), websocket.TextMessage, msg, patchStreamWriteTimeout); sendErr != nil {
				h.log.Warn("patching: failed to send patch_run_stop to agent (cancel still applied DB-side)", "host_id", host.ID, "patch_run_id", patchRunID, "error", sendErr)
			} else {
				cancelledVia = "agent_signal"
				h.log.Info("patching: patch_run_stop sent", "patch_run_id", patchRunID, "host_id", host.ID)
			}
		}
	} else {
		h.log.Info("patching: cancel applied DB-only, agent not connected", "patch_run_id", patchRunID, "host_id", host.ID)
	}

	JSON(w, http.StatusOK, map[string]any{"ok": true, "cancelled_via": cancelledVia})
}

// writeJSONWithDeadline marshals v and writes it as a single text frame under
// the configured write deadline.
func writeJSONWithDeadline(conn *websocket.Conn, v any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(patchStreamWriteTimeout))
	return conn.WriteJSON(v)
}

// isTerminalPatchStatus reports whether a run has already reached a final state.
func isTerminalPatchStatus(status string) bool {
	switch status {
	case "completed", "failed", "cancelled", "timed_out", "agent_disconnected", "validated", "dry_run_completed", "declined", "approved":
		return true
	default:
		return false
	}
}

// stringPtrValue dereferences a nullable string from the DB layer.
func stringPtrValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// SetStreamDependencies attaches stream and agent-registry collaborators to
// the handler. Kept as a setter so the existing constructor signature doesn't
// churn across every call-site.
func (h *PatchingHandler) SetStreamDependencies(hub *patchstream.Hub, registry *agentregistry.Registry) {
	h.hub = hub
	h.registry = registry
}

// WithOutputStreams lets a change to a user's account close the output streams they have open.
func (h *PatchingHandler) WithOutputStreams(streams *TerminalConns, sessions *store.SessionsStore) *PatchingHandler {
	h.outputStreams = streams
	h.streamSessions = sessions
	return h
}
