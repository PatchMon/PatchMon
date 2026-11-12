package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
)

// IntegrationsHandler handles agent integration endpoints (Docker, etc.)
type IntegrationsHandler struct {
	hosts             *store.HostsStore
	docker            *store.DockerStore
	integrationStatus *store.IntegrationStatusStore
	db                database.DBProvider
	notify            *notifications.Emitter
	reports           *store.ReportStore
	jobHistory        *store.JobHistoryStore
	queueClient       *asynq.Client
	queueInspector    *asynq.Inspector
}

// NewIntegrationsHandler creates a new integrations handler.
// reports is optional; when non-nil the docker endpoint records an Agent
// Activity row for every inbound payload so the per-host timeline shows
// integration cycles alongside report and ping cycles.
func NewIntegrationsHandler(hosts *store.HostsStore, docker *store.DockerStore, integrationStatus *store.IntegrationStatusStore, db database.DBProvider, notify *notifications.Emitter, reports *store.ReportStore, jobHistory *store.JobHistoryStore) *IntegrationsHandler {
	return &IntegrationsHandler{
		jobHistory:        jobHistory,
		hosts:             hosts,
		docker:            docker,
		integrationStatus: integrationStatus,
		db:                db,
		notify:            notify,
		reports:           reports,
	}
}

// Docker payload structs - match agent JSON (snake_case)
type dockerContainerReq struct {
	ContainerID     string            `json:"container_id"`
	Name            string            `json:"name"`
	ImageName       string            `json:"image_name"`
	ImageTag        string            `json:"image_tag"`
	ImageRepository string            `json:"image_repository"`
	ImageSource     string            `json:"image_source"`
	ImageID         string            `json:"image_id"`
	Status          string            `json:"status"`
	State           string            `json:"state"`
	Ports           map[string]string `json:"ports,omitempty"`
	CreatedAt       *time.Time        `json:"created_at,omitempty"`
	StartedAt       *time.Time        `json:"started_at,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	ImageStale      bool              `json:"image_stale,omitempty"`
	ImageDigest     string            `json:"image_digest,omitempty"`
	RestartCount    int               `json:"restart_count,omitempty"`
}

type dockerImageReq struct {
	Repository string     `json:"repository"`
	Tag        string     `json:"tag"`
	ImageID    string     `json:"image_id"`
	Source     string     `json:"source"`
	SizeBytes  int64      `json:"size_bytes"`
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	Digest     string     `json:"digest,omitempty"`
}

type dockerVolumeReq struct {
	VolumeID   string            `json:"volume_id"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Mountpoint string            `json:"mountpoint,omitempty"`
	Renderer   string            `json:"renderer,omitempty"`
	Scope      string            `json:"scope"`
	Labels     map[string]string `json:"labels,omitempty"`
	Options    map[string]string `json:"options,omitempty"`
	CreatedAt  *time.Time        `json:"created_at,omitempty"`
	SizeBytes  *int64            `json:"size_bytes,omitempty"`
	RefCount   int               `json:"ref_count,omitempty"`
}

type dockerNetworkReq struct {
	NetworkID      string            `json:"network_id"`
	Name           string            `json:"name"`
	Driver         string            `json:"driver"`
	Scope          string            `json:"scope"`
	IPv6Enabled    bool              `json:"ipv6_enabled"`
	Internal       bool              `json:"internal"`
	Attachable     bool              `json:"attachable"`
	Ingress        bool              `json:"ingress"`
	ConfigOnly     bool              `json:"config_only"`
	Labels         map[string]string `json:"labels,omitempty"`
	IPAM           interface{}       `json:"ipam,omitempty"`
	CreatedAt      *time.Time        `json:"created_at,omitempty"`
	ContainerCount int               `json:"container_count,omitempty"`
}

type dockerImageUpdateReq struct {
	Repository      string `json:"repository"`
	CurrentTag      string `json:"current_tag"`
	AvailableTag    string `json:"available_tag"`
	CurrentDigest   string `json:"current_digest"`
	AvailableDigest string `json:"available_digest"`
	ImageID         string `json:"image_id"`
}

