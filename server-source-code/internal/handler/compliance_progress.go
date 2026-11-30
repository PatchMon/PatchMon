package handler

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"
)

// Mirror the agent's validateDockerImageName / validateDockerContainerName.
// The agent silently drops a docker_image_scan message that fails them, so
// rejecting here is the only way the user hears about a bad name.
var (
	agentDockerImagePattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.\-/:@]{0,511}$`)
	agentDockerContainerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_\-]{0,255}$`)
	// Mirrors the agent's validateRuleID, which drops remediate_rule the same way.
	agentRuleIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_.\-]{1,256}$`)
)

// maxProgressText bounds agent-supplied strings kept in Redis and shown in the UI.
const maxProgressText = 500

func truncateProgressText(s string) string {
	if len(s) > maxProgressText {
		return s[:maxProgressText]
	}
	return s
}

// HandleAgentProgress stores a compliance_scan_progress event from an agent so
// the UI can show live progress instead of waiting for the results upload.
func (h *ComplianceHandler) HandleAgentProgress(ctx context.Context, apiID string, raw []byte) {
	if h.integrationStatus == nil {
		return
	}
	var msg struct {
		Phase       string  `json:"phase"`
		ProfileName string  `json:"profile_name"`
		Message     string  `json:"message"`
		Progress    float64 `json:"progress"`
		Error       string  `json:"error"`
		Timestamp   string  `json:"timestamp"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	if msg.Progress < 0 {
		msg.Progress = 0
	} else if msg.Progress > 100 {
		msg.Progress = 100
	}
	progress := map[string]interface{}{
		"phase":        truncateProgressText(msg.Phase),
		"profile_name": truncateProgressText(msg.ProfileName),
		"message":      truncateProgressText(msg.Message),
		"progress":     msg.Progress,
		"error":        truncateProgressText(msg.Error),
		"timestamp":    truncateProgressText(msg.Timestamp),
	}
	if err := h.integrationStatus.SetComplianceScanProgress(ctx, apiID, progress); err != nil {
		slog.Debug("compliance progress: store failed", "api_id", apiID, "error", err)
	}
}

// GetScanProgress handles GET /compliance/scan-progress/:hostId and returns the
// latest progress event the host's agent reported, or null.
func (h *ComplianceHandler) GetScanProgress(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	host, err := h.hostsStore.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	var progress map[string]interface{}
	if h.integrationStatus != nil {
		progress, err = h.integrationStatus.GetComplianceScanProgress(r.Context(), host.ApiID)
		if err != nil {
			slog.Warn("compliance progress: read failed", "host_id", hostID, "error", err)
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{"progress": progress})
}

// TriggerDockerImageScan handles POST /compliance/docker-image-scan/:hostId.
// It asks the agent to run an oscap-docker CVE scan of one image, one
// container, or every image; results arrive through the normal compliance
// submit path as profile_type "oscap-docker".
func (h *ComplianceHandler) TriggerDockerImageScan(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	var req struct {
		ImageName     string `json:"image_name"`
		ContainerName string `json:"container_name"`
		ScanAllImages bool   `json:"scan_all_images"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		Error(w, http.StatusBadRequest, "Invalid request body")
		return
	}
	targets := 0
	if req.ImageName != "" {
		targets++
	}
	if req.ContainerName != "" {
		targets++
	}
	if req.ScanAllImages {
		targets++
	}
	if targets != 1 {
		Error(w, http.StatusBadRequest, "Specify exactly one of image_name, container_name, or scan_all_images")
		return
	}
	if req.ImageName != "" && !agentDockerImagePattern.MatchString(req.ImageName) {
		Error(w, http.StatusBadRequest, "Invalid image name")
		return
	}
	if req.ContainerName != "" && !agentDockerContainerPattern.MatchString(req.ContainerName) {
		Error(w, http.StatusBadRequest, "Invalid container name")
		return
	}
	host, err := h.hostsStore.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	// The agent refuses the scan without both integrations, but only logs it.
	if !host.DockerEnabled || !host.ComplianceEnabled {
		Error(w, http.StatusConflict, "Docker and compliance integrations must both be enabled on this host")
		return
	}
	if !h.registry.IsConnected(host.ApiID) {
		Error(w, http.StatusServiceUnavailable, "Agent is not connected")
		return
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.ClearComplianceScanProgress(r.Context(), host.ApiID)
	}
	msg := map[string]interface{}{
		"type":            "docker_image_scan",
		"image_name":      req.ImageName,
		"container_name":  req.ContainerName,
		"scan_all_images": req.ScanAllImages,
	}
	if err := h.registry.SendJSON(host.ApiID, msg); err != nil {
		Error(w, http.StatusServiceUnavailable, "Failed to send scan command")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Docker image CVE scan triggered",
	})
}
