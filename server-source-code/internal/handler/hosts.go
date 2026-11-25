package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"golang.org/x/crypto/bcrypt"
)

// HostsHandler handles hosts routes.
type HostsHandler struct {
	hosts             *store.HostsStore
	hostGroups        *store.HostGroupsStore
	settings          *store.SettingsStore
	queueClient       *asynq.Client
	registry          *agentregistry.Registry
	integrationStatus *store.IntegrationStatusStore
	pendingConfig     *store.PendingConfigStore
	db                database.DBProvider
	notify            *notifications.Emitter
	queueInspector    *asynq.Inspector
}

// NewHostsHandler creates a new hosts handler.
func NewHostsHandler(hosts *store.HostsStore, hostGroups *store.HostGroupsStore, settings *store.SettingsStore, queueClient *asynq.Client, registry *agentregistry.Registry, integrationStatus *store.IntegrationStatusStore, pendingConfig *store.PendingConfigStore, db database.DBProvider, notify *notifications.Emitter) *HostsHandler {
	return &HostsHandler{
		hosts:             hosts,
		hostGroups:        hostGroups,
		settings:          settings,
		queueClient:       queueClient,
		registry:          registry,
		integrationStatus: integrationStatus,
		pendingConfig:     pendingConfig,
		db:                db,
		notify:            notify,
	}
}

func (h *HostsHandler) WithQueueInspector(i *asynq.Inspector) *HostsHandler {
	h.queueInspector = i
	return h
}

// List handles GET /hosts.
func (h *HostsHandler) List(w http.ResponseWriter, r *http.Request) {
	hosts, err := h.hosts.List(r.Context())
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	JSON(w, http.StatusOK, hosts)
}

// Options handles GET /hosts/options.
func (h *HostsHandler) Options(w http.ResponseWriter, r *http.Request) {
	search := r.URL.Query().Get("search")
	if len(search) > 200 {
		search = search[:200]
	}
	limit := parseIntQuery(r, "limit", 100)
	offset := parseIntQuery(r, "offset", 0)
	if limit > 5000 {
		limit = 5000
	}
	options, err := h.hosts.ListOptions(r.Context(), search, limit, offset)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load host options")
		return
	}
	JSON(w, http.StatusOK, options)
}

// AdminList handles GET /hosts/admin/list.
func (h *HostsHandler) AdminList(w http.ResponseWriter, r *http.Request) {
	returnAll := r.URL.Query().Get("all") == "true"
	page := parseIntQuery(r, "page", 1)
	pageSize := parseIntQuery(r, "pageSize", 100)
	if pageSize > 500 {
		pageSize = 500
	}
	if returnAll {
		pageSize = 10000
	}
	offset := (page - 1) * pageSize

	hosts, err := h.hosts.ListPaginated(r.Context(), pageSize, offset)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	total, _ := h.hosts.Count(r.Context())

	// Batch-fetch host groups for all hosts
	hostIDs := make([]string, len(hosts))
	for i := range hosts {
		hostIDs[i] = hosts[i].ID
	}
	groupsByHost, _ := h.hosts.GetHostGroupsForHosts(r.Context(), hostIDs)

	// Enrich with host groups
	staleCutoff := h.hosts.StaleCutoff(r.Context())
	data := make([]map[string]interface{}, len(hosts))
	for i, host := range hosts {
		groups := groupsByHost[host.ID]
		if groups == nil {
			groups = []models.HostGroup{}
		}
		data[i] = hostToResponse(&host, groups, staleCutoff)
	}

	totalPages := 1
	if !returnAll && pageSize > 0 {
		totalPages = (total + pageSize - 1) / pageSize
		if totalPages < 1 {
			totalPages = 1
		}
	}
	if returnAll {
		pageSize = total
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"data": data,
		"pagination": map[string]interface{}{
			"total": total, "page": page, "pageSize": pageSize, "totalPages": totalPages,
		},
	})
}

// GetByID handles GET /hosts/:hostId.
func (h *HostsHandler) GetByID(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	groups, _ := h.hosts.GetHostGroups(r.Context(), host.ID)
	JSON(w, http.StatusOK, hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())))
}

func newPendingHost(friendlyName, machineID, apiID, apiKeyHash string) *models.Host {
	return &models.Host{
		MachineID:    &machineID,
		FriendlyName: friendlyName,
		OSType:       "unknown",
		OSVersion:    "unknown",
		Status:       "pending",
		ApiID:        apiID,
		ApiKey:       apiKeyHash,
		AutoUpdate:   true,
	}
}