type dockerPayloadReq struct {
	Containers []dockerContainerReq   `json:"containers"`
	Images     []dockerImageReq       `json:"images"`
	Volumes    []dockerVolumeReq      `json:"volumes"`
	Networks   []dockerNetworkReq     `json:"networks"`
	Updates    []dockerImageUpdateReq `json:"updates"`
	Collected  []string               `json:"collected"`
	Hostname   string                 `json:"hostname"`
	MachineID  string                 `json:"machine_id"`
	// DockerHash is the agent-computed canonical hash for the docker
	// payload. Optional — when present, server validates and persists it
	// so the next ping can hash-gate the docker section.
	DockerHash string `json:"docker_hash,omitempty"`
}

// canonicalDockerHashFromReq derives the canonical hash inputs from the
// agent's wire payload by mapping each top-level slice through the wire-shape
// types accepted by CanonicalDockerHash.
func canonicalDockerHashFromReq(p *dockerPayloadReq) (string, error) {
	in := DockerHashInput{
		Containers: make([]DockerWireContainer, len(p.Containers)),
		Images:     make([]DockerWireImage, len(p.Images)),
		Volumes:    make([]DockerWireVolume, len(p.Volumes)),
		Networks:   make([]DockerWireNetwork, len(p.Networks)),
		Updates:    make([]DockerWireImageUpdate, len(p.Updates)),
	}
	for i, c := range p.Containers {
		in.Containers[i] = DockerWireContainer{
			ContainerID:     c.ContainerID,
			Name:            c.Name,
			ImageRepository: c.ImageRepository,
			ImageTag:        c.ImageTag,
			ImageID:         c.ImageID,
			Status:          c.Status,
			State:           c.State,
			ImageStale:      c.ImageStale,
			StartedAt:       c.StartedAt,
		}
	}
	for i, img := range p.Images {
		in.Images[i] = DockerWireImage{
			Repository: img.Repository,
			Tag:        img.Tag,
			ImageID:    img.ImageID,
			Digest:     img.Digest,
			SizeBytes:  img.SizeBytes,
		}
	}
	for i, v := range p.Volumes {
		in.Volumes[i] = DockerWireVolume{
			VolumeID: v.VolumeID,
			Name:     v.Name,
			Driver:   v.Driver,
			Scope:    v.Scope,
		}
	}
	for i, n := range p.Networks {
		in.Networks[i] = DockerWireNetwork{
			NetworkID: n.NetworkID,
			Name:      n.Name,
			Driver:    n.Driver,
			Scope:     n.Scope,
		}
	}
	for i, u := range p.Updates {
		in.Updates[i] = DockerWireImageUpdate(u)
	}
	return CanonicalDockerHash(in)
}

type dockerResponse struct {
	Message            string `json:"message"`
	ContainersReceived int    `json:"containers_received"`
	ImagesReceived     int    `json:"images_received"`
	VolumesReceived    int    `json:"volumes_received"`
	NetworksReceived   int    `json:"networks_received"`
	UpdatesFound       int    `json:"updates_found"`
}

func convertDockerPayloadToStore(p *dockerPayloadReq) *store.DockerReceivePayload {
	out := &store.DockerReceivePayload{
		Containers: make([]store.DockerReceiveContainer, len(p.Containers)),
		Images:     make([]store.DockerReceiveImage, len(p.Images)),
		Volumes:    make([]store.DockerReceiveVolume, len(p.Volumes)),
		Networks:   make([]store.DockerReceiveNetwork, len(p.Networks)),
		Collected:  p.Collected,
	}
	for i, c := range p.Containers {
		out.Containers[i] = store.DockerReceiveContainer{
			ContainerID:     c.ContainerID,
			Name:            c.Name,
			ImageName:       c.ImageName,
			ImageTag:        c.ImageTag,
			ImageRepository: c.ImageRepository,
			ImageSource:     c.ImageSource,
			ImageID:         c.ImageID,
			Status:          c.Status,
			State:           c.State,
			Ports:           c.Ports,
			CreatedAt:       c.CreatedAt,
			StartedAt:       c.StartedAt,
			Labels:          c.Labels,
			ImageStale:      c.ImageStale,
			RestartCount:    c.RestartCount,
			ImageDigest:     c.ImageDigest,
		}
	}
	for i, img := range p.Images {
		out.Images[i] = store.DockerReceiveImage{
			Repository: img.Repository,
			Tag:        img.Tag,
			ImageID:    img.ImageID,
			Source:     img.Source,
			SizeBytes:  img.SizeBytes,
			CreatedAt:  img.CreatedAt,
			Digest:     img.Digest,
		}
	}
	for i, v := range p.Volumes {
		out.Volumes[i] = store.DockerReceiveVolume{
			VolumeID:   v.VolumeID,
			Name:       v.Name,
			Driver:     v.Driver,
			Mountpoint: v.Mountpoint,
			Renderer:   v.Renderer,
			Scope:      v.Scope,
			Labels:     v.Labels,
			Options:    v.Options,
			CreatedAt:  v.CreatedAt,
			SizeBytes:  v.SizeBytes,
			RefCount:   v.RefCount,
		}
	}
	for i, n := range p.Networks {
		out.Networks[i] = store.DockerReceiveNetwork{
			NetworkID:      n.NetworkID,
			Name:           n.Name,
			Driver:         n.Driver,
			Scope:          n.Scope,
			IPv6Enabled:    n.IPv6Enabled,
			Internal:       n.Internal,
			Attachable:     n.Attachable,
			Ingress:        n.Ingress,
			ConfigOnly:     n.ConfigOnly,
			Labels:         n.Labels,
			IPAM:           n.IPAM,
			CreatedAt:      n.CreatedAt,
			ContainerCount: n.ContainerCount,
		}
	}
	return out
}

