package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	"github.com/PatchMon/PatchMon/server-source-code/internal/apiscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/jsonlimit"
	"github.com/PatchMon/PatchMon/server-source-code/internal/models"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/ssgcontent"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

// ComplianceHandler handles compliance endpoints.
type ComplianceHandler struct {
	complianceStore       *store.ComplianceStore
	hostsStore            *store.HostsStore
	registry              *agentregistry.Registry
	queueClient           *asynq.Client
	queueInspector        *asynq.Inspector
	queuedScanWindowStart func(n int) int
	integrationStatus     *store.IntegrationStatusStore
	ssgContentDir         string
	notify                *notifications.Emitter
	reports               *store.ReportStore
	jobHistory            *store.JobHistoryStore
}

func (h *ComplianceHandler) WithJobHistory(j *store.JobHistoryStore) *ComplianceHandler {
	h.jobHistory = j
	return h
}

// NewComplianceHandler creates a new compliance handler.
// reports is optional; when non-nil ReceiveScans records an Agent Activity
// row per inbound compliance payload.
func NewComplianceHandler(complianceStore *store.ComplianceStore, hostsStore *store.HostsStore, registry *agentregistry.Registry, queueClient *asynq.Client, queueInspector *asynq.Inspector, integrationStatus *store.IntegrationStatusStore, ssgContentDir string, notify *notifications.Emitter, reports *store.ReportStore) *ComplianceHandler {
	return &ComplianceHandler{
		complianceStore:   complianceStore,
		hostsStore:        hostsStore,
		registry:          registry,
		queueClient:       queueClient,
		queueInspector:    queueInspector,
		integrationStatus: integrationStatus,
		ssgContentDir:     ssgContentDir,
		notify:            notify,
		reports:           reports,
	}
}

// Scan submission rate limiter: 10/min per agent
type scanRateLimiter struct {
	mu        sync.Mutex
	counts    map[string][]time.Time
	limit     int
	window    time.Duration
	lastClean time.Time
}

func newScanRateLimiter(limit int, window time.Duration) *scanRateLimiter {
	return &scanRateLimiter{
		counts:    make(map[string][]time.Time),
		limit:     limit,
		window:    window,
		lastClean: time.Now(),
	}
}

func (rl *scanRateLimiter) allow(key string) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-rl.window)

	// Periodic full cleanup: remove stale keys every 5 minutes to prevent
	// unbounded map growth from many unique agent IDs.
	if now.Sub(rl.lastClean) > 5*time.Minute {
		for k, ts := range rl.counts {
			valid := ts[:0]
			for _, t := range ts {
				if t.After(cutoff) {
					valid = append(valid, t)
				}
			}
			if len(valid) == 0 {
				delete(rl.counts, k)
			} else {
				rl.counts[k] = valid
			}
		}
		rl.lastClean = now
	}

	// Prune old entries for the current key
	valid := rl.counts[key][:0]
	for _, t := range rl.counts[key] {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	if len(valid) >= rl.limit {
		rl.counts[key] = valid
		return false
	}
	valid = append(valid, now)
	rl.counts[key] = valid
	return true
}

var scanSubmitLimiter = newScanRateLimiter(10, time.Minute)

const noRulesAvailableMessage = "No rules available for this OS. The scan evaluated no rules: the benchmark content for this release may not include the selected profile yet."

func scanOutcome(s complianceScanItem, resultCount int) (status, errMsg string) {
	if resultCount == 0 && (s.TotalRules == nil || *s.TotalRules == 0) && s.ProfileType != "docker-bench" && s.Status != "failed" && s.Status != "cancelled" {
		return "failed", noRulesAvailableMessage
	}
	return s.Status, s.Error
}

func allScansFailed(scans []store.SubmittedScan) bool {
	for _, s := range scans {
		if s.Error == "" {
			return false
		}
	}
	return len(scans) > 0
}

// Agent scan payload (matches agent CompliancePayload / nested scans)
type complianceScanPayload struct {
	Scans        []complianceScanItem `json:"scans"`
	Hostname     string               `json:"hostname"`
	MachineID    string               `json:"machine_id"`
	AgentVersion string               `json:"agent_version"`
	ScanType     string               `json:"scan_type"`
	// ComplianceHash is the agent's canonical hash of the scan payload.
	// Optional — when present, server validates it before persisting.
	ComplianceHash string `json:"compliance_hash,omitempty"`
	// Legacy flat format
	ProfileName   string                 `json:"profile_name"`
	ProfileType   string                 `json:"profile_type"`
	Results       []complianceResultItem `json:"results"`
	StartedAt     *time.Time             `json:"started_at"`
	CompletedAt   *time.Time             `json:"completed_at"`
	Status        string                 `json:"status"`
	Score         *float64               `json:"score"`
	TotalRules    *int                   `json:"total_rules"`
	Passed        *int                   `json:"passed"`
	Failed        *int                   `json:"failed"`
	Warnings      *int                   `json:"warnings"`
	Skipped       *int                   `json:"skipped"`
	NotApplicable *int                   `json:"not_applicable"`
	Error         string                 `json:"error"`
}

// canonicalComplianceHashFromPayload computes the canonical compliance hash
// over the agent's scan payload. Mirrors the agent's ComplianceHash so a
// drift here is detectable at the handler boundary.
func canonicalComplianceHashFromPayload(scans []complianceScanItem) (string, error) {
	in := ComplianceHashInput{
		Scans: make([]ComplianceWireScan, 0, len(scans)),
	}
	for _, s := range scans {
		results := make([]ComplianceWireResult, 0, len(s.Results))
		for _, r := range s.Results {
			ruleRef := r.RuleRef
			if ruleRef == "" {
				ruleRef = r.RuleID
			}
			if ruleRef == "" {
				ruleRef = r.ID
			}
			results = append(results, ComplianceWireResult{
				RuleRef:     ruleRef,
				Status:      r.Status,
				Severity:    r.Severity,
				Section:     r.Section,
				Title:       r.Title,
				Description: r.Description,
				Finding:     r.Finding,
				Actual:      r.Actual,
				Expected:    r.Expected,
				Remediation: r.Remediation,
			})
		}
		score := 0.0
		if s.Score != nil {
			score = *s.Score
		}
		ws := ComplianceWireScan{
			ProfileName: s.ProfileName,
			ProfileType: s.ProfileType,
			Status:      s.Status,
			Score:       score,
			// Field ORDER in ComplianceScanHashRow (the struct that is actually
			// canonically encoded) is what the hash depends on, and it already
			// mirrors the agent: remediation flags sit between the counters and
			// Results. Here we only have to make sure the values are carried
			// across from the decoded payload rather than left at zero.
			RemediationApplied: s.RemediationApplied,
			RemediationCount:   s.RemediationCount,
			Results:            results,
		}
		if s.TotalRules != nil {
			ws.TotalRules = *s.TotalRules
		}
		if s.Passed != nil {
			ws.Passed = *s.Passed
		}
		if s.Failed != nil {
			ws.Failed = *s.Failed
		}
		if s.Warnings != nil {
			ws.Warnings = *s.Warnings
		}
		if s.Skipped != nil {
			ws.Skipped = *s.Skipped
		}
		if s.NotApplicable != nil {
			ws.NotApplicable = *s.NotApplicable
		}
		in.Scans = append(in.Scans, ws)
	}
	return CanonicalComplianceHash(in)
}

type complianceScanItem struct {
	ProfileName   string                 `json:"profile_name"`
	ProfileType   string                 `json:"profile_type"`
	Results       []complianceResultItem `json:"results"`
	StartedAt     *time.Time             `json:"started_at"`
	CompletedAt   *time.Time             `json:"completed_at"`
	Status        string                 `json:"status"`
	Score         *float64               `json:"score"`
	TotalRules    *int                   `json:"total_rules"`
	Passed        *int                   `json:"passed"`
	Failed        *int                   `json:"failed"`
	Warnings      *int                   `json:"warnings"`
	Skipped       *int                   `json:"skipped"`
	NotApplicable *int                   `json:"not_applicable"`
	// RemediationApplied / RemediationCount are part of the agent's canonical
	// compliance hash (agent-source-code/internal/hashing/canonical.go), so
	// they MUST be decoded here: without them the server recomputes the hash
	// with zero values, every remediated scan fails the hash gate with a 400,
	// compliance_hash never advances, and the agent re-runs a full OpenSCAP
	// scan on every single check-in for the rest of that host's life.
	RemediationApplied bool   `json:"remediation_applied"`
	RemediationCount   int    `json:"remediation_count"`
	Error              string `json:"error"`
}

type complianceResultItem struct {
	RuleRef     string `json:"rule_ref"`
	RuleID      string `json:"rule_id"`
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Finding     string `json:"finding"`
	Actual      string `json:"actual"`
	Expected    string `json:"expected"`
	Section     string `json:"section"`
	Description string `json:"description"`
	Severity    string `json:"severity"`
	Remediation string `json:"remediation"`
}