// Create handles POST /hosts/create.
func (h *HostsHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FriendlyName      string   `json:"friendly_name"`
		HostGroupIds      []string `json:"hostGroupIds"`
		DockerEnabled     *bool    `json:"docker_enabled"`
		ComplianceEnabled *bool    `json:"compliance_enabled"`
		ExpectedPlatform  *string  `json:"expected_platform"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.FriendlyName == "" {
		Error(w, http.StatusBadRequest, "Friendly name is required")
		return
	}

	apiID, apiKey, apiKeyHash, err := generateApiCredentials()
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to generate credentials")
		return
	}

	complianceEnabled := false
	complianceOnDemandOnly := true
	if req.ComplianceEnabled != nil {
		complianceEnabled = *req.ComplianceEnabled
		complianceOnDemandOnly = !complianceEnabled
	}
	s, _ := h.settings.GetFirst(r.Context())
	if s != nil && s.DefaultComplianceMode == "enabled" {
		complianceOnDemandOnly = false
	}

	// Enforce host limit if a package is applied.
	if entry := hostctx.EntryFromContext(r.Context()); entry != nil && entry.MaxHosts != nil {
		count, countErr := h.hosts.Count(r.Context())
		if countErr == nil && count >= *entry.MaxHosts {
			Error(w, http.StatusForbidden, "Host limit reached for this host's package")
			return
		}
	}

	machineID := "pending-" + uuid.New().String()
	host := newPendingHost(req.FriendlyName, machineID, apiID, apiKeyHash)
	host.DockerEnabled = req.DockerEnabled != nil && *req.DockerEnabled
	host.ComplianceEnabled = complianceEnabled
	host.ComplianceOnDemandOnly = complianceOnDemandOnly
	host.ExpectedPlatform = req.ExpectedPlatform
	if err := h.hosts.Create(r.Context(), host); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create host")
		return
	}

	if len(req.HostGroupIds) > 0 {
		_ = h.hosts.SetHostGroups(r.Context(), host.ID, req.HostGroupIds)
	}

	groups, _ := h.hosts.GetHostGroups(r.Context(), host.ID)
	hostGroupsResp := make([]map[string]interface{}, len(groups))
	for i, g := range groups {
		hostGroupsResp[i] = map[string]interface{}{"id": g.ID, "name": g.Name, "color": g.Color}
	}

	// Emit host_enrolled event.
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "host_enrolled",
				Severity:      "informational",
				Title:         fmt.Sprintf("Host Enrolled - %s", host.FriendlyName),
				Message:       fmt.Sprintf("New host \"%s\" has been enrolled.", host.FriendlyName),
				ReferenceType: "host",
				ReferenceID:   host.ID,
				Metadata: map[string]interface{}{
					"host_id":   host.ID,
					"host_name": host.FriendlyName,
				},
			})
		}
	}

	JSON(w, http.StatusCreated, map[string]interface{}{
		"message":      "Host created successfully",
		"hostId":       host.ID,
		"friendlyName": host.FriendlyName,
		"apiId":        apiID,
		"apiKey":       apiKey,
		"hostGroups":   hostGroupsResp,
		"instructions": "Use these credentials in your patchmon agent configuration. System information will be automatically detected when the agent connects.",
	})
}

// UpdateGroups handles PUT /hosts/:hostId/groups.
func (h *HostsHandler) UpdateGroups(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		GroupIds []string `json:"groupIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	groupIds := req.GroupIds
	if groupIds == nil {
		groupIds = []string{}
	}

	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	for _, gid := range groupIds {
		_, err = h.hostGroups.GetByID(r.Context(), gid)
		if err != nil {
			Error(w, http.StatusBadRequest, "One or more host groups not found")
			return
		}
	}

	if err := h.hosts.SetHostGroups(r.Context(), hostID, groupIds); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update host groups")
		return
	}

	host, _ = h.hosts.GetByID(r.Context(), hostID)
	groups, _ := h.hosts.GetHostGroups(r.Context(), hostID)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Host groups updated successfully",
		"host":    hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())),
	})
}

// GetByID returns (nil, nil) for "no such row", and the updates are :exec, so
// an unknown id otherwise means a no-op write then a nil dereference.
func (h *HostsHandler) requireHost(w http.ResponseWriter, r *http.Request, hostID string) (*models.Host, bool) {
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return nil, false
	}
	return host, true
}

// Never returns nil; falls back to the pre-write row.
func (h *HostsHandler) reloadHost(r *http.Request, hostID string, fallback *models.Host) *models.Host {
	if updated, err := h.hosts.GetByID(r.Context(), hostID); err == nil && updated != nil {
		return updated
	}
	return fallback
}

// UpdateFriendlyName handles PATCH /hosts/:hostId/friendly-name.
func (h *HostsHandler) UpdateFriendlyName(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		FriendlyName string `json:"friendly_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.FriendlyName == "" {
		Error(w, http.StatusBadRequest, "Friendly name must be between 1 and 100 characters")
		return
	}

	existing, ok := h.requireHost(w, r, hostID)
	if !ok {
		return
	}

	if err := h.hosts.UpdateFriendlyName(r.Context(), hostID, req.FriendlyName); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update friendly name")
		return
	}
	host := h.reloadHost(r, hostID, existing)
	groups, _ := h.hosts.GetHostGroups(r.Context(), hostID)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Friendly name updated successfully",
		"host":    hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())),
	})
}

// UpdateNotes handles PATCH /hosts/:hostId/notes.
func (h *HostsHandler) UpdateNotes(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		Notes *string `json:"notes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	existing, ok := h.requireHost(w, r, hostID)
	if !ok {
		return
	}

	if err := h.hosts.UpdateNotes(r.Context(), hostID, req.Notes); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update notes")
		return
	}
	host := h.reloadHost(r, hostID, existing)
	groups, _ := h.hosts.GetHostGroups(r.Context(), hostID)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Notes updated successfully",
		"host":    hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())),
	})
}

// UpdateConnection handles PATCH /hosts/:hostId/connection.
func (h *HostsHandler) UpdateConnection(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		IP       *string `json:"ip"`
		Hostname *string `json:"hostname"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.IP != nil && *req.IP != "" && net.ParseIP(*req.IP) == nil {
		Error(w, http.StatusBadRequest, "Invalid IP address")
		return
	}

	existing, ok := h.requireHost(w, r, hostID)
	if !ok {
		return
	}

	if err := h.hosts.UpdateConnection(r.Context(), hostID, req.IP, req.Hostname); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update connection")
		return
	}
	host := h.reloadHost(r, hostID, existing)
	groups, _ := h.hosts.GetHostGroups(r.Context(), hostID)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Host connection information updated successfully",
		"host":    hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())),
	})
}

// SetPrimaryInterface handles PATCH /hosts/:hostId/primary-interface.
func (h *HostsHandler) SetPrimaryInterface(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		InterfaceName *string `json:"interface_name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	if err := h.hosts.SetPrimaryInterface(r.Context(), hostID, req.InterfaceName); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to set primary interface")
		return
	}

	// Re-derive hosts.ip from the primary interface when one is set
	if req.InterfaceName != nil && *req.InterfaceName != "" && len(host.NetworkInterfaces) > 0 {
		derivedIP := store.ExtractIPFromInterface(host.NetworkInterfaces, *req.InterfaceName)
		if derivedIP != "" {
			_ = h.hosts.UpdateConnection(r.Context(), hostID, &derivedIP, nil)
		}
	}

	host, _ = h.hosts.GetByID(r.Context(), hostID)
	groups, _ := h.hosts.GetHostGroups(r.Context(), hostID)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Primary interface updated successfully",
		"host":    hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context())),
	})
}

