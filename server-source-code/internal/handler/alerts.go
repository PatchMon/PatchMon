package handler

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

// AlertsHandler handles alert routes.
type AlertsHandler struct {
	alerts      *store.AlertsStore
	alertConfig *store.AlertConfigStore
	db          database.DBProvider
}

// NewAlertsHandler creates a new alerts handler.
func NewAlertsHandler(alerts *store.AlertsStore, alertConfig *store.AlertConfigStore, db database.DBProvider) *AlertsHandler {
	return &AlertsHandler{alerts: alerts, alertConfig: alertConfig, db: db}
}

// maxAlertsAtOnce is for a request without a page. Its total says how many alerts there are.
const maxAlertsAtOnce = 1000

// successData wraps response for Node/frontend compatibility.
func successData(w http.ResponseWriter, data interface{}) {
	JSON(w, http.StatusOK, map[string]interface{}{"success": true, "data": data})
}

// alertListSeverities and alertListStatuses whitelist the values the Alerts
// page can filter on. Anything else is ignored rather than 400ing, so a stale
// bookmarked URL still renders a list.
var alertListSeverities = map[string]bool{
	"informational": true,
	"warning":       true,
	"error":         true,
	"critical":      true,
}

var alertListStatuses = map[string]bool{
	"open":           true,
	"unacknowledged": true,
	"acknowledged":   true,
	"investigating":  true,
	"escalated":      true,
	"silenced":       true,
	"done":           true,
	"resolved":       true,
}

// List handles GET /alerts.
//
// Sending `page` or `limit` opts into server-side pagination: the response
// gains a `pagination` object and only that page of rows is returned. Without
// either it returns the first maxAlertsAtOnce rows and the total.
func (h *AlertsHandler) List(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	params := store.AlertListParams{
		SortBy:    q.Get("sortBy"),
		SortOrder: q.Get("sortOrder"),
	}

	if alertType := q.Get("type"); alertType != "" && alertType != "all" {
		params.Type = alertType
	}
	if search := q.Get("search"); search != "" {
		if len(search) > 200 {
			search = search[:200]
		}
		params.Search = search
	}
	if sev := strings.ToLower(q.Get("severity")); alertListSeverities[sev] {
		params.Severity = sev
	}
	if status := strings.ToLower(q.Get("status")); alertListStatuses[status] {
		params.Status = status
	}

	params.Handling = store.ParseAlertHandling(q.Get("handling"))
	params.HostID = q.Get("host_id")

	// assignedToMe resolves against the caller, so it wins over an explicit
	// assignment value. The frontend only ever sends one of the two.
	if q.Get("assignedToMe") == "true" {
		userID, _ := r.Context().Value(middleware.UserIDKey).(string)
		if userID != "" {
			params.Assignment = userID
		}
	} else if assignment := q.Get("assignment"); assignment != "" && assignment != "all" {
		params.Assignment = assignment
	}

	pageParam, limitParam := q.Get("page"), q.Get("limit")
	paginated := pageParam != "" || limitParam != ""
	params.Limit = maxAlertsAtOnce
	if paginated {
		page, _ := strconv.Atoi(pageParam)
		if page <= 0 {
			page = 1
		}
		limit, _ := strconv.Atoi(limitParam)
		if limit <= 0 {
			limit = 50
		}
		if limit > 500 {
			limit = 500
		}
		params.Limit = limit
		params.Page = clampPageForLimit(page, limit)
	}

	rows, err := h.alerts.Count(r.Context(), params.Limit)
	place := placeToRead(w, r, readAlertRow*rows, err)
	if place == nil {
		return
	}
	defer place.done()
	alerts, total, err := h.alerts.ListFiltered(r.Context(), params)
	if err != nil {
		slog.Error("alerts: list failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch alerts")
		return
	}

	if !paginated {
		place.json(map[string]interface{}{"success": true, "data": alerts, "total": total})
		return
	}

	pages := (total + params.Limit - 1) / params.Limit
	if pages < 1 {
		pages = 1
	}
	place.json(map[string]interface{}{
		"success": true,
		"data":    alerts,
		"pagination": map[string]interface{}{
			"page":  params.Page,
			"limit": params.Limit,
			"total": total,
			"pages": pages,
		},
	})
}

// Overview handles GET /alerts/overview.
func (h *AlertsHandler) Overview(w http.ResponseWriter, r *http.Request) {
	overview, err := h.alerts.Overview(r.Context(), truncateUTF8(r.URL.Query().Get("tz"), 64), time.Now())
	if err != nil {
		slog.Error("alerts: overview failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch the alert overview")
		return
	}
	successData(w, overview)
}