// ReceiveScans handles POST /api/v1/compliance/scans (agent endpoint, API key auth).
func (h *ComplianceHandler) ReceiveScans(w http.ResponseWriter, r *http.Request) {
	scanStart := time.Now()
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return
	}

	host := AuthenticateAgentKey(r.Context(), w, h.hostsStore, apiID, apiKey)
	if host == nil {
		return
	}
	if !scanSubmitLimiter.allow(host.ID) {
		JSON(w, http.StatusTooManyRequests, map[string]string{"error": "Too many scan submissions, please try again later"})
		return
	}

	var payload complianceScanPayload
	done, err := decodeInLane(r, scanLane, complianceShape, &payload)
	defer done()
	if err != nil {
		status, message := agentBodyRefusal(w, err)
		var tooLarge *http.MaxBytesError
		var tooMany *jsonlimit.LimitError
		switch {
		case errors.As(err, &tooLarge):
			message = fmt.Sprintf("Scan results exceed the %s COMPLIANCE_BODY_LIMIT. Raise it in Settings then Environment, and raise the body size limit on any reverse proxy in front of PatchMon.", formatBytesEnv(tooLarge.Limit))
		case errors.As(err, &tooMany):
			message = fmt.Sprintf("Scan results hold more than %d entries in %s, the most one upload can hold. A scan carries one result per rule.", tooMany.Max, tooMany.List)
		}
		if status != http.StatusBadRequest {
			slog.Warn("compliance: scan results refused", "host_id", host.ID, "error", err)
			recordRejectedActivity(h.reports, r, host.ID, "compliance", nil, message, scanStart)
		}
		JSON(w, status, map[string]string{"error": message})
		return
	}

	// Normalize to scans array (nested or legacy flat)
	scansToProcess := payload.Scans
	if len(scansToProcess) == 0 && payload.ProfileName != "" {
		scansToProcess = []complianceScanItem{{
			ProfileName:   payload.ProfileName,
			ProfileType:   payload.ProfileType,
			Results:       payload.Results,
			StartedAt:     payload.StartedAt,
			CompletedAt:   payload.CompletedAt,
			Status:        payload.Status,
			Score:         payload.Score,
			TotalRules:    payload.TotalRules,
			Passed:        payload.Passed,
			Failed:        payload.Failed,
			Warnings:      payload.Warnings,
			Skipped:       payload.Skipped,
			NotApplicable: payload.NotApplicable,
			Error:         payload.Error,
		}}
	}

	if len(scansToProcess) == 0 {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid payload: expected 'scans' array or 'profile_name'"})
		return
	}

	for _, s := range scansToProcess {
		if msg := store.ScanProfileProblem(s.ProfileName, s.ProfileType); msg != "" {
			slog.Warn("compliance scan refused", "host_id", host.ID, "reason", msg)
			JSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
	}

	// Convert to store format
	storeScans := make([]store.SubmittedScan, 0, len(scansToProcess))
	for _, s := range scansToProcess {
		results := make([]store.SubmittedScanResult, 0, len(s.Results))
		for _, res := range s.Results {
			ruleRef := res.RuleRef
			if ruleRef == "" {
				ruleRef = res.RuleID
			}
			if ruleRef == "" {
				ruleRef = res.ID
			}
			results = append(results, store.SubmittedScanResult{
				RuleRef:     ruleRef,
				Title:       res.Title,
				Description: res.Description,
				Severity:    res.Severity,
				Section:     res.Section,
				Remediation: res.Remediation,
				Status:      res.Status,
				Finding:     res.Finding,
				Actual:      res.Actual,
				Expected:    res.Expected,
			})
		}
		status, scanErr := scanOutcome(s, len(results))
		storeScans = append(storeScans, store.SubmittedScan{
			ProfileName:   s.ProfileName,
			ProfileType:   s.ProfileType,
			Results:       results,
			StartedAt:     s.StartedAt,
			CompletedAt:   s.CompletedAt,
			Status:        status,
			Score:         s.Score,
			TotalRules:    s.TotalRules,
			Passed:        s.Passed,
			Failed:        s.Failed,
			Warnings:      s.Warnings,
			Skipped:       s.Skipped,
			NotApplicable: s.NotApplicable,
			Error:         scanErr,
		})
	}

	// Verify the agent's canonical compliance hash if it shipped one. The
	// hash covers ALL scans in the payload, not per-scan. Recompute over
	// the wire-shape payload (not the store-shape) so we hash exactly what
	// the agent hashed.
	computedHash, hashErr := canonicalComplianceHashFromPayload(scansToProcess)
	if hashErr != nil {
		slog.Error("failed to compute canonical compliance hash", "error", hashErr, "host_id", host.ID)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to validate compliance payload"})
		return
	}
	if payload.ComplianceHash != "" && computedHash != payload.ComplianceHash {
		JSON(w, http.StatusBadRequest, map[string]string{"error": "compliance hash mismatch"})
		return
	}

	openscapEnabled := host.ComplianceOpenscapEnabled
	dockerBenchEnabled := host.ComplianceDockerBenchEnabled

	processed, err := h.complianceStore.SubmitScan(r.Context(), host.ID, payload.ScanType, openscapEnabled, dockerBenchEnabled, storeScans)
	if err != nil {
		slog.Error("compliance submit scan failed", "error", err, "host_id", host.ID)
		JSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save scan results"})
		return
	}

	// Persist the canonical hash so the next ping can hash-gate the
	// compliance section. Best-effort: log on failure, do not fail the
	// request — scan landed successfully.
	if err := h.hostsStore.UpdateComplianceHash(r.Context(), host.ID, computedHash); err != nil {
		slog.Error("failed to persist compliance hash", "error", err, "host_id", host.ID)
	}

	// Build response
	scanResponses := make([]map[string]interface{}, 0, len(processed))
	failedTotal := 0
	for _, p := range processed {
		if p.Stats != nil {
			failedTotal += p.Stats["failed"]
		}
		scanResponses = append(scanResponses, map[string]interface{}{
			"scan_id":        p.ScanID,
			"profile_name":   p.ProfileName,
			"score":          p.Score,
			"stats":          p.Stats,
			"results_stored": p.ResultsStored,
		})
	}
	if h.notify != nil {
		if d := hostctx.DBFromContext(r.Context()); d != nil {
			fallbackSev := "informational"
			if failedTotal > 0 {
				fallbackSev = "warning"
			}
			sev := alerts.ResolveSeverity(r.Context(), d, "compliance_scan_completed", fallbackSev)
			emitCompleted := !allScansFailed(storeScans)

			// Resolve host display name
			hostName := host.FriendlyName
			if hostName == "" && host.Hostname != nil {
				hostName = *host.Hostname
			}

			// Build per-profile summaries for NOC readability
			passedTotal := 0
			totalRules := 0
			profileSummaries := make([]map[string]interface{}, 0, len(processed))
			for _, p := range processed {
				ps := map[string]interface{}{
					"profile": p.ProfileName,
				}
				if p.Score != nil {
					ps["score"] = fmt.Sprintf("%.1f%%", *p.Score)
				}
				if p.Stats != nil {
					ps["passed"] = p.Stats["passed"]
					ps["failed"] = p.Stats["failed"]
					ps["warnings"] = p.Stats["warnings"]
					passedTotal += p.Stats["passed"]
					totalRules += p.Stats["passed"] + p.Stats["failed"] + p.Stats["warnings"] + p.Stats["skipped"]
				}
				profileSummaries = append(profileSummaries, ps)
			}

			title := fmt.Sprintf("Compliance Scan - %s", hostName)
			if failedTotal > 0 {
				title = fmt.Sprintf("Compliance Scan - %d Failed Rules - %s", failedTotal, hostName)
			}

			var msgParts []string
			msgParts = append(msgParts, fmt.Sprintf("Compliance scan completed on host %s.", hostName))
			msgParts = append(msgParts, fmt.Sprintf("Profiles scanned: %d", len(processed)))
			if totalRules > 0 {
				msgParts = append(msgParts, fmt.Sprintf("Results: %d passed, %d failed out of %d total rules.", passedTotal, failedTotal, totalRules))
			}
			for _, ps := range profileSummaries {
				line := fmt.Sprintf("  • %s", ps["profile"])
				if score, ok := ps["score"]; ok {
					line += fmt.Sprintf(" - Score: %s", score)
				}
				if passed, ok := ps["passed"]; ok {
					line += fmt.Sprintf(" - Passed: %v, Failed: %v", passed, ps["failed"])
				}
				msgParts = append(msgParts, line)
			}

			if emitCompleted {
				h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
					Type:          "compliance_scan_completed",
					Severity:      sev,
					Title:         title,
					Message:       strings.Join(msgParts, "\n"),
					ReferenceType: "host",
					ReferenceID:   host.ID,
					Metadata: map[string]interface{}{
						"host_id":           host.ID,
						"host_name":         hostName,
						"failed_count":      failedTotal,
						"passed_count":      passedTotal,
						"total_rules":       totalRules,
						"scans_count":       len(processed),
						"profile_summaries": profileSummaries,
					},
				})
			}

			// Also emit compliance_scan_failed for any scans that errored.
			for _, s := range storeScans {
				if s.Error == "" {
					continue
				}
				scanErr := s.Error
				if len(scanErr) > 300 {
					scanErr = scanErr[:300] + "…"
				}
				h.notify.EmitEvent(r.Context(), d, hostctx.TenantHostKey(r.Context()), notifications.Event{
					Type:          "compliance_scan_failed",
					Severity:      alerts.ResolveSeverity(r.Context(), d, "compliance_scan_failed", "error"),
					Title:         fmt.Sprintf("Compliance Scan Failed - %s - %s", s.ProfileName, hostName),
					Message:       fmt.Sprintf("Compliance scan \"%s\" failed on host %s: %s", s.ProfileName, hostName, scanErr),
					ReferenceType: "host",
					ReferenceID:   host.ID,
					Metadata: map[string]interface{}{
						"host_id":      host.ID,
						"host_name":    hostName,
						"profile_name": s.ProfileName,
						"profile_type": s.ProfileType,
						"error":        s.Error,
					},
				})
			}
		}
	}

	// Record one Agent Activity row for the compliance scan submission. Like
	// docker, the compliance section is always "Updated" here — the agent
	// only POSTs scans when the server's last ping flagged compliance as
	// stale (or the agent ran a scheduled scan).
	if h.reports != nil {
		procSec := time.Since(scanStart).Seconds()
		var payloadKb *float64
		if r.ContentLength > 0 {
			v := float64(r.ContentLength) / 1024.0
			payloadKb = &v
		}
		if err := h.reports.InsertActivityRow(r.Context(), store.AgentActivityInsert{
			HostID:            host.ID,
			ReportType:        "compliance",
			SectionsSent:      []string{"compliance"},
			SectionsUnchanged: []string{},
			PayloadSizeKb:     payloadKb,
			ServerProcessing:  &procSec,
			Status:            "success",
		}); err != nil {
			slog.Warn("compliance: failed to record agent activity row", "host_id", host.ID, "error", err)
		}
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"message":        "Scan results saved successfully",
		"scans_received": len(processed),
		"scans":          scanResponses,
	})
}