// UpdateHostDownAlerts handles PATCH /hosts/:hostId/host-down-alerts.
func (h *HostsHandler) UpdateHostDownAlerts(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		HostDownAlertsEnabled *bool `json:"host_down_alerts_enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	if err := h.hosts.UpdateHostDownAlerts(r.Context(), hostID, req.HostDownAlertsEnabled); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update host down alerts")
		return
	}
	host, _ := h.hosts.GetByID(r.Context(), hostID)
	statusMsg := "inherit from global settings"
	if host != nil && host.HostDownAlertsEnabled != nil {
		if *host.HostDownAlertsEnabled {
			statusMsg = "enabled"
		} else {
			statusMsg = "disabled"
		}
	}
	hostResp := map[string]interface{}{"id": hostID, "hostDownAlertsEnabled": req.HostDownAlertsEnabled}
	if host != nil {
		hostResp["friendlyName"] = host.FriendlyName
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Host agent down alerts " + statusMsg + " successfully",
		"host":    hostResp,
	})
}

// UpdateAutoUpdate handles PATCH /hosts/:hostId/auto-update.
func (h *HostsHandler) UpdateAutoUpdate(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		AutoUpdate bool `json:"auto_update"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	existing, ok := h.requireHost(w, r, hostID)
	if !ok {
		return
	}

	if err := h.hosts.UpdateAutoUpdate(r.Context(), hostID, req.AutoUpdate); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update auto-update")
		return
	}
	host := h.reloadHost(r, hostID, existing)
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Agent auto-update " + map[bool]string{true: "enabled", false: "disabled"}[req.AutoUpdate] + " successfully",
		"host":    map[string]interface{}{"id": host.ID, "friendlyName": host.FriendlyName, "autoUpdate": req.AutoUpdate},
	})
}

// RegenerateCredentials handles POST /hosts/:hostId/regenerate-credentials.
func (h *HostsHandler) RegenerateCredentials(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	apiID, apiKey, apiKeyHash, err := generateApiCredentials()
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to regenerate credentials")
		return
	}

	if err := h.hosts.UpdateApiCredentials(r.Context(), hostID, apiID, apiKeyHash); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to regenerate credentials")
		return
	}

	hostname := ""
	if host.Hostname != nil {
		hostname = *host.Hostname
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":  "API credentials regenerated successfully",
		"hostname": hostname,
		"apiId":    apiID,
		"apiKey":   apiKey,
		"warning":  "Previous credentials are now invalid. Update your agent configuration.",
	})
}

// DismissIdentityConflict handles POST /hosts/:hostId/identity-conflict/dismiss.
func (h *HostsHandler) DismissIdentityConflict(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	found, err := h.hosts.DismissIdentityConflict(r.Context(), hostID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to dismiss identity conflict")
		return
	}
	if !found {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{"message": "Identity conflict dismissed", "host_id": hostID})
}

// FetchReport handles POST /hosts/:hostId/fetch-report.
func (h *HostsHandler) FetchReport(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	task, err := queue.NewReportNowTask(host.ApiID, hostFromRequest(r))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create fetch report task")
		return
	}
	if _, err := h.queueClient.Enqueue(task); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to enqueue fetch report")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Fetch report requested",
		"success": true,
	})
}

