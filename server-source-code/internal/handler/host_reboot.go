package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/hostreboot"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
)

const (
	auditEventHostReboot = "host_reboot"
	maxBulkReboot        = 200
)

// WithReboot enables the reboot endpoints.
func (h *HostsHandler) WithReboot(svc *hostreboot.Service, audit *store.AuditLogsStore) *HostsHandler {
	h.reboot = svc
	h.audit = audit
	return h
}

type rebootOptions struct {
	DelayMinutes *int   `json:"delay_minutes"`
	Reason       string `json:"reason"`
}

// RebootHost handles POST /hosts/:hostId/reboot.
// Body (optional): { delay_minutes?: 1-60, reason?: string }
func (h *HostsHandler) RebootHost(w http.ResponseWriter, r *http.Request) {
	if h.reboot == nil {
		Error(w, http.StatusServiceUnavailable, "Rebooting hosts is unavailable without Redis")
		return
	}
	var body rebootOptions
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	delay, err := hostreboot.ValidDelay(body.DelayMinutes)
	if err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	hostID := chi.URLParam(r, "hostId")
	if !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	host, ok := loadHost(w, r, h.hosts, hostID)
	if !ok {
		return
	}
	res := h.rebootHost(r, host, delay, hostreboot.CleanReason(body.Reason))
	if res.Code != hostreboot.CodeScheduled {
		JSON(w, rebootStatus(res.Code), map[string]any{"error": res.Message, "code": res.Code})
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"message":       res.Message,
		"delay_minutes": delay,
	})
}

// BulkRebootHosts handles POST /hosts/bulk/reboot.
// Body: { hostIds: [...], delay_minutes?: 1-60, reason?: string }
// Each host succeeds or fails on its own; results lists every one.
func (h *HostsHandler) BulkRebootHosts(w http.ResponseWriter, r *http.Request) {
	if h.reboot == nil {
		Error(w, http.StatusServiceUnavailable, "Rebooting hosts is unavailable without Redis")
		return
	}
	var body struct {
		HostIDs []string `json:"hostIds"`
		rebootOptions
	}
	if err := decodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	ids := make([]string, 0, len(body.HostIDs))
	seen := make(map[string]bool, len(body.HostIDs))
	for _, id := range body.HostIDs {
		if !isValidUUID(id) {
			Error(w, http.StatusBadRequest, "Invalid host ID")
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		Error(w, http.StatusBadRequest, "At least one host ID is required")
		return
	}
	if len(ids) > maxBulkReboot {
		Error(w, http.StatusBadRequest, fmt.Sprintf("At most %d hosts can be rebooted at once", maxBulkReboot))
		return
	}
	delay, err := hostreboot.ValidDelay(body.DelayMinutes)
	if err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	hosts, err := h.hosts.GetByIDs(r.Context(), ids)
	if err != nil {
		slog.Error("bulk reboot: host lookup failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	byID := make(map[string]*models.Host, len(hosts))
	for i := range hosts {
		byID[hosts[i].ID] = &hosts[i]
	}

	type hostResult struct {
		HostID  string          `json:"host_id"`
		Name    string          `json:"name"`
		Code    hostreboot.Code `json:"code"`
		Message string          `json:"message"`
	}
	reason := hostreboot.CleanReason(body.Reason)
	results := make([]hostResult, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		host := byID[id]
		if host == nil {
			results[i] = hostResult{HostID: id, Code: "not_found", Message: "Host not found"}
			continue
		}
		wg.Go(func() {
			res := h.rebootHost(r, host, delay, reason)
			results[i] = hostResult{HostID: id, Name: host.FriendlyName, Code: res.Code, Message: res.Message}
		})
	}
	wg.Wait()

	scheduled := 0
	for _, res := range results {
		if res.Code == hostreboot.CodeScheduled {
			scheduled++
		}
	}
	JSON(w, http.StatusOK, map[string]any{
		"message":       fmt.Sprintf("Restart scheduled on %d of %d host(s)", scheduled, len(ids)),
		"scheduled":     scheduled,
		"delay_minutes": delay,
		"results":       results,
	})
}

func (h *HostsHandler) rebootHost(r *http.Request, host *models.Host, delay int, reason string) hostreboot.Result {
	res := h.reboot.Request(r.Context(), host, delay, reason)
	actorID, _ := r.Context().Value(middleware.UserIDKey).(string)
	slog.Info("host reboot requested", "host_id", host.ID, "actor_id", actorID, "delay_minutes", delay, "outcome", res.Code)
	if h.audit != nil {
		// The restart may already be scheduled, so a client that went away must not lose the record.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		defer cancel()
		entry := newAuditEntry(r, auditEventHostReboot, actorID, "", res.Code == hostreboot.CodeScheduled, map[string]any{
			"host_id":       host.ID,
			"host_name":     host.FriendlyName,
			"delay_minutes": delay,
			"reason":        reason,
			"outcome":       res.Code,
		})
		if err := h.audit.Record(ctx, entry); err != nil {
			slog.Error("host reboot: audit write failed", "host_id", host.ID, "error", err)
		}
	}
	return res
}

func rebootStatus(code hostreboot.Code) int {
	switch code {
	case hostreboot.CodeBlocked, hostreboot.CodeNotNeeded, hostreboot.CodePatchRunning, hostreboot.CodeRefused:
		return http.StatusConflict
	case hostreboot.CodeNotConnected:
		return http.StatusServiceUnavailable
	case hostreboot.CodeNoResponse:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}