// ListProfiles returns all compliance profiles.
func (h *ComplianceHandler) ListProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := h.complianceStore.ListProfiles(r.Context())
	if err != nil {
		slog.Error("compliance list profiles failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch profiles")
		return
	}
	JSON(w, http.StatusOK, profiles)
}

// GetDashboard returns the compliance dashboard.
func (h *ComplianceHandler) GetDashboard(w http.ResponseWriter, r *http.Request) {
	dash, err := h.complianceStore.GetDashboard(r.Context(), nil)
	if err != nil {
		slog.Error("compliance dashboard failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch dashboard data")
		return
	}
	JSON(w, http.StatusOK, dash)
}

// GetActiveScans returns currently running scans from DB and Asynq (queued run_scan jobs).
func (h *ComplianceHandler) GetActiveScans(w http.ResponseWriter, r *http.Request) {
	scans, err := h.complianceStore.ListActiveScans(r.Context())
	if err != nil {
		slog.Error("compliance active scans failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch active scans")
		return
	}
	// Add connection status
	type scanWithStatus struct {
		ID          string  `json:"id"`
		HostID      string  `json:"hostId"`
		HostName    string  `json:"hostName"`
		ApiID       *string `json:"apiId"`
		ProfileName *string `json:"profileName"`
		ProfileType *string `json:"profileType"`
		StartedAt   string  `json:"startedAt"`
		Status      string  `json:"status"`
		Connected   bool    `json:"connected"`

		APICredentialID   *string `json:"api_credential_id"`
		APICredentialName *string `json:"api_credential_name"`
	}
	out := make([]scanWithStatus, 0, len(scans))
	hostIDsInDB := make(map[string]bool)
	for _, sc := range scans {
		hostIDsInDB[sc.HostID] = true
		connected := agentConnectedHere(r.Context(), h.registry, sc.ApiID)
		startedAt := ""
		if sc.StartedAt.Valid {
			startedAt = sc.StartedAt.Time.Format("2006-01-02T15:04:05Z07:00")
		}
		hostName := sc.FriendlyName
		if hostName == "" && sc.Hostname != nil {
			hostName = *sc.Hostname
		}
		apiID := sc.ApiID
		profileName := sc.ProfileName
		profileType := sc.ProfileType
		out = append(out, scanWithStatus{
			ID: sc.ID, HostID: sc.HostID, HostName: hostName, ApiID: &apiID,
			ProfileName: &profileName, ProfileType: &profileType,
			StartedAt: startedAt, Status: sc.Status, Connected: connected,
			APICredentialID: sc.ApiCredentialID, APICredentialName: sc.ApiCredentialName,
		})
	}

	queued, err := h.complianceStore.ListQueuedScans(r.Context())
	if err != nil {
		slog.Warn("compliance active scans: could not load queued scans", "error", err)
	}
	waiting := queued[:0]
	for _, q := range queued {
		if !hostIDsInDB[q.HostID] {
			waiting = append(waiting, q)
		}
	}
	for _, q := range h.liveQueuedScans(r.Context(), waiting) {
		hostName := q.FriendlyName
		if hostName == "" && q.Hostname != nil {
			hostName = *q.Hostname
		}
		if hostName == "" {
			hostName = "Unknown"
		}
		apiID := q.ApiID
		profileType := q.ProfileType
		profileName := queue.RunScanProfileName(q.ProfileType)
		out = append(out, scanWithStatus{
			ID: queue.RunScanTaskID(q.HostID), HostID: q.HostID, HostName: hostName, ApiID: &apiID,
			ProfileName: &profileName, ProfileType: &profileType,
			StartedAt: q.QueuedAt.Time.Format("2006-01-02T15:04:05Z07:00"), Status: "queued",
			Connected: agentConnectedHere(r.Context(), h.registry, q.ApiID),
		})
	}

	JSON(w, http.StatusOK, map[string]interface{}{
		"activeScans": out,
		"count":       len(out),
	})
}

var errRunScanElsewhere = errors.New("run_scan task belongs to another deployment")

// ownRunScanTask returns the host's run_scan task only when it was queued from this request's deployment.
func (h *ComplianceHandler) ownRunScanTask(ctx context.Context, hostID string) (*asynq.TaskInfo, queue.RunScanPayload, error) {
	info, p, err := queue.GetRunScanTask(h.queueInspector, hostID)
	if err != nil {
		return nil, p, err
	}
	if p.HostID != hostID || !payloadHostIsHere(ctx, p.Host) {
		return nil, p, errRunScanElsewhere
	}
	return info, p, nil
}

func payloadHostIsHere(ctx context.Context, payloadHost string) bool {
	return payloadHostMatches(hostctx.TenantHostKey(ctx), hostctx.PayloadHost(ctx, payloadHost), hostctx.MultiContextEnabled())
}

func payloadHostMatches(here, payloadHost string, multiContext bool) bool {
	here = strings.TrimSpace(here)
	if here == "" && !multiContext {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(payloadHost), here)
}

func runScanTaskAbsent(err error) bool {
	return errors.Is(err, asynq.ErrTaskNotFound) || errors.Is(err, errRunScanElsewhere) || errors.Is(err, queue.ErrNotRunScanTask)
}

const queuedScanChecksPerPoll = 100

// The start is random so that records past the per-poll cap are still reached on later polls.
func (h *ComplianceHandler) liveQueuedScans(ctx context.Context, queued []db.ListComplianceQueuedScansRow) []db.ListComplianceQueuedScansRow {
	if h.queueInspector == nil {
		return nil
	}
	n := len(queued)
	checks := min(n, queuedScanChecksPerPoll)
	start := 0
	if n > checks {
		start = h.queuedScanStart(n)
	}
	ended := make(map[int]bool)
	for i := 0; i < checks && ctx.Err() == nil; i++ {
		idx := (start + i) % n
		live, err := h.queuedScanLive(ctx, queued[idx].HostID, queued[idx].QueuedAt)
		if err != nil {
			slog.Warn("compliance active scans: could not check queued scans", "error", err, "host_id", queued[idx].HostID)
			break
		}
		if !live {
			ended[idx] = true
		}
	}
	if len(ended) == 0 {
		return queued
	}
	out := make([]db.ListComplianceQueuedScansRow, 0, n-len(ended))
	for i, q := range queued {
		if !ended[i] {
			out = append(out, q)
		}
	}
	return out
}

func (h *ComplianceHandler) queuedScanStart(n int) int {
	if h.queuedScanWindowStart != nil {
		return h.queuedScanWindowStart(n) % n
	}
	return rand.IntN(n)
}

// queuedScanLive checks a recorded queued scan against its task and forgets the record once the task is gone.
func (h *ComplianceHandler) queuedScanLive(ctx context.Context, hostID string, queuedAt pgtype.Timestamp) (bool, error) {
	info, _, err := h.ownRunScanTask(ctx, hostID)
	switch {
	case err == nil && queue.RunScanLive(info):
		return true, nil
	case err == nil, runScanTaskAbsent(err):
		if cerr := h.complianceStore.ClearQueuedScanIfUnchanged(ctx, hostID, queuedAt); cerr != nil {
			slog.Warn("compliance active scans: could not clear finished queued scan", "error", cerr, "host_id", hostID)
		}
		return false, nil
	default:
		return false, err
	}
}

// recordQueuedScan notes a scan this request queued, or adopts a live one already in the queue for the host.
func (h *ComplianceHandler) recordQueuedScan(ctx context.Context, hostID, profileType string, alreadyQueued bool) {
	var err error
	if !alreadyQueued {
		err = h.complianceStore.RecordQueuedScan(ctx, hostID, profileType)
	} else if info, p, terr := h.ownRunScanTask(ctx, hostID); terr == nil && queue.RunScanLive(info) {
		err = h.complianceStore.RecordQueuedScanIfAbsent(ctx, hostID, p.ProfileType, queue.RunScanQueuedAt(info, p))
	}
	if err != nil {
		slog.Warn("compliance: could not record queued scan", "error", err, "host_id", hostID)
	}
}

