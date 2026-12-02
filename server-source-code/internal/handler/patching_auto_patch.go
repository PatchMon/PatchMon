package handler

import (
	"context"
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

const (
	auditEventAutoPatchHost   = "auto_patch_host"
	auditEventAutoPatchPolicy = "auto_patch_policy"
)

// SetAuditLogs makes changes to automated patching leave an audit record.
func (h *PatchingHandler) SetAuditLogs(audit *store.AuditLogsStore) {
	h.audit = audit
}

// ListAutoPatchHosts handles GET /patching/policies/:id/auto-patch-hosts.
func (h *PatchingHandler) ListAutoPatchHosts(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !isValidPatchUUID(id) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid policy ID"})
		return
	}
	policy, ok := h.loadPolicy(w, r, id)
	if !ok {
		return
	}
	targets, err := h.patchPolicies.AutoPatchTargets(r.Context(), policy.ID)
	if err != nil {
		h.log.Error("patching: list auto-patch hosts error", "policy_id", id, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to load hosts"})
		return
	}
	out := make([]map[string]any, len(targets))
	for i, t := range targets {
		out[i] = map[string]any{
			"id":            t.ID,
			"friendly_name": t.FriendlyName,
			"hostname":      t.Hostname,
			"allowed":       t.Allowed,
			"state":         t.State,
		}
	}
	JSON(w, http.StatusOK, out)
}

// SetHostAutoPatch handles PUT /patching/hosts/:hostId/auto-patch.
func (h *PatchingHandler) SetHostAutoPatch(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if !isValidPatchUUID(hostID) {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid host ID"})
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON"})
		return
	}
	if body.Enabled == nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "enabled is required"})
		return
	}
	host, ok := loadHost(w, r, h.hosts, hostID)
	if !ok {
		return
	}
	actorID, _ := r.Context().Value(middleware.UserIDKey).(string)
	var by *string
	if actorID != "" {
		by = &actorID
	}
	changed, err := h.patchPolicies.SetAutoPatchHostAllowed(r.Context(), host.ID, *body.Enabled, by)
	if err != nil {
		h.log.Error("patching: set auto-patch host error", "host_id", host.ID, "error", err)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save"})
		return
	}
	if changed {
		h.recordAutoPatchAudit(r, auditEventAutoPatchHost, map[string]any{
			"host_id":   host.ID,
			"host_name": host.FriendlyName,
			"enabled":   *body.Enabled,
		})
	}
	JSON(w, http.StatusOK, map[string]bool{"enabled": *body.Enabled})
}

// auditAutoPatchPolicy records a change to the schedule of a policy. before is nil for a new policy.
func (h *PatchingHandler) auditAutoPatchPolicy(r *http.Request, before, after *db.PatchPolicy) {
	old := store.AutoPatchConfig{}
	if before != nil {
		old = store.AutoPatchConfigOf(before)
	}
	cur := store.AutoPatchConfigOf(after)
	if cur == old || (before == nil && !cur.Enabled) {
		return
	}
	h.recordAutoPatchAudit(r, auditEventAutoPatchPolicy, map[string]any{
		"policy_id":       after.ID,
		"policy_name":     after.Name,
		"enabled":         cur.Enabled,
		"days":            cur.Days,
		"time":            cur.Time,
		"stagger_minutes": cur.StaggerMinutes,
		"auto_reboot":     cur.AutoReboot,
	})
}

func (h *PatchingHandler) recordAutoPatchAudit(r *http.Request, event string, metadata map[string]any) {
	if h.audit == nil {
		return
	}
	// The change is already saved, so a client that went away must not lose the record.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
	defer cancel()
	actorID, _ := r.Context().Value(middleware.UserIDKey).(string)
	if err := h.audit.Record(ctx, newAuditEntry(r, event, actorID, "", true, metadata)); err != nil {
		h.log.Error("patching: audit write failed", "event", event, "error", err)
	}
}
