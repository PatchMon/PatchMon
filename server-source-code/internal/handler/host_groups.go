package handler

import (
	"net/http"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

// HostGroupsHandler handles host group routes.
type HostGroupsHandler struct {
	hostGroups *store.HostGroupsStore
	hosts      *store.HostsStore
	vulnFlips  *VulnScanFlips
	guard      *PolicyGuard
	loopNotes  *CoordinationLoopNotifier
}

// WithCoordinationLoops queues a loop check when a group an after rule uses is deleted.
func (h *HostGroupsHandler) WithCoordinationLoops(n *CoordinationLoopNotifier) *HostGroupsHandler {
	h.loopNotes = n
	return h
}

// WithPolicyGuard refuses deleting a group when its members would fall back to automatic, rebooting
// patching that the caller may not set up.
func (h *HostGroupsHandler) WithPolicyGuard(g *PolicyGuard) *HostGroupsHandler {
	h.guard = g
	return h
}

// WithVulnScanFlips starts a CVE scan on members whose scanning deleting their group turned on.
func (h *HostGroupsHandler) WithVulnScanFlips(f *VulnScanFlips) *HostGroupsHandler {
	h.vulnFlips = f
	return h
}

// NewHostGroupsHandler creates a new host groups handler.
func NewHostGroupsHandler(hostGroups *store.HostGroupsStore, hosts *store.HostsStore) *HostGroupsHandler {
	return &HostGroupsHandler{hostGroups: hostGroups, hosts: hosts}
}

// List handles GET /host-groups.
func (h *HostGroupsHandler) List(w http.ResponseWriter, r *http.Request) {
	place := placeForRows(w, r, h.hostGroups, `SELECT name, description, color FROM host_groups`)
	if place == nil {
		return
	}
	defer place.done()
	rows, err := h.hostGroups.ListWithHostCount(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load host groups")
		return
	}
	// Build response with _count.hosts for frontend compatibility
	data := make([]map[string]interface{}, len(rows))
	for i, row := range rows {
		color := "#3B82F6"
		if row.Color != nil {
			color = *row.Color
		}
		createdAt, updatedAt := time.Time{}, time.Time{}
		if row.CreatedAt.Valid {
			createdAt = row.CreatedAt.Time
		}
		if row.UpdatedAt.Valid {
			updatedAt = row.UpdatedAt.Time
		}
		data[i] = map[string]interface{}{
			"id":          row.ID,
			"name":        row.Name,
			"description": row.Description,
			"color":       color,
			"created_at":  createdAt,
			"updated_at":  updatedAt,
			"_count":      map[string]interface{}{"hosts": int(row.HostCount)},
		}
	}
	place.json(data)
}

const storedGroups = `SELECT COALESCE(SUM(octet_length(name) + COALESCE(octet_length(description), 0) + COALESCE(octet_length(color), 0) + 200), 0)::bigint FROM host_groups WHERE id <> $1`

func groupSize(g *models.HostGroup) int {
	return len(g.Name) + len(strDeref(g.Description)) + len(strDeref(g.Color)) + storedText
}

// GetByID handles GET /host-groups/:id.
func (h *HostGroupsHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	group, err := h.hostGroups.GetByID(r.Context(), id)
	if err != nil || group == nil {
		Error(w, http.StatusNotFound, "Host group not found")
		return
	}
	JSON(w, http.StatusOK, group)
}

// Create handles POST /host-groups.
func (h *HostGroupsHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string  `json:"name" max:"255"`
		Description *string `json:"description" max:"2000"`
		Color       *string `json:"color" max:"50"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.Name == "" {
		Error(w, http.StatusBadRequest, "Name is required")
		return
	}
	color := "#3B82F6"
	if req.Color != nil {
		color = *req.Color
	}
	g := &models.HostGroup{
		Name:        req.Name,
		Description: req.Description,
		Color:       &color,
	}
	if noRoom(w, r, h.hostGroups, "host groups", 0, groupSize(g), storedGroups, "") {
		return
	}
	if err := h.hostGroups.Create(r.Context(), g); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create host group")
		return
	}
	JSON(w, http.StatusCreated, g)
}

// Update handles PUT /host-groups/:id.
func (h *HostGroupsHandler) Update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	group, err := h.hostGroups.GetByID(r.Context(), id)
	if err != nil || group == nil {
		Error(w, http.StatusNotFound, "Host group not found")
		return
	}
	var req struct {
		Name        *string `json:"name" max:"255"`
		Description *string `json:"description" max:"2000"`
		Color       *string `json:"color" max:"50"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	before := groupSize(group)
	if req.Name != nil {
		group.Name = *req.Name
	}
	if req.Description != nil {
		group.Description = req.Description
	}
	if req.Color != nil {
		group.Color = req.Color
	}
	if size := groupSize(group); size > before && noRoom(w, r, h.hostGroups, "host groups", 0, size, storedGroups, id) {
		return
	}
	if err := h.hostGroups.Update(r.Context(), group); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update host group")
		return
	}
	JSON(w, http.StatusOK, group)
}

// Delete handles DELETE /host-groups/:id.
func (h *HostGroupsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	_, err := h.hostGroups.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Host group not found")
		return
	}
	var before map[string]bool
	if members, err := h.hostGroups.GetHostIDs(r.Context(), id); err == nil {
		before = h.vulnFlips.Before(r.Context(), members)
	}
	ruled := h.loopNotes.Touches(r.Context(), []string{id}, nil)
	if err := h.hostGroups.DeleteChecked(r.Context(), id, h.guard.For(r, hostsInGroup(id))); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to delete host group")
		return
	}
	if ruled {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		h.loopNotes.Recompute(r.Context(), actor)
	}
	h.vulnFlips.After(r, before)
	JSON(w, http.StatusOK, map[string]string{"message": "Host group deleted successfully"})
}

// GetHosts handles GET /host-groups/:id/hosts.
func (h *HostGroupsHandler) GetHosts(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	_, err := h.hostGroups.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Host group not found")
		return
	}
	hostIDs, err := h.hostGroups.GetHostIDs(r.Context(), id)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	if len(hostIDs) == 0 {
		JSON(w, http.StatusOK, []store.HostSummary{})
		return
	}
	hostsList, err := h.hosts.List(r.Context(), hostIDs...)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	JSON(w, http.StatusOK, store.NewHostSummaries(hostsList))
}