// GetScanHistory returns paginated scan history.
func (h *ComplianceHandler) GetScanHistory(w http.ResponseWriter, r *http.Request) {
	limit := parseIntParam(r, "limit", 25, 1, 100)
	offset := parseIntParam(r, "offset", 0, 0, 100000)
	status := strParam(r, "status")
	profileType := strParam(r, "profile_type")
	hostID := strParam(r, "host_id")
	search := strParam(r, "search")

	scans, total, err := h.complianceStore.ListScansHistory(r.Context(), int32(limit), int32(offset), status, hostID, profileType, search)
	if err != nil {
		slog.Error("compliance scan history failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch scan history")
		return
	}
	rows := make([]map[string]interface{}, 0, len(scans))
	for _, s := range scans {
		durationMs := (*int64)(nil)
		if s.CompletedAt.Valid && s.StartedAt.Valid {
			d := s.CompletedAt.Time.Sub(s.StartedAt.Time).Milliseconds()
			durationMs = &d
		}
		rows = append(rows, map[string]interface{}{
			"id": s.ID, "host_id": s.HostID, "host_name": s.FriendlyName,
			"profile_name": s.ProfileName, "profile_type": s.ProfileType,
			"status": s.Status, "started_at": pgTime(s.StartedAt), "completed_at": pgTime(s.CompletedAt),
			"duration_ms": durationMs, "total_rules": s.TotalRules,
			"passed": s.Passed, "failed": s.Failed, "warnings": s.Warnings,
			"skipped": s.Skipped, "not_applicable": s.NotApplicable,
			"score": s.Score, "error_message": s.ErrorMessage,
			"api_credential_id": s.ApiCredentialID, "api_credential_name": s.ApiCredentialName,
		})
	}
	totalPages := int(total) / limit
	if int(total)%limit > 0 {
		totalPages++
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"scans": rows,
		"pagination": map[string]interface{}{
			"total": total, "limit": limit, "offset": offset, "total_pages": totalPages,
		},
	})
}

// GetStalledScans returns scans running over 3 hours.
func (h *ComplianceHandler) GetStalledScans(w http.ResponseWriter, r *http.Request) {
	threshold := time.Now().Add(-store.StaleScanAfter)
	scans, err := h.complianceStore.ListStalledScans(r.Context(), threshold)
	if err != nil {
		slog.Error("compliance stalled scans failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch stalled scans")
		return
	}
	out := make([]map[string]interface{}, 0, len(scans))
	for _, s := range scans {
		runtimeMs := time.Since(s.StartedAt.Time).Milliseconds()
		out = append(out, map[string]interface{}{
			"id": s.ID, "hostId": s.HostID, "hostName": s.FriendlyName, "apiId": s.ApiID,
			"profileName": s.ProfileName, "profileType": s.ProfileType,
			"startedAt": s.StartedAt.Time, "status": s.Status,
			"runtimeMinutes": runtimeMs / 60000,
			"runtimeHours":   float64(runtimeMs) / 3600000,
		})
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"stalledScans": out,
		"count":        len(out),
	})
}

// GetHostScans returns paginated scans for a host.
func (h *ComplianceHandler) GetHostScans(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID format")
		return
	}
	limit := parseIntParam(r, "limit", 20, 1, 100)
	offset := parseIntParam(r, "offset", 0, 0, 10000)

	scans, total, err := h.complianceStore.ListScansByHost(r.Context(), hostID, int32(limit), int32(offset))
	if err != nil {
		slog.Error("compliance host scans failed", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to fetch scans")
		return
	}
	rows := make([]interface{}, 0, len(scans))
	for _, s := range scans {
		rows = append(rows, map[string]interface{}{
			"id": s.ID, "host_id": s.HostID, "profile_id": s.ProfileID,
			"started_at": pgTime(s.StartedAt), "completed_at": pgTime(s.CompletedAt), "status": s.Status,
			"total_rules": s.TotalRules, "passed": s.Passed, "failed": s.Failed,
			"warnings": s.Warnings, "skipped": s.Skipped, "not_applicable": s.NotApplicable,
			"score": s.Score, "error_message": s.ErrorMessage,
			"api_credential_id": s.ApiCredentialID, "api_credential_name": s.ApiCredentialName,
			"compliance_profiles": map[string]interface{}{"name": s.ProfileName, "type": s.ProfileType},
		})
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"scans":      rows,
		"pagination": map[string]interface{}{"total": total, "limit": limit, "offset": offset},
	})
}

// GetLatestScan returns the latest scan for a host.
func (h *ComplianceHandler) GetLatestScan(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID format")
		return
	}
	profileType := strParam(r, "profile_type")

	scan, err := h.complianceStore.GetLatestScan(r.Context(), hostID, profileType)
	if err != nil {
		slog.Error("compliance latest scan failed", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to fetch latest scan")
		return
	}
	if scan == nil {
		Error(w, http.StatusNotFound, "No scans found for this host")
		return
	}
	// Return full scan with results
	place := h.placeForResults(w, r, scan.ID, nil, nil, 1000, 0)
	if place == nil {
		return
	}
	defer place.done()
	results, _, _, err := h.complianceStore.ListResultsByScan(r.Context(), scan.ID, nil, nil, 1000, 0)
	if err != nil {
		slog.Error("compliance latest scan results failed", "error", err, "host_id", hostID)
	}
	resultsOut := make([]map[string]interface{}, 0, len(results))
	for _, res := range results {
		resultsOut = append(resultsOut, map[string]interface{}{
			"id": res.ID, "scan_id": res.ScanID, "rule_id": res.RuleID,
			"status": res.Status, "finding": res.Finding, "actual": res.Actual,
			"expected": res.Expected, "remediation": res.Remediation,
			"compliance_rules": map[string]interface{}{
				"id": res.RuleID, "rule_ref": res.RuleRef, "title": res.Title,
				"description": res.Description, "severity": res.Severity,
				"section": res.Section, "remediation": res.RuleRemediation,
			},
		})
	}
	place.json(map[string]interface{}{
		"id": scan.ID, "host_id": scan.HostID, "profile_id": scan.ProfileID,
		"started_at": pgTime(scan.StartedAt), "completed_at": pgTime(scan.CompletedAt), "status": scan.Status,
		"total_rules": scan.TotalRules, "passed": scan.Passed, "failed": scan.Failed,
		"warnings": scan.Warnings, "skipped": scan.Skipped, "not_applicable": scan.NotApplicable,
		"score": scan.Score, "error_message": scan.ErrorMessage,
		"api_credential_id": scan.ApiCredentialID, "api_credential_name": scan.ApiCredentialName,
		"compliance_profiles": map[string]interface{}{"id": scan.ProfileID, "name": scan.ProfileName, "type": scan.ProfileType},
		"compliance_results":  resultsOut,
	})
}

// GetLatestScansByType returns latest scan per profile type for a host.
func (h *ComplianceHandler) GetLatestScansByType(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID format")
		return
	}
	result, err := h.complianceStore.GetLatestScansByType(r.Context(), hostID)
	if err != nil {
		slog.Error("compliance latest by type failed", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to fetch latest scans by type")
		return
	}
	// Convert to JSON-friendly format
	out := make(map[string]interface{})
	for k, v := range result {
		out[k] = map[string]interface{}{
			"id": v.ID, "profile_name": v.ProfileName, "profile_type": v.ProfileType,
			"score": v.Score, "total_rules": v.TotalRules, "passed": v.Passed,
			"failed": v.Failed, "warnings": v.Warnings, "skipped": v.Skipped,
			"completed_at":       v.CompletedAt,
			"severity_breakdown": v.SeverityBreakdown,
			"section_breakdown":  v.SectionBreakdown,

			"api_credential_id": v.APICredentialID, "api_credential_name": v.APICredentialName,
		}
	}
	JSON(w, http.StatusOK, out)
}

func (h *ComplianceHandler) placeForResults(w http.ResponseWriter, r *http.Request, scanID string, status, severity *string, limit, offset int32) *readPlace {
	text, err := h.complianceStore.ResultsReadSize(r.Context(), scanID, status, severity, limit, offset)
	return placeToRead(w, r, readTextBytes*text, err)
}