// FetchReportBulk handles POST /hosts/bulk/fetch-report.
func (h *HostsHandler) FetchReportBulk(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	var req struct {
		HostIDs []string `json:"hostIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIDs) == 0 {
		Error(w, http.StatusBadRequest, "hostIds required")
		return
	}
	enqueued := 0
	for _, hostID := range req.HostIDs {
		host, err := h.hosts.GetByID(r.Context(), hostID)
		if err != nil || host == nil {
			continue
		}
		task, err := queue.NewReportNowTask(host.ApiID, hostFromRequest(r))
		if err != nil {
			continue
		}
		if _, err := h.queueClient.Enqueue(task); err != nil {
			continue
		}
		enqueued++
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":  "Fetch report requested",
		"success":  true,
		"enqueued": enqueued,
	})
}

// RefreshIntegrationStatus handles POST /hosts/:hostId/refresh-integration-status.
func (h *HostsHandler) RefreshIntegrationStatus(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	task, err := queue.NewRefreshIntegrationStatusTask(host.ApiID, hostFromRequest(r))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create refresh integration status task")
		return
	}
	info, err := h.queueClient.Enqueue(task)
	if err == asynq.ErrDuplicateTask || err == asynq.ErrTaskIDConflict {
		JSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "Integration status refresh already in progress",
		})
		return
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to refresh integration status")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Integration status refresh queued",
		"jobId":   info.ID,
		"host": map[string]interface{}{
			"id":           host.ID,
			"friendlyName": host.FriendlyName,
			"apiId":        host.ApiID,
		},
	})
}

// RefreshDocker handles POST /hosts/:hostId/refresh-docker.
func (h *HostsHandler) RefreshDocker(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	task, err := queue.NewDockerInventoryRefreshTask(host.ApiID, hostFromRequest(r))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create Docker refresh task")
		return
	}
	info, err := h.queueClient.Enqueue(task)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to refresh Docker inventory")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Docker inventory refresh queued",
		"jobId":   info.ID,
		"host": map[string]interface{}{
			"id":           host.ID,
			"friendlyName": host.FriendlyName,
			"apiId":        host.ApiID,
		},
	})
}

// DockerImageCheck handles POST /hosts/:hostId/docker-image-check.
func (h *HostsHandler) DockerImageCheck(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if h.registry == nil || !h.registry.IsConnected(host.ApiID) || h.registry.Get(host.ApiID).Scope != hostctx.TenantHostKey(r.Context()) {
		Error(w, http.StatusConflict, "Agent is not connected, so the image update check cannot be started")
		return
	}
	if err := h.registry.SendMessage(host.ApiID, websocket.TextMessage, dockerImageCheckCommand); err != nil {
		slog.Warn("docker image check: send failed", "host_id", host.ID, "error", err)
		Error(w, http.StatusServiceUnavailable, "Failed to send the image update check to the agent")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Docker image update check requested",
		"host": map[string]interface{}{
			"id":           host.ID,
			"friendlyName": host.FriendlyName,
			"apiId":        host.ApiID,
		},
	})
}

// RebootHost handles POST /hosts/:hostId/reboot.
// Body: { delay_minutes?: int (default 1), reason?: string }
func (h *HostsHandler) RebootHost(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	hostID := chi.URLParam(r, "hostId")
	var body struct {
		DelayMinutes *int   `json:"delay_minutes"`
		Reason       string `json:"reason"`
	}
	_ = decodeJSON(r, &body) // body is optional
	delay := 1
	if body.DelayMinutes != nil {
		delay = *body.DelayMinutes
	}
	if delay < 0 {
		delay = 0
	}
	if delay > 60 {
		delay = 60
	}
	reason := body.Reason
	if reason == "" {
		reason = "Triggered by PatchMon operator"
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	task, err := queue.NewRebootHostTask(host.ApiID, hostFromRequest(r), delay, reason)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create reboot task")
		return
	}
	info, err := h.queueClient.Enqueue(task)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to queue reboot")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success":      true,
		"message":      "Reboot queued",
		"jobId":        info.ID,
		"delayMinutes": delay,
		"host": map[string]interface{}{
			"id":           host.ID,
			"friendlyName": host.FriendlyName,
			"apiId":        host.ApiID,
		},
	})
}

// BulkRebootHosts handles POST /hosts/bulk/reboot.
// Body: { hostIds: [...], delay_minutes?: int, reason?: string }
func (h *HostsHandler) BulkRebootHosts(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	var body struct {
		HostIds      []string `json:"hostIds"`
		DelayMinutes *int     `json:"delay_minutes"`
		Reason       string   `json:"reason"`
	}
	if err := decodeJSON(r, &body); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(body.HostIds) == 0 {
		Error(w, http.StatusBadRequest, "At least one host ID is required")
		return
	}
	delay := 1
	if body.DelayMinutes != nil {
		delay = *body.DelayMinutes
	}
	if delay < 0 {
		delay = 0
	}
	if delay > 60 {
		delay = 60
	}
	reason := body.Reason
	if reason == "" {
		reason = "Triggered by PatchMon operator (bulk)"
	}

	hostHeader := hostFromRequest(r)
	queued := 0
	failures := []map[string]string{}
	for _, id := range body.HostIds {
		host, err := h.hosts.GetByID(r.Context(), id)
		if err != nil || host == nil {
			failures = append(failures, map[string]string{"hostId": id, "reason": "not_found"})
			continue
		}
		task, err := queue.NewRebootHostTask(host.ApiID, hostHeader, delay, reason)
		if err != nil {
			failures = append(failures, map[string]string{"hostId": id, "reason": "task_create_failed"})
			continue
		}
		if _, err := h.queueClient.Enqueue(task); err != nil {
			failures = append(failures, map[string]string{"hostId": id, "reason": "enqueue_failed"})
			continue
		}
		queued++
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message":      "Reboot queued for " + strconv.Itoa(queued) + " of " + strconv.Itoa(len(body.HostIds)) + " host(s)",
		"queued":       queued,
		"delayMinutes": delay,
		"failures":     failures,
	})
}

// ForceAgentUpdate handles POST /hosts/:hostId/force-agent-update.
func (h *HostsHandler) ForceAgentUpdate(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	host, ok := loadHost(w, r, h.hosts, chi.URLParam(r, "hostId"))
	if !ok {
		return
	}
	active, err := h.hosts.HasActivePatchRun(r.Context(), host.ID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to check for an active patch run")
		return
	}
	if active {
		Error(w, http.StatusConflict, store.PatchRunInProgressMessage)
		return
	}
	task, err := queue.NewUpdateAgentTask(host.ApiID, hostFromRequest(r), true) // bypass_settings=true for force update
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create agent update task")
		return
	}
	info, err := h.queueClient.Enqueue(task)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to queue agent update")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Agent update queued successfully",
		"jobId":   info.ID,
		"host": map[string]interface{}{
			"id":           host.ID,
			"friendlyName": host.FriendlyName,
			"apiId":        host.ApiID,
		},
	})
}

// Delete handles DELETE /hosts/:hostId.
func (h *HostsHandler) Delete(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}

	if err := h.hosts.Delete(r.Context(), hostID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete host")
		return
	}

	// Emit host_deleted event.
	if h.notify != nil {
		if d := h.db.DB(r.Context()); d != nil {
			hostName := host.FriendlyName
			if hostName == "" && host.Hostname != nil {
				hostName = *host.Hostname
			}
			h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
				Type:          "host_deleted",
				Severity:      "warning",
				Title:         fmt.Sprintf("Host Deleted - %s", hostName),
				Message:       fmt.Sprintf("Host \"%s\" has been removed from inventory.", hostName),
				ReferenceType: "host",
				ReferenceID:   host.ID,
				Metadata: map[string]interface{}{
					"host_id":   host.ID,
					"host_name": hostName,
				},
			})
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":     "Host deleted successfully",
		"deletedHost": map[string]interface{}{"id": host.ID, "friendly_name": host.FriendlyName},
	})
}

// BulkDelete handles DELETE /hosts/bulk.
func (h *HostsHandler) BulkDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostIds []string `json:"hostIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIds) == 0 {
		Error(w, http.StatusBadRequest, "At least one host ID is required")
		return
	}

	// The nil check is what enforces this: GetByID returns (nil, nil) for
	// "no such row".
	for _, id := range req.HostIds {
		existing, err := h.hosts.GetByID(r.Context(), id)
		if err != nil || existing == nil {
			Error(w, http.StatusNotFound, "Some hosts not found")
			return
		}
	}

	n, err := h.hosts.DeleteMany(r.Context(), req.HostIds)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete hosts")
		return
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":        fmt.Sprintf("%d host(s) deleted successfully", n),
		"deletedCount":   n,
		"requestedCount": len(req.HostIds),
	})
}