// ReceiveDockerData handles POST /api/v1/integrations/docker (agent endpoint, API key auth).
func (h *IntegrationsHandler) ReceiveDockerData(w http.ResponseWriter, r *http.Request) {
	dockerStart := time.Now()
	defer func() {
		if err := recover(); err != nil {
			slog.Error("integrations docker handler panic", "error", err, "stack", string(debug.Stack()))
			JSON(w, http.StatusInternalServerError, map[string]string{"error": "Internal Server Error"})
		}
	}()

	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host, err := h.hosts.GetByApiID(r.Context(), apiID)
	if err != nil || host == nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	ok, err := util.VerifyAPIKey(apiKey, host.ApiKey)
	if err != nil || !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	var payload dockerPayloadReq
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
		return
	}

	slog.Info("received docker data from agent", "host", host.FriendlyName, "host_id", host.ID,
		"containers", len(payload.Containers), "images", len(payload.Images),
		"volumes", len(payload.Volumes), "networks", len(payload.Networks), "updates", len(payload.Updates), "collected", payload.Collected)

	// Verify the agent's canonical docker hash if present. Mismatch means
	// the agent's canonicalisation diverged from ours — surface immediately
	// rather than silently storing a hash the next ping will reject.
	computedHash, hashErr := canonicalDockerHashFromReq(&payload)
	if hashErr != nil {
		slog.Error("failed to compute canonical docker hash", "error", hashErr, "host_id", host.ID)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to validate Docker payload"})
		return
	}
	if payload.DockerHash != "" && computedHash != payload.DockerHash {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "docker hash mismatch"})
		return
	}

	storePayload := convertDockerPayloadToStore(&payload)
	result, err := h.docker.ReceiveDockerData(r.Context(), host.ID, storePayload)
	if err != nil {
		slog.Error("failed to process docker data", "error", err, "host_id", host.ID)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to process Docker data"})
		return
	}

	// Persist the canonical hash so the next ping can hash-gate the docker
	// section. If the call fails we log but do not fail the request — data
	// landed; the worst case is an extra docker upload next cycle.
	if err := h.hosts.UpdateDockerHash(r.Context(), host.ID, computedHash); err != nil {
		slog.Error("failed to persist docker hash", "error", err, "host_id", host.ID)
	}

	// Emit notification events for container status transitions.
	if h.notify != nil && len(result.StatusChanges) > 0 {
		d := h.db.DB(r.Context())
		tenantHost := hostctx.TenantHostKey(r.Context())
		hostName := host.FriendlyName
		if hostName == "" && host.Hostname != nil {
			hostName = *host.Hostname
		}
		for _, sc := range result.StatusChanges {
			eventType := "container_stopped"
			if isContainerRunning(sc.NewStatus) {
				eventType = "container_started"
			}
			containerLabel := sc.Name
			if containerLabel == "" {
				containerLabel = shortContainerID(sc.ContainerID)
			}
			title := fmt.Sprintf("Container %s %s", containerLabel, eventType[len("container_"):])
			msg := fmt.Sprintf("Container \"%s\" (%s) on host \"%s\" changed from %s to %s.",
				containerLabel, sc.ImageName, hostName, sc.OldStatus, sc.NewStatus)

			h.notify.EmitEvent(r.Context(), d, tenantHost, notifications.Event{
				Type:          eventType,
				Severity:      "informational",
				Title:         title,
				Message:       msg,
				ReferenceType: "host",
				ReferenceID:   host.ID,
				Metadata: map[string]interface{}{
					"host_id":        host.ID,
					"host_name":      hostName,
					"container_id":   sc.ContainerID,
					"container_name": sc.Name,
					"image_name":     sc.ImageName,
					"old_status":     sc.OldStatus,
					"new_status":     sc.NewStatus,
				},
			})
		}
	}

	// Record one Agent Activity row for the docker integration cycle. The
	// docker section ALWAYS counts as "Updated" here — the agent only POSTs
	// to this endpoint when the server's last ping flagged docker as stale,
	// so by definition fresh data arrived.
	if h.reports != nil {
		procSec := time.Since(dockerStart).Seconds()
		var payloadKb *float64
		if r.ContentLength > 0 {
			v := float64(r.ContentLength) / 1024.0
			payloadKb = &v
		}
		if err := h.reports.InsertActivityRow(r.Context(), store.AgentActivityInsert{
			HostID:            host.ID,
			ReportType:        "docker",
			SectionsSent:      []string{"docker"},
			SectionsUnchanged: []string{},
			PayloadSizeKb:     payloadKb,
			ServerProcessing:  &procSec,
			Status:            "success",
		}); err != nil {
			slog.Warn("docker: failed to record agent activity row", "host_id", host.ID, "error", err)
		}
	}

	JSON(w, http.StatusOK, dockerResponse{
		Message:            "Docker data collected successfully",
		ContainersReceived: result.ContainersReceived,
		ImagesReceived:     result.ImagesReceived,
		VolumesReceived:    result.VolumesReceived,
		NetworksReceived:   result.NetworksReceived,
	})
}