// GetScanResults returns paginated results for a scan.
func (h *ComplianceHandler) GetScanResults(w http.ResponseWriter, r *http.Request) {
	scanID := chi.URLParam(r, "scanId")
	if scanID == "" || !isValidUUID(scanID) {
		Error(w, http.StatusBadRequest, "Invalid scan ID format")
		return
	}
	status := strParam(r, "status")
	severity := strParam(r, "severity")
	limit := parseIntParam(r, "limit", 50, 1, 100)
	offset := parseIntParam(r, "offset", 0, 0, 10000)

	place := h.placeForResults(w, r, scanID, status, severity, int32(limit), int32(offset))
	if place == nil {
		return
	}
	defer place.done()
	results, total, severityBreakdown, err := h.complianceStore.ListResultsByScan(r.Context(), scanID, status, severity, int32(limit), int32(offset))
	if err != nil {
		slog.Error("compliance scan results failed", "error", err, "scan_id", scanID)
		Error(w, http.StatusInternalServerError, "Failed to fetch results")
		return
	}
	rows := make([]map[string]interface{}, 0, len(results))
	for _, res := range results {
		rows = append(rows, map[string]interface{}{
			"id": res.ID, "scan_id": res.ScanID, "rule_id": res.RuleID,
			"status": res.Status, "finding": res.Finding, "actual": res.Actual,
			"expected": res.Expected, "remediation": res.Remediation,
			"compliance_rules": map[string]interface{}{
				"id": res.RuleID, "rule_ref": res.RuleRef, "title": res.Title,
				"description": res.Description, "rationale": res.Rationale,
				"severity": res.Severity, "section": res.Section, "remediation": res.RuleRemediation,
			},
		})
	}
	resp := map[string]interface{}{
		"results":    rows,
		"pagination": map[string]interface{}{"total": total, "limit": limit, "offset": offset},
	}
	if severityBreakdown != nil {
		resp["severity_breakdown"] = severityBreakdown
	}
	place.json(resp)
}

// GetRules returns rules with aggregated counts.
func (h *ComplianceHandler) GetRules(w http.ResponseWriter, r *http.Request) {
	limit := parseIntParam(r, "limit", 50, 1, 200)
	offset := parseIntParam(r, "offset", 0, 0, 100000)
	severity := strParam(r, "severity")
	status := strParam(r, "status")
	search := strParam(r, "search")
	profileType := strParam(r, "profile_type")
	hostID := strParam(r, "host_id")
	sortBy := strParamDefault(r, "sort_by", "status")
	sortDir := strParamDefault(r, "sort_dir", "desc")

	rules, total, err := h.complianceStore.ListRules(r.Context(), severity, status, search, profileType, hostID, int32(limit), int32(offset), sortBy, sortDir)
	if err != nil {
		slog.Error("compliance rules failed", "error", err)
		Error(w, http.StatusInternalServerError, "Failed to fetch rules")
		return
	}
	rows := make([]map[string]interface{}, 0, len(rules))
	for _, r := range rules {
		rows = append(rows, map[string]interface{}{
			"id": r.ID, "rule_ref": r.RuleRef, "title": r.Title,
			"severity": r.Severity, "section": r.Section,
			"profile_id": r.ProfileID, "profile_type": r.ProfileType, "profile_name": r.ProfileName,
			"hosts_passed": r.HostsPassed, "hosts_failed": r.HostsFailed,
			"hosts_warned": r.HostsWarned, "total_hosts": r.TotalHosts,
		})
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"rules":      rows,
		"pagination": map[string]interface{}{"total": total, "limit": limit, "offset": offset},
	})
}

// ruleDetailTexts selects what the detail of a rule reads: its texts, and those of its result in the latest scan of each host.
const ruleDetailTexts = `SELECT concat(title, description, rationale, remediation) FROM compliance_rules WHERE id = $1
	UNION ALL SELECT concat(left(cr.finding, 4000), left(cr.actual, 4000), left(cr.expected, 4000)) FROM compliance_results cr WHERE cr.rule_id = $1 AND cr.scan_id IN (
		SELECT DISTINCT ON (host_id) id FROM compliance_scans WHERE status = 'completed' AND profile_id = (SELECT profile_id FROM compliance_rules WHERE id = $1) ORDER BY host_id, completed_at DESC)`

// GetRuleDetail returns rule detail with affected hosts.
func (h *ComplianceHandler) GetRuleDetail(w http.ResponseWriter, r *http.Request) {
	ruleID := chi.URLParam(r, "ruleId")
	if ruleID == "" || !isValidUUID(ruleID) {
		Error(w, http.StatusBadRequest, "Invalid rule ID format")
		return
	}
	place := placeForRows(w, r, h.complianceStore, ruleDetailTexts, ruleID)
	if place == nil {
		return
	}
	defer place.done()
	detail, err := h.complianceStore.GetRuleDetail(r.Context(), ruleID)
	if err != nil {
		slog.Error("compliance rule detail failed", "error", err, "rule_id", ruleID)
		Error(w, http.StatusInternalServerError, "Failed to fetch rule detail")
		return
	}
	affected := make([]map[string]interface{}, 0, len(detail.AffectedHosts))
	for _, a := range detail.AffectedHosts {
		affected = append(affected, map[string]interface{}{
			"host_id": a.HostID, "hostname": a.Hostname, "friendly_name": a.FriendlyName,
			"ip": a.IP, "status": a.Status, "finding": a.Finding,
			"actual": a.Actual, "expected": a.Expected, "scan_date": a.ScanDate,
		})
	}
	rule := detail.Rule
	place.json(map[string]interface{}{
		"rule": map[string]interface{}{
			"id": rule.ID, "rule_ref": rule.RuleRef, "title": rule.Title,
			"description": rule.Description, "rationale": rule.Rationale,
			"severity": rule.Severity, "section": rule.Section, "remediation": rule.Remediation,
			"profile_id": rule.ProfileID, "profile_type": rule.ProfileType, "profile_name": rule.ProfileName,
		},
		"affected_hosts": affected,
	})
}

