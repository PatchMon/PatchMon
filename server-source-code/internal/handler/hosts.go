package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/license"
	"github.com/PatchMon/PatchMon/server-source-code/internal/middleware"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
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
	vulnFlips         *VulnScanFlips
	policyGuard       *PolicyGuard
	policies          *store.PoliciesStore
	audit             *store.AuditLogsStore
	applyQueue        PendingApplyEnqueuer
	loopNotes         *CoordinationLoopNotifier
	rebootAvail       *RebootAvailability
	rdb               *redis.Client
	scans             *ScanIntervals
}

// WithScanIntervals makes Apply on one host also send its compliance scan interval.
func (h *HostsHandler) WithScanIntervals(s *ScanIntervals) *HostsHandler {
	h.scans = s
	return h
}

// WithCoordinationLoops records when a group membership change puts hosts in a loop of after rules.
func (h *HostsHandler) WithCoordinationLoops(n *CoordinationLoopNotifier) *HostsHandler {
	h.loopNotes = n
	return h
}

func (h *HostsHandler) noteLoops(r *http.Request, groupIDs []string) {
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	h.loopNotes.Note(r.Context(), actor, groupIDs)
}

// groupsOf lists the groups the hosts are in now, so a membership write can include the ones they leave.
func (h *HostsHandler) groupsOf(r *http.Request, hostIDs []string) []string {
	if h.loopNotes == nil {
		return nil
	}
	byHost, err := h.hosts.GetHostGroupsForHosts(r.Context(), hostIDs)
	if err != nil {
		return nil
	}
	var out []string
	for _, gs := range byHost {
		for _, g := range gs {
			out = append(out, g.ID)
		}
	}
	return out
}

// WithRebootAvailability adds the caller's reboot availability to GET /hosts/{hostId}.
func (h *HostsHandler) WithRebootAvailability(a *RebootAvailability) *HostsHandler {
	h.rebootAvail = a
	return h
}

// WithAudit records bulk applies in the audit log.
func (h *HostsHandler) WithAudit(a *store.AuditLogsStore) *HostsHandler {
	h.audit = a
	return h
}

// WithPolicies makes the per-host integration routes write the host's policy override.
func (h *HostsHandler) WithPolicies(p *store.PoliciesStore) *HostsHandler {
	h.policies = p
	return h
}

// setIntegrationOverride applies edit to the integrations section of the host's policy override in one
// policy write, whose check queues the pending config.
func (h *HostsHandler) setIntegrationOverride(r *http.Request, hostID string, edit func(*policy.IntegrationsDoc)) error {
	_, _, err := h.editOverride(r, hostID, func(s *policy.Settings) {
		if s.Integrations == nil {
			s.Integrations = &policy.IntegrationsDoc{}
		}
		edit(s.Integrations)
	})
	return err
}

// editOverride applies edit to the host's policy override in one policy write and returns the document before and
// after, nil when there is none. An override left empty is removed.
func (h *HostsHandler) editOverride(r *http.Request, hostID string, edit func(*policy.Settings)) (before, after []byte, err error) {
	if h.policies == nil {
		return nil, nil, errors.New("policies store not configured")
	}
	guard := h.policyGuard
	if guard == nil {
		guard = NewPolicyGuard(nil)
	}
	err = h.policies.EditHostOverride(r.Context(), hostID, func(cur []byte) ([]byte, error) {
		before = cur
		s := policy.Settings{Version: policy.SettingsVersion}
		if cur != nil {
			var err error
			if s, err = policy.Parse(cur); err != nil {
				return nil, err
			}
		}
		edit(&s)
		if s.Empty() {
			return nil, nil
		}
		var err error
		after, err = s.Marshal()
		return after, err
	}, guard.For(r, hostsOf(hostID)))
	return before, after, err
}

// lockedBy is the policy.yaml key that forbids the integration on the host, or empty.
func lockedBy(host *models.Host, integration string) string {
	key := map[string]string{"docker": "allow_docker_socket", "compliance": "allow_compliance"}[integration]
	var m map[string]any
	if key == "" || len(host.AgentPermissions) == 0 || json.Unmarshal(host.AgentPermissions, &m) != nil {
		return ""
	}
	if v, ok := m[key].(bool); ok && !v {
		return key
	}
	return ""
}

// withLockNotice adds blocked_by_policy and a message naming the policy.yaml key when turning on an
// integration the host forbids.
func withLockNotice(resp map[string]interface{}, host *models.Host, integration string, on bool) map[string]interface{} {
	if key := lockedBy(host, integration); on && key != "" {
		resp["blocked_by_policy"] = true
		resp["message"] = fmt.Sprintf("Saved, but this host's policy.yaml sets %s: false, so %s stays off until that is changed on the host", key, integration)
	}
	return resp
}

// WithPolicyGuard refuses group changes that leave a host patching or rebooting on its own without the permission.
func (h *HostsHandler) WithPolicyGuard(g *PolicyGuard) *HostsHandler {
	h.policyGuard = g
	return h
}