// BulkUpdateGroups handles PUT /hosts/bulk/groups.
func (h *HostsHandler) BulkUpdateGroups(w http.ResponseWriter, r *http.Request) {
	// groupIds replaces each host's groups. addGroupIds / removeGroupIds
	// change only those groups and keep the rest of each host's memberships.
	var req struct {
		HostIds        []string `json:"hostIds"`
		GroupIds       []string `json:"groupIds"`
		AddGroupIds    []string `json:"addGroupIds"`
		RemoveGroupIds []string `json:"removeGroupIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIds) == 0 {
		Error(w, http.StatusBadRequest, "Host IDs must be an array")
		return
	}
	changeOnly := req.AddGroupIds != nil || req.RemoveGroupIds != nil
	if changeOnly && req.GroupIds != nil {
		Error(w, http.StatusBadRequest, "Send either groupIds or addGroupIds/removeGroupIds, not both")
		return
	}
	if !changeOnly && req.GroupIds == nil {
		// Without this a body naming no group field would clear every group.
		Error(w, http.StatusBadRequest, "Send groupIds, addGroupIds or removeGroupIds")
		return
	}
	groupIds := req.GroupIds
	if changeOnly {
		groupIds = req.AddGroupIds
	}
	if groupIds == nil {
		groupIds = []string{}
	}

	for _, gid := range groupIds {
		_, err := h.hostGroups.GetByID(r.Context(), gid)
		if err != nil {
			Error(w, http.StatusBadRequest, "One or more host groups not found")
			return
		}
	}

	var err error
	if changeOnly {
		err = h.hosts.ChangeHostGroupsBulk(r.Context(), req.HostIds, groupIds, req.RemoveGroupIds)
	} else {
		err = h.hosts.SetHostGroupsBulk(r.Context(), req.HostIds, groupIds)
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update host groups")
		return
	}

	hostsList, _ := h.hosts.GetByIDs(r.Context(), req.HostIds)
	groupsByHost, _ := h.hosts.GetHostGroupsForHosts(r.Context(), req.HostIds)
	hosts := make([]map[string]interface{}, len(req.HostIds))
	hostByID := make(map[string]*models.Host)
	for i := range hostsList {
		hostByID[hostsList[i].ID] = &hostsList[i]
	}
	staleCutoff := h.hosts.StaleCutoff(r.Context())
	for i, hid := range req.HostIds {
		if host := hostByID[hid]; host != nil {
			groups := groupsByHost[hid]
			if groups == nil {
				groups = []models.HostGroup{}
			}
			hosts[i] = hostToResponse(host, groups, staleCutoff)
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":      fmt.Sprintf("Successfully updated %d host(s)", len(req.HostIds)),
		"updatedCount": len(req.HostIds),
		"hosts":        hosts,
	})
}

// GetIntegrations handles GET /hosts/:hostId/integrations.
func (h *HostsHandler) GetIntegrations(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	connected := h.registry != nil && h.registry.IsConnected(host.ApiID)

	// Merge pending config with host for effective display values
	dockerEnabled := host.DockerEnabled
	complianceEnabled := host.ComplianceEnabled
	complianceOnDemandOnly := host.ComplianceOnDemandOnly
	openscapEnabled := host.ComplianceOpenscapEnabled
	dockerBenchEnabled := host.ComplianceDockerBenchEnabled

	pending, _ := h.pendingConfig.GetPendingConfig(r.Context(), hostID)
	pendingConfigMap := make(map[string]interface{})
	if pending != nil {
		if pending.DockerEnabled != nil {
			dockerEnabled = *pending.DockerEnabled
			pendingConfigMap["docker_enabled"] = *pending.DockerEnabled
		}
		if pending.ComplianceEnabled != nil {
			complianceEnabled = *pending.ComplianceEnabled
			pendingConfigMap["compliance_enabled"] = *pending.ComplianceEnabled
		}
		if pending.ComplianceOnDemandOnly != nil {
			complianceOnDemandOnly = *pending.ComplianceOnDemandOnly
			pendingConfigMap["compliance_on_demand_only"] = *pending.ComplianceOnDemandOnly
		}
		if pending.ComplianceOpenscapEnabled != nil {
			openscapEnabled = *pending.ComplianceOpenscapEnabled
			pendingConfigMap["compliance_openscap_enabled"] = *pending.ComplianceOpenscapEnabled
		}
		if pending.ComplianceDockerBenchEnabled != nil {
			dockerBenchEnabled = *pending.ComplianceDockerBenchEnabled
			pendingConfigMap["compliance_docker_bench_enabled"] = *pending.ComplianceDockerBenchEnabled
		}
	}

	complianceMode := "disabled"
	if complianceEnabled {
		if complianceOnDemandOnly {
			complianceMode = "on-demand"
		} else {
			complianceMode = "enabled"
		}
	}
	if pending != nil && (pending.ComplianceEnabled != nil || pending.ComplianceOnDemandOnly != nil) {
		pendingConfigMap["compliance_mode"] = complianceMode
	}
	if pending != nil && (pending.DockerEnabled != nil) {
		pendingConfigMap["docker_enabled"] = dockerEnabled
	}

	if complianceEnabled {
		if complianceOnDemandOnly {
			complianceMode = "on-demand"
		} else {
			complianceMode = "enabled"
		}
	}

	resp := map[string]interface{}{
		"success":                         true,
		"compliance_mode":                 complianceMode,
		"compliance_on_demand_only":       complianceOnDemandOnly,
		"compliance_openscap_enabled":     openscapEnabled,
		"compliance_docker_bench_enabled": dockerBenchEnabled,
		"compliance_default_profile_id":   host.ComplianceDefaultProfileID,
		"pending_config_exists":           pending != nil,
		"pending_config":                  pendingConfigMap,
		"data": map[string]interface{}{
			"integrations": map[string]interface{}{
				"docker":     dockerEnabled,
				"compliance": complianceEnabled,
			},
			"connected":                       connected,
			"compliance_mode":                 complianceMode,
			"compliance_openscap_enabled":     openscapEnabled,
			"compliance_docker_bench_enabled": dockerBenchEnabled,
			"compliance_default_profile_id":   host.ComplianceDefaultProfileID,
			"host": map[string]interface{}{
				"id":           host.ID,
				"friendlyName": host.FriendlyName,
				"apiId":        host.ApiID,
			},
		},
	}
	JSON(w, http.StatusOK, resp)
}

// GetIntegrationStatus handles GET /hosts/:hostId/integrations/:integrationName/status.
// For compliance: returns Redis if present, else fallback to host.compliance_scanner_status.
func (h *HostsHandler) GetIntegrationStatus(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	integrationName := chi.URLParam(r, "integrationName")
	if integrationName != "compliance" && integrationName != "docker" {
		Error(w, http.StatusBadRequest, "Invalid integration name")
		return
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if h.integrationStatus != nil {
		status, err := h.integrationStatus.Get(r.Context(), host.ApiID, integrationName)
		if err == nil && status != nil {
			if integrationName == "compliance" {
				status = h.overlayInstallInProgress(r.Context(), host, status)
			}
			JSON(w, http.StatusOK, map[string]interface{}{
				"success": true,
				"status":  status,
				"source":  "live",
			})
			return
		}
	}
	if integrationName == "compliance" && host.ComplianceScannerStatus != nil && len(host.ComplianceScannerStatus) > 0 {
		var status map[string]interface{}
		if err := json.Unmarshal(host.ComplianceScannerStatus, &status); err == nil {
			resp := map[string]interface{}{
				"success": true,
				"status":  h.overlayInstallInProgress(r.Context(), host, status),
				"source":  "cached",
			}
			if host.ComplianceScannerUpdatedAt != nil {
				resp["cached_at"] = host.ComplianceScannerUpdatedAt.Format("2006-01-02T15:04:05Z07:00")
			}
			JSON(w, http.StatusOK, resp)
			return
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"status":  nil,
		"message": "No status available",
	})
}

func (h *HostsHandler) overlayInstallInProgress(ctx context.Context, host *models.Host, status map[string]interface{}) map[string]interface{} {
	if !complianceInstallInProgress(ctx, h.queueInspector, h.integrationStatus, host.ID, host.ApiID) {
		return status
	}
	out := make(map[string]interface{}, len(status)+1)
	for k, v := range status {
		out[k] = v
	}
	if reported, _ := status["status"].(string); reported != "installing" {
		out["status"] = "installing"
		out["reported_status"] = reported
		out["message"] = "Installing compliance scanner..."
	}
	jobID, _ := h.integrationStatus.GetComplianceInstallJob(ctx, host.ID)
	if eventsJobID, _ := status["install_job_id"].(string); eventsJobID != "" && jobID != "" && eventsJobID != jobID {
		out["install_events"] = []interface{}{}
	}
	return out
}

// RequestComplianceStatus handles POST /hosts/:hostId/integrations/compliance/request-status.
func (h *HostsHandler) RequestComplianceStatus(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	task, err := queue.NewRefreshIntegrationStatusTask(host.ApiID, hostFromRequest(r))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create refresh integration status task")
		return
	}
	if _, err := h.queueClient.Enqueue(task); err != nil && err != asynq.ErrDuplicateTask && err != asynq.ErrTaskIDConflict {
		Error(w, http.StatusInternalServerError, "Failed to request compliance status")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Compliance status refresh requested",
	})
}

// SetComplianceMode handles POST /hosts/:hostId/integrations/compliance/mode.
// Stores change as pending; user must apply via ApplyPendingConfig.
func (h *HostsHandler) SetComplianceMode(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	validModes := map[string]bool{"disabled": true, "on-demand": true, "enabled": true}
	if !validModes[req.Mode] {
		Error(w, http.StatusBadRequest, "mode must be one of: disabled, on-demand, enabled")
		return
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	complianceEnabled := req.Mode != "disabled"
	complianceOnDemandOnly := req.Mode == "on-demand"
	if err := h.pendingConfig.SetPendingConfig(r.Context(), hostID, store.PendingConfigFields{
		ComplianceEnabled:      &complianceEnabled,
		ComplianceOnDemandOnly: &complianceOnDemandOnly,
	}); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to store pending compliance mode")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Compliance mode set to %s (pending apply)", req.Mode),
		"data": map[string]interface{}{
			"mode": req.Mode,
			"host": map[string]interface{}{
				"id":           host.ID,
				"friendlyName": host.FriendlyName,
				"apiId":        host.ApiID,
			},
		},
	})
}

// SetComplianceScanners handles POST /hosts/:hostId/integrations/compliance/scanners.
// Stores change as pending; user must apply via ApplyPendingConfig.
func (h *HostsHandler) SetComplianceScanners(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		OpenscapEnabled    *bool `json:"openscap_enabled"`
		DockerBenchEnabled *bool `json:"docker_bench_enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if req.OpenscapEnabled == nil && req.DockerBenchEnabled == nil {
		Error(w, http.StatusBadRequest, "At least one of openscap_enabled or docker_bench_enabled must be provided")
		return
	}
	// GetByID returns (nil, nil) for "no such row", so the nil check is what
	// actually makes this a 404; testing err alone let an unknown id fall
	// through to a no-op update reported as success.
	existing, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || existing == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	fields := store.PendingConfigFields{}
	if req.OpenscapEnabled != nil {
		fields.ComplianceOpenscapEnabled = req.OpenscapEnabled
	}
	if req.DockerBenchEnabled != nil {
		fields.ComplianceDockerBenchEnabled = req.DockerBenchEnabled
	}
	if err := h.pendingConfig.SetPendingConfig(r.Context(), hostID, fields); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to store pending scanner settings")
		return
	}
	resp := map[string]interface{}{}
	if req.OpenscapEnabled != nil {
		resp["openscap_enabled"] = *req.OpenscapEnabled
	}
	if req.DockerBenchEnabled != nil {
		resp["docker_bench_enabled"] = *req.DockerBenchEnabled
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Scanner settings updated (pending apply)",
		"data":    resp,
	})
}