// TriggerScan handles POST /compliance/trigger/:hostId.
func (h *ComplianceHandler) TriggerScan(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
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
	// Run scan now works for both on-demand and scheduled compliance modes.
	// Only reject if compliance is disabled for this host.
	if !host.ComplianceEnabled {
		Error(w, http.StatusBadRequest, "Compliance scanning is disabled for this host")
		return
	}
	var req struct {
		ProfileType          string  `json:"profile_type"`
		ProfileID            *string `json:"profile_id"`
		EnableRemediation    bool    `json:"enable_remediation"`
		FetchRemoteResources bool    `json:"fetch_remote_resources"`
	}
	if refusedBody(w, decodeJSON(r, &req)) {
		return
	}
	profileType := "all"
	if req.ProfileType != "" {
		profileType = req.ProfileType
	}
	if err := queue.ValidateComplianceScanReadiness([]byte(host.ComplianceScannerStatus), profileType, req.ProfileID, host.ComplianceOpenscapEnabled, host.ComplianceDockerBenchEnabled, store.OSBenchmark(host.PackageManager, host.OSType)); err != nil {
		Error(w, http.StatusBadRequest, err.Error())
		return
	}
	credentialID, credentialName := apiscope.CredentialOf(r.Context())
	info, err := h.startScan(r.Context(), queue.RunScanPayload{
		HostID:               hostID,
		ApiID:                host.ApiID,
		Host:                 hostFromRequest(r),
		ProfileType:          profileType,
		ProfileID:            req.ProfileID,
		EnableRemediation:    req.EnableRemediation,
		FetchRemoteResources: req.FetchRemoteResources,
		APICredentialID:      credentialID,
		APICredentialName:    credentialName,
	})
	if errors.Is(err, store.ErrScanRunning) {
		Error(w, http.StatusConflict, scanRunningMessage)
		return
	}
	if err != nil {
		slog.Error("compliance scan: could not start", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to enqueue scan")
		return
	}
	JSON(w, http.StatusOK, scanTriggerResponse(info.ID, hostID, agentConnectedHere(r.Context(), h.registry, host.ApiID)))
}

const scanRunningMessage = "A scan is already queued or running on this host. Cancel it to start another one at once."

// startScan queues a scan of a host that has none. A refused one leaves a cancel that is under way alone.
func (h *ComplianceHandler) startScan(ctx context.Context, p queue.RunScanPayload) (*asynq.TaskInfo, error) {
	task, err := queue.NewRunScanTask(p)
	if err != nil {
		return nil, err
	}
	var info *asynq.TaskInfo
	err = h.complianceStore.StartScan(ctx, p.HostID, func() (bool, error) {
		live, _, err := h.ownRunScanTask(ctx, p.HostID)
		if err != nil && !runScanTaskAbsent(err) {
			return false, err
		}
		return err == nil && queue.RunScanLive(live), nil
	}, func() error {
		if h.integrationStatus != nil {
			_ = h.integrationStatus.ClearComplianceScanCancel(ctx, p.HostID)
		}
		info, err = h.enqueueScan(task, p.HostID)
		if errors.Is(err, asynq.ErrTaskIDConflict) {
			return store.ErrScanRunning
		}
		return err
	})
	if err == nil || errors.Is(err, store.ErrScanRunning) {
		h.recordQueuedScan(ctx, p.HostID, p.ProfileType, err != nil)
	}
	return info, err
}

func scanTriggerResponse(jobID, hostID string, agentConnected bool) map[string]interface{} {
	message := "Compliance scan triggered"
	if !agentConnected {
		message = "Scan queued. The host is offline; it will start when the agent reconnects."
	}
	return map[string]interface{}{
		"success":        true,
		"message":        message,
		"jobId":          jobID,
		"hostId":         hostID,
		"agentConnected": agentConnected,
	}
}

// TriggerBulkScan handles POST /compliance/trigger/bulk.
func (h *ComplianceHandler) TriggerBulkScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HostIDs []string `json:"hostIds"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.HostIDs) == 0 {
		Error(w, http.StatusBadRequest, "hostIds required")
		return
	}
	hosts, err := h.hostsStore.GetByIDs(r.Context(), req.HostIDs)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to load hosts")
		return
	}
	hostByID := make(map[string]*models.Host)
	for i := range hosts {
		hostByID[hosts[i].ID] = &hosts[i]
	}
	enqueued := 0
	skipErrors := make([]map[string]string, 0)
	skip := func(hostID, reason string) {
		skipErrors = append(skipErrors, map[string]string{"hostId": hostID, "error": reason})
	}
	for _, hostID := range eachOnce(req.HostIDs) {
		host := hostByID[hostID]
		if host == nil {
			skip(hostID, "Host not found")
			continue
		}
		if !host.ComplianceEnabled {
			skip(hostID, "Compliance scanning is disabled for this host")
			continue
		}
		if err := queue.ValidateComplianceScanReadiness([]byte(host.ComplianceScannerStatus), "all", nil, host.ComplianceOpenscapEnabled, host.ComplianceDockerBenchEnabled, store.OSBenchmark(host.PackageManager, host.OSType)); err != nil {
			skip(hostID, err.Error())
			continue
		}
		if h.queueClient == nil {
			skip(hostID, "Queue service unavailable")
			continue
		}
		if _, err := h.startScan(r.Context(), queue.RunScanPayload{HostID: hostID, ApiID: host.ApiID, Host: hostFromRequest(r), ProfileType: "all"}); errors.Is(err, store.ErrScanRunning) {
			skip(hostID, scanRunningMessage)
			continue
		} else if err != nil {
			slog.Error("compliance bulk scan: could not start", "error", err, "host_id", hostID)
			skip(hostID, "The scan could not be queued")
			continue
		}
		enqueued++
	}
	resp := map[string]interface{}{
		"success":  true,
		"message":  "Bulk scan triggered",
		"enqueued": enqueued,
		"skipped":  len(skipErrors),
	}
	if len(skipErrors) > 0 {
		resp["errors"] = skipErrors
	}
	JSON(w, http.StatusOK, resp)
}

// CancelScan handles POST /compliance/cancel/:hostId.
// Sends cancel to agent (if connected) and removes any queued run_scan job from the queue.
func (h *ComplianceHandler) CancelScan(w http.ResponseWriter, r *http.Request) {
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
	message := store.ScanCancelledMessage
	if _, name := apiscope.CredentialOf(r.Context()); name != nil {
		message = `Stopped by API credential "` + truncateUTF8(*name, 255) + `"`
	}
	info, _, taskErr := h.ownRunScanTask(r.Context(), hostID)
	if taskErr == nil {
		taskErr = h.queueInspector.DeleteTask(queue.QueueCompliance, info.ID)
	}
	if taskErr == nil || runScanTaskAbsent(taskErr) {
		if err := h.complianceStore.ClearQueuedScan(r.Context(), hostID); err != nil {
			slog.Warn("compliance cancel: could not clear queued scan", "error", err, "host_id", hostID)
		}
	} else {
		slog.Warn("compliance cancel: could not remove queued scan", "error", taskErr, "host_id", hostID)
	}
	// Set cancel flag so worker won't re-queue if it runs before DeleteTask propagates
	if h.integrationStatus != nil {
		_ = h.integrationStatus.SetComplianceScanCancel(r.Context(), hostID, message)
	}
	sendErr := agentregistry.ErrNotConnected
	if agentConnectedHere(r.Context(), h.registry, host.ApiID) {
		sendErr = h.registry.SendJSONScoped(host.ApiID, hostctx.TenantHostKey(r.Context()), map[string]interface{}{"type": "compliance_scan_cancel"})
	}
	cancelled, err := h.complianceStore.CancelActiveScans(r.Context(), hostID, message)
	if err != nil {
		slog.Error("compliance cancel: failed to mark scans cancelled", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to cancel scan")
		return
	}
	resp := map[string]interface{}{
		"success":        true,
		"message":        "Scan cancel sent",
		"scansCancelled": cancelled,
	}
	if sendErr != nil {
		slog.Warn("compliance cancel: failed to notify agent", "error", sendErr, "host_id", hostID)
		resp["message"] = "Scan cancelled; the agent could not be notified and may still finish it"
		resp["agentNotified"] = false
	}
	JSON(w, http.StatusOK, resp)
}

// InstallScanner handles POST /compliance/install-scanner/:hostId.
func (h *ComplianceHandler) InstallScanner(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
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
	if msg := builtInScannerRefusal(host, complianceActionInstallScanner); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	if h.installInProgress(r.Context(), hostID, host.ApiID) {
		Error(w, http.StatusConflict, "An install is already running on this host. Cancel it first to start another.")
		return
	}
	task, err := queue.NewInstallComplianceToolsTask(hostID, host.ApiID, hostctx.TenantHostKey(r.Context()))
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create install task")
		return
	}
	// Drop the previous install's events before the new job exists, so the
	// first poll cannot read the old run's terminal step as this run's outcome.
	if h.integrationStatus != nil {
		_ = h.integrationStatus.ClearInstallEvents(r.Context(), host.ApiID, "compliance")
	}
	info, err := h.queueClient.Enqueue(task)
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to enqueue install")
		return
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.SetComplianceInstallJob(r.Context(), hostID, info.ID)
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Install scanner queued",
		"jobId":   info.ID,
		"hostId":  hostID,
	})
}

// CancelInstall handles POST /compliance/install-scanner/:hostId/cancel.
func (h *ComplianceHandler) CancelInstall(w http.ResponseWriter, r *http.Request) {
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
	jobID := ""
	if h.integrationStatus != nil {
		jobID, _ = h.integrationStatus.GetComplianceInstallJob(r.Context(), hostID)
	}
	if jobID == "" {
		JSON(w, http.StatusOK, map[string]interface{}{
			"success": true,
			"message": "No active install job",
		})
		return
	}
	_ = h.integrationStatus.SetComplianceInstallCancel(r.Context(), jobID)
	_ = h.integrationStatus.ClearComplianceInstallJob(r.Context(), hostID)
	if h.queueInspector != nil {
		info, infoErr := h.queueInspector.GetTaskInfo(queue.QueueCompliance, jobID)
		if err := h.queueInspector.DeleteTask(queue.QueueCompliance, jobID); err == nil && infoErr == nil && h.jobHistory != nil &&
			(info.State == asynq.TaskStatePending || info.State == asynq.TaskStateScheduled) {
			_ = h.jobHistory.RecordCancelledBeforeStart(r.Context(), jobID, queue.QueueCompliance, queue.TypeInstallComplianceTools, hostID, host.ApiID)
		}
	}
	if h.jobHistory != nil {
		if err := h.jobHistory.RecordCancelled(r.Context(), jobID); err != nil {
			slog.Warn("compliance install: failed to record the cancel", "error", err, "host_id", hostID)
		}
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Cancel requested",
	})
}

// installJobStatusFromEvents derives the install outcome from the agent's
// install_events, returning the status and the message to report as `error`.
//
// The queue state this overrides only describes delivery of the WebSocket
// command, which reaches a terminal state the moment the agent is told to
// begin, so it reads "completed" or "unknown" for an install that failed.
//
// The outcome deliberately does NOT come from the stored `status` field, even
// though the install path sets it. That field is shared with the agent's
// periodic availability report, which writes "error" on any host where OpenSCAP
// is simply not present yet, from two seconds after agent startup onwards and
// again on every refresh the compliance tab triggers. Reading it would report
// every fresh install as already failed before the agent had done anything, and
// report a re-install on a working host as already complete.
//
// install_events are written only by runInstallScanner, and its last step is
// always `complete`, `done` on success and `failed` on failure. Anything
// short of that terminal step leaves the queue state alone rather than
// inventing a verdict: an install that died mid-flight should not read as
// permanently active.
// The failure message is taken from the step that actually failed rather than
// from the terminal step or the stored `message`. The failing step carries the
// specific reason ("OpenSCAP installation failed: found no installable ...")
// where `complete` is sometimes just "Installation failed", and unlike
// `message` it cannot be overwritten by the availability reporter.
func installJobStatusFromEvents(events []interface{}) (status, message string, ok bool) {
	terminal := ""
	terminalMsg := ""
	failedStepMsg := ""

	for _, raw := range events {
		e, isMap := raw.(map[string]interface{})
		if !isMap {
			continue
		}
		step, _ := e["step"].(string)
		stepStatus, _ := e["status"].(string)
		msg, _ := e["message"].(string)

		if step == "complete" {
			switch stepStatus {
			case "failed":
				terminal, terminalMsg = "failed", msg
			case "done":
				terminal, terminalMsg = "completed", msg
			}
			continue
		}
		if stepStatus == "failed" && msg != "" && failedStepMsg == "" {
			failedStepMsg = msg
		}
	}

	if terminal == "" {
		return "", "", false
	}
	if terminal == "failed" && failedStepMsg != "" {
		return terminal, failedStepMsg, true
	}
	return terminal, terminalMsg, true
}

// GetInstallJobStatus handles GET /compliance/install-job/:hostId.
// Returns job status plus install_events/message from integration status (agent reports to Redis).
func (h *ComplianceHandler) GetInstallJobStatus(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	jobID := ""
	if h.integrationStatus != nil {
		jobID, _ = h.integrationStatus.GetComplianceInstallJob(r.Context(), hostID)
	}
	resp := map[string]interface{}{
		"success": true,
		"jobId":   nil,
		"status":  "none",
	}
	if jobID == "" {
		JSON(w, http.StatusOK, resp)
		return
	}
	resp["jobId"] = jobID

	status := "unknown"
	var dispatchedAt time.Time
	awaitingAgent := false
	if h.queueInspector != nil {
		info, err := h.queueInspector.GetTaskInfo(queue.QueueCompliance, jobID)
		if err == nil {
			raw := info.State.String()
			switch raw {
			case "pending", "scheduled":
				status = "waiting"
			case "active":
				status = "active"
			case "completed":
				status = "completed"
				awaitingAgent = true
				dispatchedAt = info.CompletedAt
			case "retry":
				status = "active"
			case "archived":
				status = "failed"
				resp["error"] = "The install could not be started on the agent. Check that it is connected, then click Install Scanner to try again."
			default:
				status = raw
			}
		}
	}
	resp["status"] = status

	// Merge integration status (install_events, message, progress) from Redis for progress feedback
	if h.integrationStatus != nil {
		host, err := h.hostsStore.GetByID(r.Context(), hostID)
		if err == nil && host != nil {
			live, _ := h.integrationStatus.Get(r.Context(), host.ApiID, "compliance")
			if live != nil {
				if msg, ok := live["message"].(string); ok && msg != "" {
					resp["message"] = msg
				}
				eventsJobID, _ := live["install_job_id"].(string)
				if evts, ok := live["install_events"].([]interface{}); ok && len(evts) > 0 && queue.InstallEventsMatchJob(eventsJobID, jobID) {
					resp["install_events"] = evts
					if mapped, reason, ok := installJobStatusFromEvents(evts); ok {
						awaitingAgent = false
						resp["status"] = mapped
						if mapped == "failed" {
							// live["message"] is the last resort only: the
							// availability reporter writes that field too, so it
							// may describe the host rather than this install.
							if reason == "" {
								reason, _ = live["message"].(string)
							}
							if reason != "" {
								resp["error"] = reason
							}
						}
					}
				}
				if prog, ok := live["progress"].(float64); ok {
					resp["progress"] = prog
				}
			}
		}
	}
	if awaitingAgent {
		st, errMsg := installStatusAwaitingAgent(dispatchedAt, time.Now())
		resp["status"] = st
		if errMsg != "" {
			resp["error"] = errMsg
		}
	}

	JSON(w, http.StatusOK, resp)
}

func (h *ComplianceHandler) installInProgress(ctx context.Context, hostID, apiID string) bool {
	return complianceInstallInProgress(ctx, h.queueInspector, h.integrationStatus, hostID, apiID)
}

func complianceInstallInProgress(ctx context.Context, inspector *asynq.Inspector, integrationStatus *store.IntegrationStatusStore, hostID, apiID string) bool {
	if inspector == nil || integrationStatus == nil {
		return false
	}
	jobID, _ := integrationStatus.GetComplianceInstallJob(ctx, hostID)
	if jobID == "" {
		return false
	}
	info, err := inspector.GetTaskInfo(queue.QueueCompliance, jobID)
	if err != nil {
		return false
	}
	live, _ := integrationStatus.Get(ctx, apiID, "compliance")
	if eventsJobID, _ := live["install_job_id"].(string); eventsJobID == jobID {
		if evts, ok := live["install_events"].([]interface{}); ok {
			if _, _, finished := installJobStatusFromEvents(evts); finished {
				return false
			}
		}
	}
	switch info.State.String() {
	case "pending", "scheduled", "active", "retry":
		return true
	case "completed":
	default:
		return false
	}
	if live != nil {
		eventsJobID, _ := live["install_job_id"].(string)
		if evts, ok := live["install_events"].([]interface{}); ok && queue.InstallEventsMatchJob(eventsJobID, jobID) {
			if _, _, finished := installJobStatusFromEvents(evts); finished {
				return false
			}
		}
	}
	status, _ := installStatusAwaitingAgent(info.CompletedAt, time.Now())
	return status == "active"
}

func (h *ComplianceHandler) enqueueScan(task *asynq.Task, hostID string) (*asynq.TaskInfo, error) {
	return enqueueReplacingArchived(h.queueClient, h.queueInspector, task, queue.QueueCompliance, queue.RunScanTaskID(hostID))
}

// enqueueReplacingArchived replaces a dead task: an archived task keeps its fixed
// task ID and would otherwise block the next one until the archive expires.
func enqueueReplacingArchived(client *asynq.Client, inspector *asynq.Inspector, task *asynq.Task, queueName, taskID string) (*asynq.TaskInfo, error) {
	info, err := client.Enqueue(task, asynq.TaskID(taskID))
	if !errors.Is(err, asynq.ErrTaskIDConflict) || inspector == nil {
		return info, err
	}
	existing, ierr := inspector.GetTaskInfo(queueName, taskID)
	if ierr != nil || existing.State != asynq.TaskStateArchived {
		return info, err
	}
	if derr := inspector.DeleteTask(queueName, existing.ID); derr != nil {
		return info, err
	}
	return client.Enqueue(task, asynq.TaskID(taskID))
}

// replaceDeadSSGUpgrade handles a uniqueness lock still held by an archived ssg_upgrade, which would otherwise make
// the host's upgrades report "already queued" until the lock expires. It returns the live task's ID when one exists.
func (h *ComplianceHandler) replaceDeadSSGUpgrade(task *asynq.Task, hostID, contextHost string) (string, *asynq.TaskInfo, error) {
	if h.queueInspector == nil {
		return "", nil, asynq.ErrDuplicateTask
	}
	live, archived, err := findSSGUpgradeTasks(h.queueInspector, hostID, contextHost, task.Payload())
	if err != nil {
		return "", nil, asynq.ErrDuplicateTask
	}
	if live != "" {
		return live, nil, nil
	}
	for _, id := range archived {
		if err := h.queueInspector.DeleteTask(queue.QueueCompliance, id); err != nil && !errors.Is(err, asynq.ErrTaskNotFound) {
			return "", nil, asynq.ErrDuplicateTask
		}
	}
	info, err := h.queueClient.Enqueue(task)
	return "", info, err
}

const ssgUpgradeListPageSize = 500

// findSSGUpgradeTasks returns a live upgrade for hostID in contextHost, or else the archived tasks with this exact
// payload, which share its uniqueness lock.
func findSSGUpgradeTasks(in *asynq.Inspector, hostID, contextHost string, payload []byte) (live string, archived []string, err error) {
	lists := []struct {
		list func(string, ...asynq.ListOption) ([]*asynq.TaskInfo, error)
		live bool
	}{
		{in.ListActiveTasks, true},
		{in.ListPendingTasks, true},
		{in.ListScheduledTasks, true},
		{in.ListRetryTasks, true},
		{in.ListArchivedTasks, false},
	}
	for _, l := range lists {
		for page := 1; ; page++ {
			tasks, err := l.list(queue.QueueCompliance, asynq.Page(page), asynq.PageSize(ssgUpgradeListPageSize))
			if err != nil {
				return "", nil, err
			}
			for _, t := range tasks {
				if t.Type != queue.TypeSSGUpgrade {
					continue
				}
				var p queue.SSGUpgradePayload
				if json.Unmarshal(t.Payload, &p) != nil || p.HostID != hostID || p.Host != contextHost {
					continue
				}
				if l.live {
					return t.ID, nil, nil
				}
				if bytes.Equal(t.Payload, payload) {
					archived = append(archived, t.ID)
				}
			}
			if len(tasks) < ssgUpgradeListPageSize {
				break
			}
		}
	}
	return "", archived, nil
}

// installStatusAwaitingAgent covers the gap between the queue handing the
// install to the agent and the agent reporting its final step.
func installStatusAwaitingAgent(dispatchedAt, now time.Time) (status, errMsg string) {
	if !dispatchedAt.IsZero() && now.Sub(dispatchedAt) < queue.InstallReportWindow {
		return "active", ""
	}
	return "failed", queue.InstallNotReported
}

// UpgradeSSG handles POST /compliance/upgrade-ssg/:hostId.
// Enqueues a per-host ssg_upgrade job so progress is tracked in job_history.
func (h *ComplianceHandler) UpgradeSSG(w http.ResponseWriter, r *http.Request) {
	if h.queueClient == nil {
		Error(w, http.StatusServiceUnavailable, "Queue service unavailable")
		return
	}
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
	if msg := builtInScannerRefusal(host, complianceActionUpgradeSSG); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	ssgVersion := h.readSSGVersion()
	if ssgVersion == "" {
		Error(w, http.StatusServiceUnavailable, "No SSG content available on server")
		return
	}
	task, err := queue.NewSSGUpgradeTask(queue.SSGUpgradePayload{
		HostID:     hostID,
		ApiID:      host.ApiID,
		Host:       hostFromRequest(r),
		SSGVersion: ssgVersion,
	})
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to create upgrade task")
		return
	}
	info, err := h.queueClient.Enqueue(task)
	if errors.Is(err, asynq.ErrDuplicateTask) {
		var live string
		live, info, err = h.replaceDeadSSGUpgrade(task, hostID, hostFromRequest(r))
		if live != "" {
			if h.integrationStatus != nil {
				_ = h.integrationStatus.SetSSGUpgradeJob(r.Context(), hostID, live)
			}
			JSON(w, http.StatusOK, map[string]interface{}{
				"success": true,
				"message": "SSG upgrade already queued",
				"version": ssgVersion,
				"jobId":   live,
			})
			return
		}
		if errors.Is(err, asynq.ErrDuplicateTask) {
			JSON(w, http.StatusOK, map[string]interface{}{
				"success": true,
				"message": "An SSG upgrade was requested for this host in the last 15 minutes",
				"version": ssgVersion,
			})
			return
		}
	}
	if err != nil {
		Error(w, http.StatusInternalServerError, "Failed to enqueue SSG upgrade")
		return
	}
	if h.integrationStatus != nil {
		_ = h.integrationStatus.SetSSGUpgradeJob(r.Context(), hostID, info.ID)
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "SSG upgrade queued",
		"version": ssgVersion,
		"jobId":   info.ID,
	})
}

// GetSSGUpgradeJobStatus handles GET /compliance/ssg-upgrade-job/:hostId.
// Returns the SSG upgrade job status from the queue for progress tracking.
func (h *ComplianceHandler) GetSSGUpgradeJobStatus(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	jobID := ""
	if h.integrationStatus != nil {
		jobID, _ = h.integrationStatus.GetSSGUpgradeJob(r.Context(), hostID)
	}
	if jobID == "" {
		JSON(w, http.StatusOK, map[string]interface{}{"status": "none", "message": "No SSG upgrade job found"})
		return
	}

	resp := map[string]interface{}{
		"jobId":  jobID,
		"status": "unknown",
	}

	if h.queueInspector != nil {
		if info, err := h.queueInspector.GetTaskInfo(queue.QueueCompliance, jobID); err == nil {
			switch info.State {
			case asynq.TaskStatePending:
				resp["status"] = "waiting"
				resp["message"] = "SSG upgrade queued"
			case asynq.TaskStateActive:
				resp["status"] = "active"
				resp["message"] = "SSG upgrade in progress"
			case asynq.TaskStateCompleted:
				resp["status"] = "completed"
				resp["message"] = "SSG upgrade completed"
			case asynq.TaskStateRetry:
				resp["status"] = "delayed"
				resp["message"] = "SSG upgrade will retry"
			default:
				resp["status"] = "completed"
				resp["message"] = "SSG upgrade sent to agent"
			}
		} else {
			// Task no longer in queue - assume completed.
			resp["status"] = "completed"
			resp["message"] = "SSG upgrade completed"
		}
	}

	JSON(w, http.StatusOK, resp)
}

// readSSGVersion reports which SSG release the content directory holds.
func (h *ComplianceHandler) readSSGVersion() string {
	return ssgcontent.Version(h.ssgContentDir)
}

// listSSGFiles returns the names of all ssg-*-ds.xml files in the content dir.
func (h *ComplianceHandler) listSSGFiles() []string {
	return ssgcontent.Files(h.ssgContentDir)
}

// SSGVersion handles GET /compliance/ssg-info (session auth). Agents use
// AgentSSGVersion instead; this one stays a 200 with an empty version when no
// content is bundled, so Compliance Settings still renders.
func (h *ComplianceHandler) SSGVersion(w http.ResponseWriter, r *http.Request) {
	JSON(w, http.StatusOK, map[string]interface{}{
		"version": h.readSSGVersion(),
		"files":   h.listSSGFiles(),
	})
}

// AgentSSGVersion handles GET /compliance/ssg-version (agent auth).
//
// Unlike the session-facing SSGVersion, a server with no bundled content is a
// 503 here rather than a 200 with an empty version. Agents have no other source
// for SSG content, so an ambiguous success would leave them unable to tell
// "nothing to do" from "the server cannot serve me".
func (h *ComplianceHandler) AgentSSGVersion(w http.ResponseWriter, r *http.Request) {
	if !h.authenticateAgent(w, r) {
		return
	}
	payload, ok := h.agentSSGVersionPayload()
	if !ok {
		Error(w, http.StatusServiceUnavailable, "No SSG content available on server")
		return
	}
	JSON(w, http.StatusOK, payload)
}

// agentSSGVersionPayload builds the agent-facing version response, reporting
// false when this server has no bundled content to offer.
func (h *ComplianceHandler) agentSSGVersionPayload() (map[string]interface{}, bool) {
	version := h.readSSGVersion()
	if version == "" {
		return nil, false
	}
	files := h.listSSGFiles()
	payload := map[string]interface{}{
		"version": version,
		"files":   files,
	}
	signatures := map[string]string{}
	for _, f := range files {
		if sig := util.ReadSignatureFile(filepath.Join(h.ssgContentDir, f)); sig != "" {
			signatures[f] = sig
		}
	}
	if len(signatures) > 0 {
		payload["signatures"] = signatures
	}
	return payload, true
}

// SSGContent handles GET /compliance/ssg-content/{filename} (agent auth).
// Serves a specific datastream file from the SSG content directory.
func (h *ComplianceHandler) SSGContent(w http.ResponseWriter, r *http.Request) {
	if !h.authenticateAgent(w, r) {
		return
	}
	filename := chi.URLParam(r, "filename")
	if !ssgcontent.FilenameRe.MatchString(filename) {
		Error(w, http.StatusBadRequest, "Invalid filename")
		return
	}
	filePath := filepath.Join(h.ssgContentDir, filename)
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		Error(w, http.StatusNotFound, "Content file not found")
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	http.ServeFile(w, r, filePath)
}

// authenticateAgent verifies agent API credentials from the request headers,
// writing the failure and returning false when they cannot be accepted.
func (h *ComplianceHandler) authenticateAgent(w http.ResponseWriter, r *http.Request) bool {
	apiID := r.Header.Get("X-API-ID")
	apiKey := r.Header.Get("X-API-KEY")
	if apiID == "" || apiKey == "" {
		JSON(w, http.StatusUnauthorized, map[string]string{"error": "API credentials required"})
		return false
	}
	return AuthenticateAgentKey(r.Context(), w, h.hostsStore, apiID, apiKey) != nil
}

var agentProfileIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_.\-]{1,256}$`)