func shortContainerID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func isContainerRunning(status string) bool {
	return status == "running" || status == "restarting"
}

// Docker access statuses an agent reports as the docker integration status.
const (
	DockerAccessReady           = "ready"
	DockerAccessBlockedByPolicy = "blocked_by_policy"
	DockerAccessUnavailable     = "unavailable"
	DockerAccessNone            = "none"
)

const (
	maxIntegrationStatusMessage  = 1024
	maxIntegrationComponents     = 32
	maxIntegrationComponentBytes = 256
	maxIntegrationScannerInfo    = 16 << 10
)

// integrationStatusReq matches agent IntegrationSetupStatus payload.
type integrationStatusReq struct {
	Integration   string                   `json:"integration"`
	Enabled       bool                     `json:"enabled"`
	Status        string                   `json:"status"`
	Message       string                   `json:"message"`
	Components    map[string]interface{}   `json:"components"`
	ScannerInfo   interface{}              `json:"scanner_info"`
	InstallEvents []map[string]interface{} `json:"install_events"`
	InstallJobID  string                   `json:"install_job_id"`
}

// ReceiveIntegrationStatus handles POST /hosts/integration-status (agent reports integration setup status).
func (h *IntegrationsHandler) ReceiveIntegrationStatus(w http.ResponseWriter, r *http.Request) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host, err := h.hosts.GetByApiID(r.Context(), apiID)
	if err != nil || host == nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	ok, err := util.VerifyAPIKey(apiKey, host.ApiKey)
	if err != nil || !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	var payload integrationStatusReq
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
		return
	}

	if payload.Integration != "compliance" && payload.Integration != "docker" {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown integration"})
		return
	}
	if len(payload.Components) > maxIntegrationComponents {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Too many components"})
		return
	}
	for k, v := range payload.Components {
		if b, err := json.Marshal(v); len(k) > maxIntegrationComponentBytes || err != nil || len(b) > maxIntegrationComponentBytes {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Component entry too large"})
			return
		}
	}
	if payload.ScannerInfo != nil {
		if b, err := json.Marshal(payload.ScannerInfo); err != nil || len(b) > maxIntegrationScannerInfo {
			JSON(w, http.StatusBadRequest, map[string]string{"error": "scanner_info too large"})
			return
		}
	}
	if len(payload.Message) > maxIntegrationStatusMessage {
		payload.Message = strings.ToValidUTF8(payload.Message[:maxIntegrationStatusMessage], "")
	}

	if payload.Integration == "docker" {
		switch payload.Status {
		case DockerAccessReady, DockerAccessBlockedByPolicy, DockerAccessUnavailable:
		case DockerAccessNone:
			if h.integrationStatus != nil {
				if err := h.integrationStatus.Delete(r.Context(), apiID, payload.Integration); err != nil {
					JSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Could not clear the integration status"})
					return
				}
			}
			JSON(w, http.StatusOK, map[string]interface{}{"success": true, "message": "Integration status cleared"})
			return
		default:
			JSON(w, http.StatusBadRequest, map[string]string{"error": "Unknown Docker access status"})
			return
		}
	}

	statusData := map[string]interface{}{
		"integration":  payload.Integration,
		"enabled":      payload.Enabled,
		"status":       payload.Status,
		"message":      payload.Message,
		"components":   payload.Components,
		"scanner_info": payload.ScannerInfo,
		"timestamp":    time.Now().UTC().Format(time.RFC3339),
	}
	if statusData["components"] == nil {
		statusData["components"] = map[string]interface{}{}
	}
	if payload.Integration == "docker" {
		statusData["blocked_by_policy"] = payload.Status == DockerAccessBlockedByPolicy
	}

	// Availability reports omit install_events (nil here); keep the stored ones
	// so they don't wipe a running install's progress.
	if payload.InstallEvents != nil {
		statusData["install_events"] = payload.InstallEvents
		if payload.InstallJobID != "" {
			statusData["install_job_id"] = payload.InstallJobID
		}
	}

	if h.integrationStatus != nil {
		if stored, err := h.integrationStatus.SetKeepingInstallEvents(r.Context(), apiID, payload.Integration, statusData); err == nil {
			statusData = stored
		}
	}
	if _, ok := statusData["install_events"]; !ok {
		statusData["install_events"] = []interface{}{}
	}

	if payload.Integration == "compliance" && payload.InstallEvents != nil {
		h.recordInstallOutcome(r.Context(), host.ID, payload.InstallJobID, payload.InstallEvents)
	}

	if payload.Integration == "compliance" {
		statusJSON, _ := json.Marshal(statusData)
		_ = h.hosts.UpdateComplianceScannerStatus(r.Context(), host.ID, statusJSON, time.Now())
		if payload.Status == "ready" {
			_ = h.hosts.UpdateComplianceEnabled(r.Context(), host.ID, payload.Enabled)
		}
		if payload.Enabled && payload.InstallEvents == nil {
			h.maybeAutoInstallScanner(r.Context(), host, statusJSON)
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Integration status received",
	})
}