// SetComplianceDefaultProfile handles POST /hosts/:hostId/integrations/compliance/default-profile.
func (h *HostsHandler) SetComplianceDefaultProfile(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		ProfileID *string `json:"profile_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	// GetByID returns (nil, nil) for "no such row", so the nil check is what
	// actually makes this a 404; testing err alone let an unknown id fall
	// through to a no-op update reported as success.
	existing, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || existing == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if err := h.hosts.UpdateComplianceDefaultProfile(r.Context(), hostID, req.ProfileID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to save default profile")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success":    true,
		"message":    "Default compliance profile updated",
		"profile_id": req.ProfileID,
	})
}

// ToggleIntegrationRequest is the request body for POST /hosts/:hostId/integrations/:integrationName/toggle.
type ToggleIntegrationRequest struct {
	Enabled bool `json:"enabled"`
}

// ToggleIntegration handles POST /hosts/:hostId/integrations/:integrationName/toggle.
// Stores change as pending; user must apply via ApplyPendingConfig.
func (h *HostsHandler) ToggleIntegration(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	integrationName := chi.URLParam(r, "integrationName")
	if integrationName != "docker" && integrationName != "compliance" {
		Error(w, http.StatusBadRequest, "Invalid integration name")
		return
	}
	var req ToggleIntegrationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	fields := store.PendingConfigFields{}
	switch integrationName {
	case "docker":
		fields.DockerEnabled = &req.Enabled
	case "compliance":
		fields.ComplianceEnabled = &req.Enabled
		// Preserve on-demand when enabling; when disabling, on-demand is irrelevant
		if req.Enabled {
			fields.ComplianceOnDemandOnly = &host.ComplianceOnDemandOnly
		}
	}
	if err := h.pendingConfig.SetPendingConfig(r.Context(), hostID, fields); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to store pending integration toggle")
		return
	}
	mode := "disabled"
	if integrationName == "compliance" && req.Enabled {
		mode = "enabled"
		if host.ComplianceOnDemandOnly {
			mode = "on-demand"
		}
	}
	resp := map[string]interface{}{
		"success": true,
		"message": fmt.Sprintf("Integration %s %s (pending apply)", integrationName, map[bool]string{true: "enabled", false: "disabled"}[req.Enabled]),
		"data": map[string]interface{}{
			"integration": integrationName,
			"enabled":     req.Enabled,
			"mode":        mode,
			"host": map[string]interface{}{
				"id":           host.ID,
				"friendlyName": host.FriendlyName,
				"apiId":        host.ApiID,
			},
		},
	}
	JSON(w, http.StatusOK, resp)
}

// ApplyPendingConfig handles POST /hosts/:hostId/integrations/apply-pending-config.
// Sends all pending config to the agent via WebSocket, applies to hosts table, and clears pending.
func (h *HostsHandler) ApplyPendingConfig(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		slog.Warn("apply-pending-config: host not found", "host_id", hostID, "error", err)
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if !h.registry.IsConnected(host.ApiID) {
		slog.Info("apply-pending-config: agent not connected", "host_id", hostID, "api_id", host.ApiID)
		Error(w, http.StatusServiceUnavailable, "Agent is not connected. Ensure the agent's server_url in config.yml points to this server.")
		return
	}
	pending, err := h.pendingConfig.GetPendingConfig(r.Context(), hostID)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load pending config")
		return
	}
	if pending == nil {
		Error(w, http.StatusBadRequest, "No pending configuration changes")
		return
	}

	// Merge pending with host to get full config to apply
	dockerEnabled := host.DockerEnabled
	complianceEnabled := host.ComplianceEnabled
	complianceOnDemandOnly := host.ComplianceOnDemandOnly
	openscapEnabled := host.ComplianceOpenscapEnabled
	dockerBenchEnabled := host.ComplianceDockerBenchEnabled
	if pending.DockerEnabled != nil {
		dockerEnabled = *pending.DockerEnabled
	}
	if pending.ComplianceEnabled != nil {
		complianceEnabled = *pending.ComplianceEnabled
	}
	if pending.ComplianceOnDemandOnly != nil {
		complianceOnDemandOnly = *pending.ComplianceOnDemandOnly
	}
	if pending.ComplianceOpenscapEnabled != nil {
		openscapEnabled = *pending.ComplianceOpenscapEnabled
	}
	if pending.ComplianceDockerBenchEnabled != nil {
		dockerBenchEnabled = *pending.ComplianceDockerBenchEnabled
	}

	// Build compliance value for agent: "on-demand", true, or false
	var complianceVal interface{}
	if !complianceEnabled {
		complianceVal = false
	} else if complianceOnDemandOnly {
		complianceVal = "on-demand"
	} else {
		complianceVal = true
	}

	msg := map[string]interface{}{
		"type": "apply_config",
		"config": map[string]interface{}{
			"docker": dockerEnabled,
			"compliance": map[string]interface{}{
				"enabled":              complianceVal,
				"openscap_enabled":     openscapEnabled,
				"docker_bench_enabled": dockerBenchEnabled,
			},
		},
	}
	if err := h.registry.SendJSON(host.ApiID, msg); err != nil {
		slog.Error("apply-pending-config: failed to send to agent", "host_id", hostID, "api_id", host.ApiID, "error", err)
		Error(w, http.StatusServiceUnavailable, "Failed to send config to agent")
		return
	}
	slog.Info("apply-pending-config: sent apply_config to agent", "host_id", hostID, "api_id", host.ApiID)

	// Apply to hosts table
	if err := h.hosts.UpdateDockerEnabled(r.Context(), hostID, dockerEnabled); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update host")
		return
	}
	if err := h.hosts.UpdateComplianceMode(r.Context(), hostID, complianceEnabled, complianceOnDemandOnly); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update compliance mode")
		return
	}
	if err := h.hosts.UpdateComplianceScanners(r.Context(), hostID, openscapEnabled, dockerBenchEnabled); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to update scanner settings")
		return
	}
	if err := h.pendingConfig.ClearPendingConfig(r.Context(), hostID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to clear pending config")
		return
	}

	installQueued := false
	if scannerInstallNeeded(host, complianceEnabled, openscapEnabled) && openscapInstallSupported(host) &&
		!complianceInstallInProgress(r.Context(), h.queueInspector, h.integrationStatus, host.ID, host.ApiID) {
		installQueued = h.queueScannerInstall(r, host)
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success":              true,
		"message":              "Configuration applied successfully",
		"scannerInstallQueued": installQueued,
	})
}

// The agent restarts after apply_config; the install command must reach it once it has reconnected.
const scannerInstallDelay = 30 * time.Second

func openscapNewlyEnabled(before *models.Host, complianceEnabled, openscapEnabled bool) bool {
	return complianceEnabled && openscapEnabled &&
		(!before.ComplianceEnabled || !before.ComplianceOpenscapEnabled)
}

func scannerInstallNeeded(before *models.Host, complianceEnabled, openscapEnabled bool) bool {
	if !complianceEnabled || !openscapEnabled {
		return false
	}
	return openscapNewlyEnabled(before, complianceEnabled, openscapEnabled) || !openscapReported(before.ComplianceScannerStatus)
}

// openscapReported looks at OpenSCAP alone: a host whose Docker Bench is missing reports "partial"
// overall while OpenSCAP works, and must not be reinstalled on every Apply.
func openscapReported(raw []byte) bool {
	var s struct {
		Components  map[string]interface{} `json:"components"`
		ScannerInfo *struct {
			OpenSCAPAvailable bool `json:"openscap_available"`
		} `json:"scanner_info"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return false
	}
	if c, _ := s.Components["openscap"].(string); c == "ready" {
		return true
	}
	return s.ScannerInfo != nil && s.ScannerInfo.OpenSCAPAvailable
}