// isAgentProfileID mirrors the agent's validateProfileID; the agent drops the
// whole remediate_rule message when profile_id fails it.
func isAgentProfileID(s string) bool {
	return agentProfileIDPattern.MatchString(s)
}

// RemediateRule handles POST /compliance/remediate/:hostId.
func (h *ComplianceHandler) RemediateRule(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID")
		return
	}
	var req struct {
		RuleID string `json:"rule_id"`
	}
	if err := decodeJSON(r, &req); err != nil || req.RuleID == "" {
		Error(w, http.StatusBadRequest, "rule_id required")
		return
	}
	host, err := h.hostsStore.GetByID(r.Context(), hostID)
	if err != nil || host == nil {
		Error(w, http.StatusNotFound, "Host not found")
		return
	}
	if msg := builtInScannerRefusal(host, complianceActionRemediate); msg != "" {
		Error(w, http.StatusBadRequest, msg)
		return
	}
	if !agentConnectedHere(r.Context(), h.registry, host.ApiID) {
		Error(w, http.StatusServiceUnavailable, "Agent is not connected")
		return
	}
	msg := map[string]interface{}{"type": "remediate_rule", "rule_id": req.RuleID}
	profileName, err := h.complianceStore.GetRemediationProfileName(r.Context(), hostID, req.RuleID)
	if err != nil {
		slog.Warn("compliance remediate: profile lookup failed", "error", err, "host_id", hostID)
	}
	if isAgentProfileID(profileName) {
		msg["profile_id"] = profileName
	}
	if err := h.registry.SendJSONScoped(host.ApiID, hostctx.TenantHostKey(r.Context()), msg); err != nil {
		Error(w, http.StatusServiceUnavailable, "Failed to send remediate command")
		return
	}
	JSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"message": "Remediation triggered",
	})
}