// AgentGetIntegrationStatus handles GET /hosts/integrations (agent endpoint, API key auth).
// Returns integration status for the agent to sync on startup.
func (h *IntegrationsHandler) AgentGetIntegrationStatus(w http.ResponseWriter, r *http.Request) {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host, err := h.hosts.GetByApiID(r.Context(), apiID)
	if err != nil || host == nil {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	ok, err := util.VerifyAPIKey(apiKey, host.ApiKey)
	if err != nil || !ok {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "Invalid API credentials"})
		return
	}

	complianceMode := "disabled"
	if host.ComplianceEnabled {
		if host.ComplianceOnDemandOnly {
			complianceMode = "on-demand"
		} else {
			complianceMode = "enabled"
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"success":                         true,
		"integrations":                    map[string]bool{"docker": host.DockerEnabled, "compliance": host.ComplianceEnabled},
		"compliance_mode":                 complianceMode,
		"compliance_openscap_enabled":     host.ComplianceOpenscapEnabled,
		"compliance_docker_bench_enabled": host.ComplianceDockerBenchEnabled,
	})
}

// recordInstallOutcome settles the install's job_history row when the agent
// finishes after the install worker has stopped waiting.
func (h *IntegrationsHandler) recordInstallOutcome(ctx context.Context, hostID, eventsJobID string, events interface{}) {
	if h.jobHistory == nil || h.integrationStatus == nil {
		return
	}
	jobID, err := h.integrationStatus.GetComplianceInstallJob(ctx, hostID)
	if err != nil || jobID == "" {
		return
	}
	raw, err := json.Marshal(map[string]interface{}{"install_job_id": eventsJobID, "install_events": events})
	if err != nil {
		return
	}
	finished, failure := queue.InstallOutcome(string(raw), jobID)
	if !finished {
		return
	}
	if err := h.jobHistory.RecordOutcome(ctx, jobID, failure); err != nil {
		slog.Warn("compliance install: failed to record outcome", "error", err, "host_id", hostID)
	}
}