// openscapInstallSupported skips platforms the agent cannot install OpenSCAP on.
// Agents older than zypper support report "unknown" on SUSE, so this must stay a deny-list.
func openscapInstallSupported(host *models.Host) bool {
	if host.PackageManager == nil {
		return true
	}
	switch *host.PackageManager {
	case "windows", "pkg", "apk", "pacman":
		return false
	}
	return true
}

func (h *HostsHandler) queueScannerInstall(r *http.Request, host *models.Host) bool {
	if h.queueClient == nil {
		return false
	}
	task, err := queue.NewInstallComplianceToolsTask(host.ID, host.ApiID, hostctx.TenantHostKey(r.Context()))
	if err != nil {
		slog.Error("apply-pending-config: failed to build scanner install task", "host_id", host.ID, "error", err)
		return false
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.ClearInstallEvents(r.Context(), host.ApiID, "compliance")
	}
	info, err := h.queueClient.Enqueue(task, asynq.ProcessIn(scannerInstallDelay))
	if err != nil {
		slog.Error("apply-pending-config: failed to queue scanner install", "host_id", host.ID, "error", err)
		return false
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.SetComplianceInstallJob(r.Context(), host.ID, info.ID)
	}
	slog.Info("apply-pending-config: queued scanner install", "host_id", host.ID, "job_id", info.ID)
	return true
}