// GetTrends returns compliance score trends for a host.
func (h *ComplianceHandler) GetTrends(w http.ResponseWriter, r *http.Request) {
	hostID := chi.URLParam(r, "hostId")
	if hostID == "" || !isValidUUID(hostID) {
		Error(w, http.StatusBadRequest, "Invalid host ID format")
		return
	}
	days := parseIntParam(r, "days", 30, 1, 365)

	rows, err := h.complianceStore.GetTrends(r.Context(), hostID, days)
	if err != nil {
		slog.Error("compliance trends failed", "error", err, "host_id", hostID)
		Error(w, http.StatusInternalServerError, "Failed to fetch trends")
		return
	}
	out := make([]map[string]interface{}, 0, len(rows))
	for _, r := range rows {
		out = append(out, map[string]interface{}{
			"completed_at":        pgTime(r.CompletedAt),
			"score":               r.Score,
			"compliance_profiles": map[string]interface{}{"name": r.ProfileName, "type": r.ProfileType},
		})
	}
	JSON(w, http.StatusOK, out)
}

func parseIntParam(r *http.Request, key string, defaultVal, min, max int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return defaultVal
	}
	n := 0
	for _, c := range v {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		} else {
			return defaultVal
		}
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

func strParam(r *http.Request, key string) *string {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil
	}
	return &v
}

func strParamDefault(r *http.Request, key, defaultVal string) string {
	v := r.URL.Query().Get(key)
	if v == "" {
		return defaultVal
	}
	return v
}

func isValidUUID(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}