// ListTypes handles GET /alerts/types. The paginated list can no longer
// derive the type filter options from the rows it holds.
func (h *AlertsHandler) ListTypes(w http.ResponseWriter, r *http.Request) {
	types, err := h.alerts.DistinctTypes(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch alert types")
		return
	}
	successData(w, types)
}

// GetStats handles GET /alerts/stats. host_id keeps only the alerts about that host.
func (h *AlertsHandler) GetStats(w http.ResponseWriter, r *http.Request) {
	stats, err := h.alerts.GetStats(r.Context(), r.URL.Query().Get("host_id"))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch alert stats")
		return
	}
	successData(w, stats)
}

// GetAvailableActions handles GET /alerts/actions.
func (h *AlertsHandler) GetAvailableActions(w http.ResponseWriter, r *http.Request) {
	d := h.db.DB(r.Context())
	actions, err := d.Queries.ListAlertActions(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch available actions")
		return
	}
	// Convert to frontend format: id, name, display_name, description, is_state_action, severity_override
	out := make([]map[string]interface{}, len(actions))
	for i, a := range actions {
		out[i] = map[string]interface{}{
			"id":                a.ID,
			"name":              a.Name,
			"display_name":      a.DisplayName,
			"description":       a.Description,
			"is_state_action":   a.IsStateAction,
			"severity_override": a.SeverityOverride,
		}
	}
	successData(w, out)
}

// GetByID handles GET /alerts/:id.
func (h *AlertsHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	alert, err := h.alerts.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Alert not found")
		return
	}
	successData(w, alert)
}

const alertHistoryPage = 200

// GetHistory handles GET /alerts/:id/history: the newest first, and more with page.
func (h *AlertsHandler) GetHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	d := h.db.DB(r.Context())
	total, err := d.Queries.CountAlertHistory(r.Context(), id)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch alert history")
		return
	}
	page := clampPageForLimit(parseIntQuery(r, "page", 1), alertHistoryPage)
	rows, err := d.Queries.ListAlertHistoryByAlertID(r.Context(), db.ListAlertHistoryByAlertIDParams{AlertID: id, RowLimit: alertHistoryPage, RowOffset: int32((page - 1) * alertHistoryPage)})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to fetch alert history")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"success": true, "data": alertHistoryResponse(rows), "total": total, "page": page})
}

func alertHistoryResponse(rows []db.ListAlertHistoryByAlertIDRow) []map[string]interface{} {
	out := make([]map[string]interface{}, len(rows))
	for i, row := range rows {
		u := map[string]interface{}{}
		if row.UserIDVal != nil {
			u["id"] = *row.UserIDVal
			if row.Username != nil {
				u["username"] = *row.Username
			}
			if row.Email != nil {
				u["email"] = *row.Email
			}
			u["first_name"] = row.FirstName
			u["last_name"] = row.LastName
		}
		var meta interface{} = map[string]interface{}{}
		if len(row.Metadata) > 0 && json.Valid(row.Metadata) {
			meta = json.RawMessage(row.Metadata)
		}
		out[i] = map[string]interface{}{
			"id":         row.ID,
			"alert_id":   row.AlertID,
			"user_id":    row.UserID,
			"action":     row.Action,
			"metadata":   meta,
			"created_at": row.CreatedAt.Time,
			"user":       u,
		}
	}
	return out
}