func hostToResponse(h *models.Host, groups []models.HostGroup, staleCutoff time.Time) map[string]interface{} {
	res := map[string]interface{}{
		"id": h.ID, "friendly_name": h.FriendlyName, "hostname": h.Hostname, "ip": h.IP,
		"os_type": h.OSType, "os_version": h.OSVersion, "architecture": h.Architecture,
		"last_update": h.LastUpdate, "status": h.Status,
		"effective_status": store.EffectiveStatus(h.Status, h.LastUpdate, staleCutoff),
		"api_id":           h.ApiID, "agent_version": h.AgentVersion,
		"auto_update": h.AutoUpdate, "created_at": h.CreatedAt, "notes": h.Notes,
		"system_uptime": h.SystemUptime, "boot_time": h.BootTime, "needs_reboot": h.NeedsReboot,
		"docker_enabled": h.DockerEnabled, "compliance_enabled": h.ComplianceEnabled,
		"package_manager": h.PackageManager, "primary_interface": h.PrimaryInterface,
		"awaiting_post_patch_report_run_id": h.AwaitingPostPatchReportRunID,
		"expected_platform":                 h.ExpectedPlatform,
		"config_version":                    h.ConfigVersion,
		"reported_host_id":                  h.ReportedHostID,
		"host_id_mismatch":                  h.HostIDMismatch(),
		"identity_conflict_at":              h.IdentityConflictAt,
		"credentials_reissued_at":           h.CredentialsReissuedAt,
	}
	hg := make([]map[string]interface{}, len(groups))
	for i, g := range groups {
		hg[i] = map[string]interface{}{"id": g.ID, "name": g.Name, "color": g.Color}
	}
	res["host_group_memberships"] = hg
	return res
}

func generateApiCredentials() (apiID, apiKey, apiKeyHash string, err error) {
	b := make([]byte, 8)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", err
	}
	apiID = "patchmon_" + hex.EncodeToString(b)
	b = make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", "", err
	}
	apiKey = hex.EncodeToString(b)
	hash, err := bcrypt.GenerateFromPassword([]byte(apiKey), 10)
	if err != nil {
		return "", "", "", err
	}
	return apiID, apiKey, string(hash), nil
}