// WithVulnScanFlips starts a CVE scan on hosts whose scanning a group change turned on.
func (h *HostsHandler) WithVulnScanFlips(f *VulnScanFlips) *HostsHandler {
	h.vulnFlips = f
	return h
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
	JSON(w, http.StatusOK, store.NewHostSummaries(hosts))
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

	place := placeForRows(w, r, h.hosts, `SELECT friendly_name, hostname, notes FROM hosts ORDER BY created_at DESC LIMIT $1 OFFSET $2`, pageSize, offset)
	if place == nil {
		return
	}
	defer place.done()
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

	place.json(map[string]interface{}{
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
	res := hostToResponse(host, groups, h.hosts.StaleCutoff(r.Context()))
	h.rebootAvail.view(r, []string{host.ApiID}).annotate(res, host.ApiID, host.AgentPermissions, host.OSType)
	JSON(w, http.StatusOK, res)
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
		FriendlyName      string   `json:"friendly_name" max:"255"`
		HostGroupIds      []string `json:"hostGroupIds"`
		DockerEnabled     *bool    `json:"docker_enabled"`
		ComplianceEnabled *bool    `json:"compliance_enabled"`
		ExpectedPlatform  *string  `json:"expected_platform" max:"100"`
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

	start := policy.NewHostCompliance{Mode: "off", Chosen: req.ComplianceEnabled != nil}
	if start.Chosen && *req.ComplianceEnabled {
		start.Mode = "scheduled"
	}

	machineID := "pending-" + uuid.New().String()
	host := newPendingHost(req.FriendlyName, machineID, apiID, apiKeyHash)
	host.DockerEnabled = req.DockerEnabled != nil && *req.DockerEnabled
	host.ComplianceEnabled = start.Mode == "scheduled"
	host.ComplianceOnDemandOnly = !host.ComplianceEnabled
	host.ExpectedPlatform = req.ExpectedPlatform
	host.EnrolmentTokenID, _ = apiscope.CredentialOf(r.Context())
	if host.ID == "" {
		host.ID = uuid.New().String()
	}
	var check store.PolicyWriteCheck
	if len(req.HostGroupIds) > 0 {
		check = h.policyGuard.For(r, hostsOf(host.ID))
	}
	if err := h.hosts.CreateWithGroups(r.Context(), host, req.HostGroupIds, check); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		if errors.Is(err, store.ErrEnrolmentDailyLimit) {
			now := time.Now().UTC()
			w.Header().Set("Retry-After", strconv.Itoa(int(now.Truncate(24*time.Hour).Add(24*time.Hour).Sub(now).Seconds())+1))
			writeEnrolmentDailyLimit(w)
			return
		}
		if errors.Is(err, store.ErrEnrolmentTokenUnusable) {
			Error(w, http.StatusUnauthorized, "API key is disabled")
			return
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			Error(w, http.StatusBadRequest, "One or more host groups not found")
			return
		}
		if ref, ok := license.AsRefusal(err); ok {
			license.WriteRefusal(w, ref)
			return
		}
		if errors.Is(err, license.ErrUnavailable) {
			Error(w, http.StatusServiceUnavailable, "The licence check could not be completed. Try again shortly.")
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to create host")
		return
	}

	override, err := policy.SettleNewHost(r.Context(), h.db.DB(r.Context()), host.ID, start)
	if err == nil && override != nil {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		h.recordAudit(r.Context(), newAuditEntry(r, auditEventHostOverrideSet, actor, "", true, map[string]any{"host_id": host.ID,
			"settings_before": settingsJSON(nil), "settings_after": settingsJSON(override)}))
	}
	if err != nil {
		slog.Warn("create host: could not give the host its policy's integrations", "host_id", host.ID, "error", err)
	}
	if len(req.HostGroupIds) > 0 {
		h.noteLoops(r, req.HostGroupIds)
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

// editHost makes all changes of e or none, and then does what follows from a change of the groups.
func (h *HostsHandler) editHost(r *http.Request, hostID string, e store.HostEdit) error {
	if e.GroupIDs == nil {
		return h.hosts.EditHost(r.Context(), hostID, e, nil)
	}
	before := h.vulnFlips.Before(r.Context(), []string{hostID})
	groups := h.groupsOf(r, []string{hostID})
	if err := h.hosts.EditHost(r.Context(), hostID, e, h.policyGuard.ForGroups(r, hostsOf(hostID))); err != nil {
		return err
	}
	h.vulnFlips.After(r, before)
	h.noteLoops(r, append(groups, *e.GroupIDs...))
	return nil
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

	if err := h.editHost(r, hostID, store.HostEdit{GroupIDs: &groupIds}); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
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
		FriendlyName string `json:"friendly_name" max:"255"`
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
		Notes *string `json:"notes" max:"10000"`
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
		Hostname *string `json:"hostname" max:"255"`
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
		InterfaceName *string `json:"interface_name" max:"255"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	place := placeForHost(w, r, h.hosts, hostID)
	if place == nil {
		return
	}
	defer place.done()
	host, err := h.hosts.GetWithInventory(r.Context(), hostID)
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

// UpdateHostDownAlerts handles PATCH /hosts/:hostId/host-down-alerts, which writes the host's policy override.
func (h *HostsHandler) UpdateHostDownAlerts(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	var req struct {
		HostDownAlertsEnabled *bool `json:"host_down_alerts_enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}

	before, after, err := h.editOverride(r, hostID, func(s *policy.Settings) {
		if s.Reporting == nil {
			s.Reporting = &policy.ReportingDoc{}
		}
		s.Reporting.HostDownAlerts = req.HostDownAlertsEnabled
		if *s.Reporting == (policy.ReportingDoc{}) {
			s.Reporting = nil
		}
	})
	if errors.Is(err, store.ErrPolicyHostNotFound) {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		slog.Error("host down alerts: override write failed", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to update host down alerts")
		return
	}
	if before != nil || after != nil {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		event := auditEventHostOverrideSet
		if after == nil {
			event = auditEventHostOverrideCleared
		}
		h.recordAudit(r.Context(), newAuditEntry(r, event, actor, "", true, map[string]any{"host_id": hostID,
			"settings_before": settingsJSON(before), "settings_after": settingsJSON(after)}))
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
	if _, err := h.queueClient.Enqueue(task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
		Error(w, http.StatusInternalServerError, "Failed to enqueue fetch report")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"message": "Fetch report requested",
		"success": true,
	})
}

func eachOnce(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		dup := seen[id]
		seen[id] = true
		return dup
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
	for _, hostID := range eachOnce(req.HostIDs) {
		host, err := h.hosts.GetByID(r.Context(), hostID)
		if err != nil || host == nil {
			continue
		}
		task, err := queue.NewReportNowTask(host.ApiID, hostFromRequest(r))
		if err != nil {
			continue
		}
		if _, err := h.queueClient.Enqueue(task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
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
	if errors.Is(err, asynq.ErrDuplicateTask) {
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
	if !host.DockerEnabled {
		Error(w, http.StatusBadRequest, "The Docker integration is turned off for this host, so its images cannot be checked")
		return
	}
	if h.registry == nil || !h.registry.IsConnected(host.ApiID) || h.registry.Get(host.ApiID).Scope != hostctx.TenantHostKey(r.Context()) {
		Error(w, http.StatusConflict, "Agent is not connected, so the image update check cannot be started")
		return
	}
	if err := h.registry.SendMessageScoped(host.ApiID, hostctx.TenantHostKey(r.Context()), websocket.TextMessage, dockerImageCheckCommand); err != nil {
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

	ruled := h.loopNotes.Touches(r.Context(), nil, []string{hostID})
	if err := h.hosts.Delete(r.Context(), hostID); err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete host")
		return
	}
	if ruled {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		h.loopNotes.Recompute(r.Context(), actor)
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

	ruled := h.loopNotes.Touches(r.Context(), nil, req.HostIds)
	n, err := h.hosts.DeleteMany(r.Context(), req.HostIds)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to delete hosts")
		return
	}
	if ruled {
		actor, _ := r.Context().Value(middleware.UserIDKey).(string)
		h.loopNotes.Recompute(r.Context(), actor)
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":        fmt.Sprintf("%d host(s) deleted successfully", n),
		"deletedCount":   n,
		"requestedCount": len(req.HostIds),
	})
}

// BulkUpdateGroups handles PUT /hosts/bulk/groups.
func (h *HostsHandler) BulkUpdateGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostIds  []string `json:"hostIds"`
		GroupIds []string `json:"groupIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIds) == 0 {
		Error(w, http.StatusBadRequest, "Host IDs must be an array")
		return
	}
	groupIds := req.GroupIds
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

	before := h.vulnFlips.Before(r.Context(), req.HostIds)
	oldGroups := h.groupsOf(r, req.HostIds)
	if err := h.hosts.SetHostGroupsChecked(r.Context(), req.HostIds, groupIds, h.policyGuard.ForGroups(r, hostsOf(req.HostIds...))); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to update host groups")
		return
	}
	h.vulnFlips.After(r, before)
	h.noteLoops(r, append(oldGroups, groupIds...))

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

// BulkAddGroups handles POST /hosts/bulk/groups/add.
func (h *HostsHandler) BulkAddGroups(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostIds  []string `json:"hostIds"`
		GroupIds []string `json:"groupIds"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIds) == 0 {
		Error(w, http.StatusBadRequest, "Select at least one host")
		return
	}
	if len(req.GroupIds) == 0 {
		Error(w, http.StatusBadRequest, "Select at least one host group")
		return
	}
	for _, gid := range req.GroupIds {
		if _, err := h.hostGroups.GetByID(r.Context(), gid); err != nil {
			Error(w, http.StatusBadRequest, "One or more host groups not found")
			return
		}
	}

	before := h.vulnFlips.Before(r.Context(), req.HostIds)
	oldGroups := h.groupsOf(r, req.HostIds)
	if err := h.hosts.AddHostGroupsChecked(r.Context(), req.HostIds, req.GroupIds, h.policyGuard.ForGroups(r, hostsOf(req.HostIds...))); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		Error(w, http.StatusInternalServerError, "Failed to update host groups")
		return
	}
	h.vulnFlips.After(r, before)
	h.noteLoops(r, append(oldGroups, req.GroupIds...))

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":      fmt.Sprintf("Successfully updated %d host(s)", len(req.HostIds)),
		"updatedCount": len(req.HostIds),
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
	connected := h.agentHere(r.Context(), host)

	// Merge pending config with host for effective display values
	dockerEnabled := host.DockerEnabled
	complianceEnabled := host.ComplianceEnabled
	complianceOnDemandOnly := host.ComplianceOnDemandOnly
	openscapEnabled := host.ComplianceOpenscapEnabled
	dockerBenchEnabled := host.ComplianceDockerBenchEnabled

	pending, _ := h.pendingConfig.GetPendingConfig(r.Context(), hostID)
	reapply, _ := h.pendingConfig.ReapplyNeeded(r.Context(), hostID)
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
		"queued_for_next_check_in":        pending != nil && pending.ApplyRequestedAt.Valid,
		"needs_reapply":                   reapply != nil,
		"reapply_needed_since":            reapply,
		"apply_requested_at":              applyRequestedAt(pending),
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

func applyRequestedAt(p *db.HostPendingConfig) *time.Time {
	if p == nil || !p.ApplyRequestedAt.Valid {
		return nil
	}
	t := p.ApplyRequestedAt.Time.UTC()
	return &t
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
	place := placeForHost(w, r, h.hosts, hostID)
	if place == nil {
		return
	}
	defer place.done()
	host, err := h.hosts.GetWithInventory(r.Context(), hostID)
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
	if _, err := h.queueClient.Enqueue(task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) {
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
	mode := map[string]string{"disabled": "off", "on-demand": "on_demand", "enabled": "scheduled"}[req.Mode]
	if err := h.setIntegrationOverride(r, hostID, func(i *policy.IntegrationsDoc) { i.ComplianceMode = &mode }); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		slog.Error("set compliance mode: override write failed", "host_id", hostID, "error", err)
		Error(w, http.StatusInternalServerError, "Failed to store pending compliance mode")
		return
	}
	JSON(w, http.StatusOK, withLockNotice(map[string]interface{}{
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
	}, host, "compliance", req.Mode != "disabled"))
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
	if err := h.setIntegrationOverride(r, hostID, func(i *policy.IntegrationsDoc) {
		if req.OpenscapEnabled != nil {
			i.OpenSCAPEnabled = req.OpenscapEnabled
		}
		if req.DockerBenchEnabled != nil {
			i.DockerBenchEnabled = req.DockerBenchEnabled
		}
	}); err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		slog.Error("set compliance scanners: override write failed", "host_id", hostID, "error", err)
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
	on := (req.OpenscapEnabled != nil && *req.OpenscapEnabled) || (req.DockerBenchEnabled != nil && *req.DockerBenchEnabled)
	JSON(w, http.StatusOK, withLockNotice(map[string]interface{}{
		"success": true,
		"message": "Scanner settings updated (pending apply)",
		"data":    resp,
	}, existing, "compliance", on))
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
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	err = h.setIntegrationOverride(r, hostID, func(i *policy.IntegrationsDoc) {
		switch integrationName {
		case "docker":
			i.DockerEnabled = &req.Enabled
		case "compliance":
			mode := "off"
			switch {
			case req.Enabled && host.ComplianceOnDemandOnly:
				mode = "on_demand"
			case req.Enabled:
				mode = "scheduled"
			}
			i.ComplianceMode = &mode
		}
	})
	if err != nil {
		if writePolicyPermissionError(w, err) {
			return
		}
		slog.Error("toggle integration: override write failed", "host_id", hostID, "error", err)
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
	JSON(w, http.StatusOK, withLockNotice(resp, host, integrationName, req.Enabled))
}

// Outcomes of applying a host's pending config.
const (
	applySent          = "sent"
	applyQueued        = "queued_for_next_check_in"
	applySending       = "sending"
	applyNothing       = "nothing_pending"
	applyFailed        = "failed"
	queuedOffline      = "offline"
	maxBulkApplyHosts  = 1000
	bulkApplyListLimit = 50
)

// Audit events for applying pending config.
const (
	auditEventPendingConfigApplied        = "pending_config_applied"
	auditEventPendingConfigDelivered      = "pending_config_delivered"
	auditEventPendingConfigBulkApplied    = "pending_config_bulk_applied"
	auditEventPendingConfigApplyRequested = "pending_config_apply_requested"
)

func applyConfigMessage(a store.AppliedIntegrations) map[string]interface{} {
	var complianceVal interface{}
	switch {
	case !a.ComplianceEnabled:
		complianceVal = false
	case a.ComplianceOnDemandOnly:
		complianceVal = "on-demand"
	default:
		complianceVal = true
	}
	return map[string]interface{}{
		"type": "apply_config",
		"config": map[string]interface{}{
			"docker": a.DockerEnabled,
			"compliance": map[string]interface{}{
				"enabled":              complianceVal,
				"openscap_enabled":     a.OpenscapEnabled,
				"docker_bench_enabled": a.DockerBenchEnabled,
			},
		},
	}
}

// agentHere reports whether the host's agent is connected to this request's context.
func (h *HostsHandler) agentHere(ctx context.Context, host *models.Host) bool {
	return h.registry != nil && h.registry.IsConnected(host.ApiID) && h.registry.Get(host.ApiID).Scope == hostctx.TenantHostKey(ctx)
}

// deliverPending sends the host's pending config to its connected agent; the host takes it before the send,
// and a failed send queues it again for the next connect. With onlyRequested it delivers only a config whose
// apply was requested while the agent was offline.
func (h *HostsHandler) deliverPending(ctx context.Context, host *models.Host, onlyRequested bool) (string, *store.Delivery, bool, error) {
	unlock := lockDelivery(hostctx.TenantHostKey(ctx), host.ID)
	defer unlock()
	d, err := h.pendingConfig.Deliver(ctx, host.ID, onlyRequested, func(d store.Delivery) error {
		return h.registry.SendJSONScopedWithTimeout(host.ApiID, hostctx.TenantHostKey(ctx), applyConfigMessage(d.Applied), applySendTimeout)
	})
	switch {
	case err != nil:
		h.noteSendTimeout(ctx, host.ID, err)
		h.noteAwaitingCheckIn(ctx)
		return applyFailed, nil, false, err
	case d == nil:
		return applyNothing, nil, false, nil
	}
	installQueued := false
	prev := *host
	prev.ComplianceEnabled, prev.ComplianceOpenscapEnabled = d.Before.ComplianceEnabled, d.Before.OpenscapEnabled
	if scannerInstallNeeded(&prev, d.Applied.ComplianceEnabled, d.Applied.OpenscapEnabled) && openscapInstallSupported(host) &&
		!complianceInstallInProgress(ctx, h.queueInspector, h.integrationStatus, host.ID, host.ApiID) {
		installQueued = h.queueScannerInstall(ctx, host)
	}
	slog.Info("apply-pending-config: sent apply_config to agent", "host_id", host.ID)
	return applySent, d, installQueued, nil
}

// deliveryLocks orders the deliveries of one (context, host) within this process only, so a newer send never
// overtakes an older one there. An entry lives only while someone holds or waits for it.
var deliveryLocks = struct {
	sync.Mutex
	m map[string]*deliveryLock
}{m: map[string]*deliveryLock{}}

type deliveryLock struct {
	mu   sync.Mutex
	refs int
}

func lockDelivery(contextHost, hostID string) func() {
	key := contextHost + "\x00" + hostID
	deliveryLocks.Lock()
	l := deliveryLocks.m[key]
	if l == nil {
		l = &deliveryLock{}
		deliveryLocks.m[key] = l
	}
	l.refs++
	deliveryLocks.Unlock()
	l.mu.Lock()
	return func() {
		l.mu.Unlock()
		deliveryLocks.Lock()
		if l.refs--; l.refs == 0 {
			delete(deliveryLocks.m, key)
		}
		deliveryLocks.Unlock()
	}
}

func deliveryLocksHeld() int {
	deliveryLocks.Lock()
	defer deliveryLocks.Unlock()
	return len(deliveryLocks.m)
}

// applyOpts: slotHeld means the caller holds the context's apply slot, and backoff marks a host whose last
// send timed out for its next check-in instead of sending again.
type applyOpts struct {
	slotHeld bool
	backoff  bool
}

// applyPending sends the host's pending config now when its agent is connected here and not busy, since the agent
// restarts to apply it. Otherwise it marks the config for later and says why the agent is busy.
func (h *HostsHandler) applyPending(ctx context.Context, host *models.Host, o applyOpts) (outcome string, installQueued bool, busy string, err error) {
	backedOff := o.backoff && h.sendBackedOff(ctx, host.ID)
	trySend := func(onlyRequested bool) (tried bool) {
		if backedOff || !h.agentHere(ctx, host) {
			return false
		}
		if !o.slotHeld {
			release, ok := h.acquireSendSlot(ctx, time.Time{})
			if !ok {
				outcome, err = applyFailed, ctx.Err()
				return true
			}
			defer release()
		}
		if busy, err = h.hosts.AgentBusy(ctx, host.ID); err != nil {
			outcome = applyFailed
			return true
		}
		if busy != "" {
			return false
		}
		outcome, _, installQueued, err = h.deliverPending(ctx, host, onlyRequested)
		return true
	}
	if trySend(false) {
		return outcome, installQueued, "", err
	}
	beforeApplyRequested()
	queued, err := h.pendingConfig.RequestApply(ctx, host.ID)
	if queued {
		h.noteAwaitingCheckIn(ctx)
	}
	switch {
	case err != nil:
		return applyFailed, false, "", err
	case !queued && (backedOff || busy != ""):
		outcome, _, err = h.awaitingCheckIn(ctx, host.ID)
		return outcome, false, busy, err
	case !queued:
		return applyNothing, false, "", nil
	}
	if trySend(true) && err == nil && outcome == applySent {
		return outcome, installQueued, "", nil
	}
	return applyQueued, false, busy, nil
}

// awaitingCheckIn reports a host with nothing newly pending as queued when a failed send already left its
// config waiting for the agent's next check-in.
func (h *HostsHandler) awaitingCheckIn(ctx context.Context, hostID string) (string, bool, error) {
	need, err := h.pendingConfig.NeedsDelivery(ctx, hostID)
	switch {
	case err != nil:
		return applyFailed, false, err
	case need:
		return applyQueued, false, nil
	}
	return applyNothing, false, nil
}

// beforeApplyRequested runs just before an offline Apply is recorded; tests use it to connect the agent then.
var beforeApplyRequested = func() {}

func (h *HostsHandler) recordAudit(ctx context.Context, e store.AuditEntry) {
	if h.audit == nil {
		return
	}
	if err := h.audit.Record(context.WithoutCancel(ctx), e); err != nil {
		slog.Warn("pending config: audit write failed", "event", e.Event, "error", err)
	}
}

// DeliverOnReconnect is the agent connect callback that sends a pending config whose apply was requested
// while the agent was offline. It runs in the connection's context and needs the agent to belong to it;
// the row locks make two reconnects deliver it once.
func (h *HostsHandler) DeliverOnReconnect(ctx context.Context, apiID string) {
	h.deliverRequested(ctx, apiID, "connect")
}

// DeliverOnCheckin sends, in the background, a config waiting for the next check-in to an agent that stayed
// connected. A host whose last send timed out, or a context with no free apply slot, waits for a later check-in.
func (h *HostsHandler) DeliverOnCheckin(ctx context.Context, hostID, apiID string) {
	if h.pendingConfig == nil || !agentConnectedHere(ctx, h.registry, apiID) {
		return
	}
	if h.noneAwaitingCheckIn(ctx) {
		return
	}
	need, err := h.pendingConfig.NeedsDelivery(ctx, hostID)
	if err == nil && !need {
		h.sweepAwaitingCheckIn(ctx)
	}
	if err != nil || !need || h.sendBackedOff(ctx, hostID) {
		return
	}
	release, ok := h.tryAcquireSendSlot(ctx)
	if !ok {
		return
	}
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkinDeliveryTimeout)
	go func() {
		defer release()
		defer cancel()
		defer recoverApplyPanic("check-in delivery", "host_id", hostID)
		h.deliverRequested(bg, apiID, "check_in")
	}()
}

func (h *HostsHandler) deliverRequested(ctx context.Context, apiID, trigger string) {
	if h.pendingConfig == nil || h.registry == nil {
		return
	}
	host, err := h.hosts.GetByApiID(ctx, apiID)
	if err != nil || host == nil || !h.agentHere(ctx, host) {
		return
	}
	if need, err := h.pendingConfig.NeedsDelivery(ctx, host.ID); err != nil || !need {
		if err != nil {
			slog.Warn("agent connect: could not check for a requested pending config", "host_id", host.ID, "error", err)
		}
		return
	}
	if busy, err := h.hosts.AgentBusy(ctx, host.ID); err != nil || busy != "" {
		slog.Info("pending config: held while the agent must not restart", "host_id", host.ID, "trigger", trigger, "busy", busy, "error", err)
		return
	}
	outcome, d, _, err := h.deliverPending(ctx, host, true)
	if err != nil {
		slog.Warn("agent connect: could not deliver the requested pending config", "host_id", host.ID, "error", err)
		return
	}
	if outcome != applySent {
		return
	}
	meta := map[string]any{"host_id": host.ID, "context": hostctx.TenantHostKey(ctx), "trigger": trigger}
	if d.RequestedAt != nil {
		meta["apply_requested_at"] = d.RequestedAt.UTC().Format(time.RFC3339)
	}
	h.recordAudit(ctx, store.AuditEntry{Event: auditEventPendingConfigDelivered, Success: true, Metadata: meta})
}

// ApplyPendingConfig handles POST /hosts/:hostId/integrations/apply-pending-config. A connected agent gets
// the pending config now; for an offline one it is sent when the agent next connects. "delivery" says which.
// With ?resend_scan_interval=true the agent gets its compliance scan interval also when it was already told it.
func (h *HostsHandler) ApplyPendingConfig(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	host, err := h.hosts.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		slog.Warn("apply-pending-config: host not found", "host_id", hostID, "error", err)
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	interval, err := h.scans.Apply(r.Context(), host.ID, host.ApiID, r.URL.Query().Get("resend_scan_interval") == "true")
	if err != nil {
		slog.Warn("apply-pending-config: scan interval not sent", "host_id", hostID, "error", err)
	}
	outcome, installQueued, busy, err := h.applyPending(r.Context(), host, applyOpts{})
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	if outcome != applyNothing || interval != applyNothing {
		h.recordAudit(r.Context(), newAuditEntry(r, auditEventPendingConfigApplied, actor, "", outcome != applyFailed && interval != applyFailed,
			map[string]any{"host_id": host.ID, "outcome": outcome, "compliance_scan_interval": interval}))
	}
	if outcome == applyNothing && interval == applyFailed {
		Error(w, http.StatusServiceUnavailable, "The compliance scan interval could not be sent to the agent")
		return
	}
	if outcome == applyNothing && interval != applyNothing {
		message := "The compliance scan interval was sent to the agent"
		switch interval {
		case applyQueued:
			message = "The agent is offline; it gets the compliance scan interval when it next connects"
		case applySending:
			message = "The compliance scan interval is already being sent to the agent"
		}
		JSON(w, http.StatusOK, map[string]interface{}{"success": true, "message": message, "scannerInstallQueued": false, "delivery": interval,
			"queued_reason": "", "compliance_scan_interval": interval})
		return
	}
	switch outcome {
	case applyNothing:
		Error(w, http.StatusBadRequest, "No pending configuration changes")
		return
	case applyFailed:
		slog.Error("apply-pending-config: failed", "host_id", hostID, "error", err)
		Error(w, http.StatusServiceUnavailable, "Failed to send config to agent")
		return
	}
	message, queuedReason := "Configuration applied successfully", ""
	if outcome == applyQueued {
		switch busy {
		case store.AgentBusyPatching:
			message, queuedReason = "A patch run is queued or active on this host; the configuration will be applied when it has finished", busy
		case store.AgentBusyRebooting:
			message, queuedReason = "This host is about to reboot; the configuration will be applied when its agent is back", busy
		default:
			message, queuedReason = "The agent is offline; the configuration will be applied when it next connects", queuedOffline
		}
	}
	if interval == applyFailed {
		if outcome == applySent {
			message = "Configuration applied"
		}
		message += ". The scan interval could not be sent; try Apply again."
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success":                  true,
		"message":                  message,
		"scannerInstallQueued":     installQueued,
		"delivery":                 outcome,
		"queued_reason":            queuedReason,
		"compliance_scan_interval": interval,
	})
}

// BulkApplyResult counts what a bulk apply did, with the first host IDs of each outcome.
type BulkApplyResult struct {
	Sent           int `json:"sent"`
	Queued         int `json:"queued_for_next_check_in"`
	NothingPending int `json:"nothing_pending"`
	Failed         int `json:"failed"`
	// Deferred hosts were handed to a queued task when the request's time ran out; it applies them shortly.
	Deferred int                 `json:"deferred"`
	HostIDs  map[string][]string `json:"host_ids"`
}

// Bulk apply bounds: hosts are applied by bulkApplyWorkers at once, and a request stops starting new sends
// after bulkApplyBudget, handing the rest to queued tasks so it answers well within proxy timeouts.
const bulkApplyWorkers = 8

var bulkApplyBudget = 15 * time.Second

var applySendTimeout = 10 * time.Second

// applyDeferred is the outcome of a host a bulk request handed to a queued task.
const applyDeferred = "deferred"

// bulkApplyOpts: past budget a bulk request hands hosts back to its caller as deferred, while a queued task
// (fromTask) marks them for their agent's next check-in and clears each host's queued mark as it takes it.
type bulkApplyOpts struct {
	budget   time.Duration
	fromTask bool
	workers  int
}

// applyPendingFor applies hosts with a worker pool, backing off hosts whose last send timed out.
func (h *HostsHandler) applyPendingFor(ctx context.Context, hostIDs []string, o bulkApplyOpts) (BulkApplyResult, []string) {
	res := BulkApplyResult{HostIDs: map[string][]string{applySent: {}, applyQueued: {}, applyNothing: {}, applyFailed: {}, applyDeferred: {}}}
	seen := map[string]bool{}
	var unique []string
	for _, id := range hostIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	var deadline time.Time
	if o.budget > 0 {
		deadline = time.Now().Add(o.budget)
	}
	var mu sync.Mutex
	var deferred []string
	record := func(id, outcome string) {
		mu.Lock()
		defer mu.Unlock()
		switch outcome {
		case applySent:
			res.Sent++
		case applyQueued:
			res.Queued++
		case applyNothing:
			res.NothingPending++
		case applyDeferred:
			res.Deferred++
			deferred = append(deferred, id)
		default:
			res.Failed++
		}
		if len(res.HostIDs[outcome]) < bulkApplyListLimit {
			res.HostIDs[outcome] = append(res.HostIDs[outcome], id)
		}
	}
	leftover := func(id string) string {
		if !o.fromTask {
			return applyDeferred
		}
		return h.queueForCheckIn(ctx, id)
	}
	var saturated atomic.Bool
	work := make(chan string)
	var wg sync.WaitGroup
	workers := o.workers
	if workers < 1 {
		workers = bulkApplyWorkers
	}
	one := func(id string) (outcome string) {
		outcome = applyFailed
		defer recoverApplyPanic("bulk apply", "host_id", id)
		if o.fromTask {
			h.releaseApplyMarks(ctx, id)
		}
		until := deadline
		if o.fromTask {
			until = time.Now().Add(taskSlotWait)
			if !deadline.IsZero() && deadline.Before(until) {
				until = deadline
			}
		}
		var release func()
		ok := !saturated.Load()
		if ok {
			release, ok = h.acquireSendSlot(ctx, until)
		}
		if !ok {
			if o.fromTask {
				saturated.Store(true)
			}
			return leftover(id)
		}
		defer release()
		host, err := h.hosts.GetByID(ctx, id)
		switch {
		case err != nil:
			return applyFailed
		case host == nil:
			return applyNothing
		}
		res, _, _, err := h.applyPending(ctx, host, applyOpts{slotHeld: true, backoff: true})
		if err != nil {
			slog.Warn("bulk apply: failed for a host", "host_id", id, "error", err)
		}
		return res
	}
	for range min(workers, max(len(unique), 1)) {
		wg.Go(func() {
			for id := range work {
				record(id, one(id))
			}
		})
	}
	for _, id := range unique {
		work <- id
	}
	close(work)
	wg.Wait()
	for _, list := range res.HostIDs {
		slices.Sort(list)
	}
	return res, deferred
}

// queueForCheckIn records an Apply for the host's next check-in, reporting it queued when a failed send
// already left its config waiting there.
func (h *HostsHandler) queueForCheckIn(ctx context.Context, id string) string {
	queued, err := h.pendingConfig.RequestApply(ctx, id)
	if queued {
		h.noteAwaitingCheckIn(ctx)
	}
	outcome := applyQueued
	if err == nil && !queued {
		outcome, _, err = h.awaitingCheckIn(ctx, id)
	}
	if err != nil {
		slog.Warn("pending apply: could not queue a host for its next check-in", "host_id", id, "error", err)
		return applyFailed
	}
	return outcome
}

// moveDeferred re-counts deferred hosts under the outcome each was given.
func (res *BulkApplyResult) moveDeferred(outcomes map[string]string) {
	res.HostIDs[applyDeferred] = slices.DeleteFunc(res.HostIDs[applyDeferred], func(id string) bool { return outcomes[id] != "" })
	res.Deferred -= len(outcomes)
	for id, outcome := range outcomes {
		switch outcome {
		case applyQueued:
			res.Queued++
		case applyNothing:
			res.NothingPending++
		default:
			outcome = applyFailed
			res.Failed++
		}
		res.HostIDs[outcome] = append(res.HostIDs[outcome], id)
	}
	for outcome, list := range res.HostIDs {
		slices.Sort(list)
		res.HostIDs[outcome] = list[:min(len(list), bulkApplyListLimit)]
	}
}

func outcomesFor(ids []string, outcome func(string) string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		out[id] = outcome(id)
	}
	return out
}

func bulkAuditMeta(meta map[string]any, res BulkApplyResult) map[string]any {
	meta["sent"], meta["queued_for_next_check_in"], meta["nothing_pending"], meta["failed"] = res.Sent, res.Queued, res.NothingPending, res.Failed
	meta["deferred"] = res.Deferred
	ids := make(map[string][]string, len(res.HostIDs))
	for outcome, list := range res.HostIDs {
		out := make([]string, len(list))
		for i, id := range list {
			out[i] = truncateForLog(id, 64)
		}
		ids[outcome] = out
	}
	meta["host_ids"] = ids
	return meta
}

// BulkApplyPending handles POST /hosts/apply-pending with {"host_ids": [...]} (at most 1000).
func (h *HostsHandler) BulkApplyPending(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostIDs []string `json:"host_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	if len(req.HostIDs) == 0 || len(req.HostIDs) > maxBulkApplyHosts {
		Error(w, http.StatusBadRequest, "host_ids must list between 1 and 1000 hosts")
		return
	}
	budget := time.Duration(0)
	if h.applyQueue != nil {
		budget = bulkApplyBudget
	}
	res, deferred := h.applyPendingFor(r.Context(), req.HostIDs, bulkApplyOpts{budget: budget})
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	meta := map[string]any{"scope": "hosts", "requested": len(req.HostIDs)}
	if len(deferred) > 0 {
		claimed, already := h.claimApplyMarks(r.Context(), deferred)
		meta["already_queued"] = len(already)
		if len(already) > 0 {
			res.moveDeferred(outcomesFor(already, func(id string) string { return h.queueForCheckIn(r.Context(), id) }))
		}
		if len(claimed) > 0 {
			entry := newAuditEntry(r, "", actor, "", true, nil)
			jobID := uuid.NewString()
			meta["job_id"] = jobID
			var unqueued []string
			tasks, err := queue.NewPendingApplyTasks(queue.PendingApplyPayload{Host: hostctx.TenantHostKey(r.Context()), ContextID: hostctx.ContextID(r.Context()), JobID: jobID, HostIDs: claimed,
				ActorID: entry.ActorUserID, IPAddress: entry.IPAddress, UserAgent: entry.UserAgent, RequestID: entry.RequestID})
			if err != nil {
				unqueued = claimed
			}
			for _, t := range tasks {
				if _, err := h.applyQueue.EnqueueContext(context.WithoutCancel(r.Context()), t); err != nil {
					var part queue.PendingApplyPayload
					_ = json.Unmarshal(t.Payload(), &part)
					slog.Error("bulk apply: could not queue hosts left over", "hosts", len(part.HostIDs), "error", err)
					unqueued = append(unqueued, part.HostIDs...)
				}
			}
			if len(unqueued) > 0 {
				h.releaseApplyMarks(r.Context(), unqueued...)
				res.moveDeferred(outcomesFor(unqueued, func(string) string { return applyFailed }))
			}
		}
	}
	h.recordAudit(r.Context(), newAuditEntry(r, auditEventPendingConfigBulkApplied, actor, "", res.Failed == 0, bulkAuditMeta(meta, res)))
	JSON(w, http.StatusOK, res)
}

// WithApplyQueue sends a policy's bulk apply to the queue instead of applying it in the request.
func (h *HostsHandler) WithApplyQueue(q PendingApplyEnqueuer) *HostsHandler {
	h.applyQueue = q
	return h
}

// PendingApplyEnqueuer queues tasks; *asynq.Client satisfies it.
type PendingApplyEnqueuer interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
}

// policyApplyHosts lists the hosts whose winning policy is p, or for the default policy the hosts with
// pending config and no other policy applying.
func (h *HostsHandler) policyApplyHosts(ctx context.Context, p *db.Policy) ([]string, error) {
	var cands []string
	var err error
	if p.IsDefault {
		cands, err = h.pendingConfig.HostIDsWithPending(ctx)
	} else {
		cands, err = h.policies.HostIDsForPolicies(ctx, []string{p.ID})
	}
	if err != nil {
		return nil, err
	}
	winners, err := h.policies.WinningPolicies(ctx, cands)
	if err != nil {
		return nil, err
	}
	want := p.ID
	if p.IsDefault {
		want = ""
	}
	var out []string
	for _, id := range cands {
		if w, ok := winners[id]; ok && w == want {
			out = append(out, id)
		}
	}
	return out, nil
}

// PolicyApplyPending handles POST /policies/{policyId}/apply-pending: the pending config of every host whose
// winning policy it is (for the default policy, every host with pending config that no other policy covers).
// It answers 202 with a job reference and applies them in queue tasks of 500 hosts in this context, each
// audited with its counts under the job ID.
func (h *HostsHandler) PolicyApplyPending(w http.ResponseWriter, r *http.Request) {
	if h.policies == nil || h.applyQueue == nil {
		Error(w, http.StatusServiceUnavailable, "Bulk apply is not available")
		return
	}
	p, err := h.policies.GetPolicy(r.Context(), chi.URLParam(r, "policyId"))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load the policy")
		return
	}
	if p == nil {
		Error(w, http.StatusNotFound, "Policy not found")
		return
	}
	ids, err := h.policyApplyHosts(r.Context(), p)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to list the policy's hosts")
		return
	}
	actor, _ := r.Context().Value(middleware.UserIDKey).(string)
	entry := newAuditEntry(r, "", actor, "", true, nil)
	jobID := uuid.NewString()
	claimed, alreadyIDs := h.claimApplyMarks(r.Context(), ids)
	already := len(alreadyIDs)
	for _, id := range alreadyIDs {
		_ = h.queueForCheckIn(r.Context(), id)
	}
	tasks, err := queue.NewPendingApplyTasks(queue.PendingApplyPayload{Host: hostctx.TenantHostKey(r.Context()), ContextID: hostctx.ContextID(r.Context()), JobID: jobID, PolicyID: p.ID, HostIDs: claimed,
		ActorID: entry.ActorUserID, IPAddress: entry.IPAddress, UserAgent: entry.UserAgent, RequestID: entry.RequestID})
	if err != nil {
		h.releaseApplyMarks(r.Context(), claimed...)
		Error(w, http.StatusInternalServerError, "Failed to queue the apply")
		return
	}
	enqueued, queuedHosts := 0, 0
	dropped := []int{}
	for i, t := range tasks {
		var part queue.PendingApplyPayload
		_ = json.Unmarshal(t.Payload(), &part)
		if _, err := h.applyQueue.EnqueueContext(context.WithoutCancel(r.Context()), t); err != nil {
			slog.Error("policy apply-pending: enqueue failed", "policy_id", p.ID, "error", err)
			h.releaseApplyMarks(r.Context(), part.HostIDs...)
			dropped = append(dropped, i+1)
			continue
		}
		enqueued++
		queuedHosts += len(part.HostIDs)
	}
	resp := map[string]any{"job_id": jobID, "policy_id": p.ID, "hosts": len(ids), "tasks": len(tasks), "tasks_enqueued": enqueued, "hosts_enqueued": queuedHosts,
		"hosts_already_queued": already}
	h.recordAudit(r.Context(), newAuditEntry(r, auditEventPendingConfigApplyRequested, actor, "", enqueued == len(tasks),
		map[string]any{"job_id": jobID, "policy_id": p.ID, "hosts": len(ids), "tasks": len(tasks), "tasks_enqueued": enqueued, "dropped_chunks": dropped,
			"hosts_already_queued": already}))
	switch {
	case len(tasks) > 0 && enqueued == 0:
		Error(w, http.StatusServiceUnavailable, "Failed to queue the apply")
	case enqueued < len(tasks):
		JSON(w, http.StatusMultiStatus, resp)
	default:
		JSON(w, http.StatusAccepted, resp)
	}
}

// RunPendingApply applies one queued chunk in the context ctx carries; without a free turn it waits in the
// queue, and after maxApplyTaskWaits waits it leaves every host for its next check-in.
func (h *HostsHandler) RunPendingApply(ctx context.Context, p queue.PendingApplyPayload) error {
	meta := map[string]any{"scope": pendingApplyScope(p), "policy_id": p.PolicyID, "job_id": p.JobID, "chunk": p.Chunk, "chunks": p.Chunks, "hosts": len(p.HostIDs)}
	var res BulkApplyResult
	release, ok := h.taskTurn(ctx)
	if ok {
		defer release()
		res, _ = h.applyPendingFor(ctx, p.HostIDs, bulkApplyOpts{budget: taskApplyBudget, fromTask: true, workers: taskApplyWorkers})
	} else {
		if p.Waits < maxApplyTaskWaits && h.applyQueue != nil {
			next := p
			next.Waits++
			t, err := queue.NewPendingApplyTask(next)
			if err == nil {
				_, err = h.applyQueue.EnqueueContext(context.WithoutCancel(ctx), t, asynq.ProcessIn(taskTurnWait))
			}
			if err == nil {
				return nil
			}
			slog.Warn("pending apply: could not queue a waiting chunk again", "job_id", p.JobID, "error", err)
		}
		h.releaseApplyMarks(ctx, p.HostIDs...)
		res = BulkApplyResult{Deferred: len(p.HostIDs), HostIDs: map[string][]string{applySent: {}, applyQueued: {}, applyNothing: {}, applyFailed: {}, applyDeferred: {}}}
		res.moveDeferred(outcomesFor(p.HostIDs, func(id string) string { return h.queueForCheckIn(ctx, id) }))
		meta["no_free_turn"] = true
	}
	h.recordAudit(ctx, store.AuditEntry{Event: auditEventPendingConfigBulkApplied, ActorUserID: p.ActorID, IPAddress: p.IPAddress, UserAgent: p.UserAgent,
		RequestID: p.RequestID, Success: res.Failed == 0, Metadata: bulkAuditMeta(meta, res)})
	return nil
}

func pendingApplyScope(p queue.PendingApplyPayload) string {
	if p.PolicyID == "" {
		return "hosts"
	}
	return "policy"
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
	if isMacOSHost(host) || store.IsWindowsOSType(host.OSType) {
		return false
	}
	if host.PackageManager == nil {
		return true
	}
	switch *host.PackageManager {
	case "windows", "pkg", "apk", "pacman", macOSPackageManager:
		return false
	}
	return true
}

func (h *HostsHandler) queueScannerInstall(ctx context.Context, host *models.Host) bool {
	if h.queueClient == nil {
		return false
	}
	task, err := queue.NewInstallComplianceToolsTask(host.ID, host.ApiID, hostctx.TenantHostKey(ctx))
	if err != nil {
		slog.Error("apply-pending-config: failed to build scanner install task", "host_id", host.ID, "error", err)
		return false
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.ClearInstallEvents(ctx, host.ApiID, "compliance")
	}
	info, err := h.queueClient.Enqueue(task, asynq.ProcessIn(scannerInstallDelay))
	if err != nil {
		slog.Error("apply-pending-config: failed to queue scanner install", "host_id", host.ID, "error", err)
		return false
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.SetComplianceInstallJob(ctx, host.ID, info.ID)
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
		"report_rejected_at":                h.ReportRejectedAt,
		"report_rejected_reason":            h.ReportRejectedReason,
		"report_rejected_message":           h.ReportRejectedMessage,
		"read_only_at":                      h.ReadOnlyAt,
		"credentials_reissued_at":           h.CredentialsReissuedAt,
		"agent_permissions":                 h.AgentPermissions,
		"agent_permissions_updated_at":      h.AgentPermissionsUpdatedAt,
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