// PerformAction handles POST /alerts/:id/action.
func (h *AlertsHandler) PerformAction(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	var req struct {
		Action   string                 `json:"action"`
		Metadata map[string]interface{} `json:"metadata" max:"1024"`
	}
	if err := decodeJSON(r, &req); err != nil || req.Action == "" {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	d := h.db.DB(r.Context())

	action, err := d.Queries.GetAlertActionByName(r.Context(), req.Action)
	if err != nil {
		Error(w, http.StatusBadRequest, "Invalid action")
		return
	}

	_, err = h.alerts.GetByID(r.Context(), id)
	if err != nil {
		Error(w, http.StatusNotFound, "Alert not found")
		return
	}

	// State actions (resolved, done, etc.) set is_active=false, resolved_at, resolved_by
	if action.IsStateAction {
		var uid *string
		if userID != "" {
			uid = &userID
		}
		if err := h.alerts.UpdateResolved(r.Context(), id, uid); err != nil {
			Error(w, http.StatusInternalServerError, "Failed to perform action")
			return
		}
	} else {
		// Non-state (assigned, silenced, etc.) - keep active
		if err := h.alerts.UpdateUnresolve(r.Context(), id); err != nil {
			Error(w, http.StatusInternalServerError, "Failed to perform action")
			return
		}
	}

	meta := req.Metadata
	if meta == nil {
		meta = map[string]interface{}{}
	}
	var uid *string
	if userID != "" {
		uid = &userID
	}
	if err := h.alerts.RecordHistory(r.Context(), id, uid, req.Action, meta); err != nil {
		slog.Error("alerts: failed to record action history", "alert_id", id, "action", req.Action, "error", err)
	}
	if err := d.Queries.UpdateAlert(r.Context(), id); err != nil {
		slog.Error("alerts: failed to update alert timestamp", "alert_id", id, "error", err)
	}

	updated, _ := h.alerts.GetByID(r.Context(), id)
	successData(w, updated)
}

// Assign handles POST /alerts/:id/assign.
func (h *AlertsHandler) Assign(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	if err := decodeJSON(r, &req); err != nil || req.UserID == "" {
		Error(w, http.StatusBadRequest, "userId required")
		return
	}
	if err := h.alerts.UpdateAssignment(r.Context(), id, req.UserID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to assign alert")
		return
	}
	d := h.db.DB(r.Context())
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	var uid *string
	if userID != "" {
		uid = &userID
	}
	if err := h.alerts.RecordHistory(r.Context(), id, uid, "assigned", map[string]interface{}{"assigned_to": req.UserID}); err != nil {
		slog.Error("alerts: failed to record assign history", "alert_id", id, "error", err)
	}
	if err := d.Queries.UpdateAlert(r.Context(), id); err != nil {
		slog.Error("alerts: failed to update alert timestamp", "alert_id", id, "error", err)
	}

	updated, _ := h.alerts.GetByID(r.Context(), id)
	successData(w, updated)
}

// Unassign handles POST /alerts/:id/unassign.
func (h *AlertsHandler) Unassign(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	if err := h.alerts.UpdateUnassign(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to unassign alert")
		return
	}
	d := h.db.DB(r.Context())
	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	var uid *string
	if userID != "" {
		uid = &userID
	}
	if err := h.alerts.RecordHistory(r.Context(), id, uid, "unassigned", map[string]interface{}{}); err != nil {
		slog.Error("alerts: failed to record unassign history", "alert_id", id, "error", err)
	}
	if err := d.Queries.UpdateAlert(r.Context(), id); err != nil {
		slog.Error("alerts: failed to update alert timestamp", "alert_id", id, "error", err)
	}

	updated, _ := h.alerts.GetByID(r.Context(), id)
	successData(w, updated)
}

// Delete handles DELETE /alerts/:id.
func (h *AlertsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		Error(w, http.StatusBadRequest, "Alert ID required")
		return
	}
	if err := h.alerts.Delete(r.Context(), id); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete alert")
		return
	}
	successData(w, map[string]interface{}{"deleted": true})
}

// BulkDelete handles POST /alerts/bulk-delete.
func (h *AlertsHandler) BulkDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AlertIDs []string `json:"alertIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.AlertIDs) == 0 {
		Error(w, http.StatusBadRequest, "alertIds required")
		return
	}
	if err := h.alerts.BulkDelete(r.Context(), req.AlertIDs); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete alerts")
		return
	}
	successData(w, map[string]interface{}{"deleted": len(req.AlertIDs)})
}

// BulkAction handles POST /alerts/bulk-action.
func (h *AlertsHandler) BulkAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AlertIDs []string `json:"alertIds"`
		Action   string   `json:"action"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.AlertIDs) == 0 {
		Error(w, http.StatusBadRequest, "alertIds required")
		return
	}
	if req.Action == "" {
		Error(w, http.StatusBadRequest, "action required")
		return
	}

	userID, _ := r.Context().Value(middleware.UserIDKey).(string)
	d := h.db.DB(r.Context())

	action, err := d.Queries.GetAlertActionByName(r.Context(), req.Action)
	if err != nil {
		Error(w, http.StatusBadRequest, "Invalid action")
		return
	}

	var uid *string
	if userID != "" {
		uid = &userID
	}

	for _, id := range req.AlertIDs {
		if action.IsStateAction {
			if err := h.alerts.UpdateResolved(r.Context(), id, uid); err != nil {
				slog.Error("alerts: bulk-action resolve failed", "alert_id", id, "error", err)
				continue
			}
		} else {
			if err := h.alerts.UpdateUnresolve(r.Context(), id); err != nil {
				slog.Error("alerts: bulk-action unresolve failed", "alert_id", id, "error", err)
				continue
			}
		}
		if err := h.alerts.RecordHistory(r.Context(), id, uid, req.Action, map[string]interface{}{}); err != nil {
			slog.Error("alerts: bulk-action record history failed", "alert_id", id, "error", err)
		}
		if err := d.Queries.UpdateAlert(r.Context(), id); err != nil {
			slog.Error("alerts: bulk-action update alert timestamp failed", "alert_id", id, "error", err)
		}
	}

	successData(w, map[string]interface{}{"processed": len(req.AlertIDs)})
}
