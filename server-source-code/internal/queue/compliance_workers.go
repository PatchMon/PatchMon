package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

const (
	complianceInstallJobPrefix    = "compliance_install_job:"
	complianceInstallCancelPrefix = "compliance_install_cancel:"
	complianceScanRetryDelay      = 1 * time.Minute
	complianceInstallRetryDelay   = 30 * time.Second
	// InstallReportWindow is how long an agent has to report the end of an install it was sent.
	InstallReportWindow = 20 * time.Minute
	// InstallNotReported is the outcome of an install whose agent let InstallReportWindow pass.
	InstallNotReported = "The agent did not report the install finishing. Check the agent log, then click Install Scanner to try again."
	// maxScanRequeueAttempts limits how many times a run_scan job will be
	// re-queued when the agent is offline, preventing infinite loops for
	// decommissioned or permanently unreachable agents.
	maxScanRequeueAttempts = 30 // ~30 minutes at 1-minute intervals
)

var errWindowsScannerNotReported = errors.New("this host has not reported its Windows scanner yet. If its agent is older than this server, update the agent, then try again")

type complianceScannerStatusPayload struct {
	Components  map[string]string `json:"components"`
	ScannerInfo struct {
		OpenSCAPAvailable    *bool `json:"openscap_available"`
		DockerBenchAvailable *bool `json:"docker_bench_available"`
	} `json:"scanner_info"`
}

// ValidateComplianceScanReadiness checks scanner state the agent has already reported.
// Unknown or absent scanner status is allowed so older agents are not blocked, except for the Windows
// scanner: an agent that does not report it does not have it.
// benchmark is the host's scanner type from store.OSBenchmark; openscapEnabled is its toggle.
func ValidateComplianceScanReadiness(scannerStatus []byte, profileType string, profileID *string, openscapEnabled, dockerBenchEnabled bool, benchmark string) error {
	requested := requestedComplianceScanners(profileType, profileID, benchmark)
	if len(requested) == 0 {
		if openscapEnabled {
			requested = append(requested, benchmark)
		}
		if dockerBenchEnabled && benchmark != store.BenchmarkMSCP {
			requested = append(requested, "docker-bench")
		}
		if len(requested) == 0 {
			return fmt.Errorf("no compliance scanners are enabled for this host")
		}
	}

	for _, scanner := range requested {
		switch scanner {
		case store.BenchmarkOpenSCAP, store.BenchmarkMSCP, store.BenchmarkWindows:
			if !openscapEnabled {
				return fmt.Errorf("%s scanner is disabled for this host", scannerDisplayName(scanner))
			}
		case "docker-bench":
			if benchmark == store.BenchmarkMSCP {
				return fmt.Errorf("docker-bench scanner is not supported on macOS")
			}
			if !dockerBenchEnabled {
				return fmt.Errorf("docker-bench scanner is disabled for this host")
			}
		}
	}

	status, ok := parseComplianceScannerStatus(scannerStatus)
	if slices.Contains(requested, store.BenchmarkWindows) && status.Components[store.BenchmarkWindows] == "" {
		return errWindowsScannerNotReported
	}
	if !ok {
		return nil
	}
	for _, scanner := range requested {
		if componentStatus, blocked := blockedScannerStatus(status, scanner); blocked {
			return fmt.Errorf("%s scanner is %s", scannerDisplayName(scanner), componentStatus)
		}
	}
	return nil
}

func requestedComplianceScanners(profileType string, profileID *string, benchmark string) []string {
	if profileID != nil && strings.TrimSpace(*profileID) == "docker-bench" {
		return []string{"docker-bench"}
	}

	switch strings.TrimSpace(profileType) {
	case "docker-bench":
		return []string{"docker-bench"}
	case "", "all":
		return nil
	default:
		return []string{benchmark}
	}
}

func parseComplianceScannerStatus(raw []byte) (complianceScannerStatusPayload, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return complianceScannerStatusPayload{}, false
	}
	var status complianceScannerStatusPayload
	if err := json.Unmarshal(raw, &status); err != nil {
		return complianceScannerStatusPayload{}, false
	}
	return status, true
}

func blockedScannerStatus(status complianceScannerStatusPayload, scanner string) (string, bool) {
	if status.Components != nil {
		if value, ok := status.Components[scanner]; ok {
			normalized := strings.ToLower(strings.TrimSpace(value))
			if normalized != "" && normalized != "ready" {
				return normalized, true
			}
			return "", false
		}
	}

	switch scanner {
	case "openscap":
		if status.ScannerInfo.OpenSCAPAvailable != nil && !*status.ScannerInfo.OpenSCAPAvailable {
			return "unavailable", true
		}
	case "docker-bench":
		if status.ScannerInfo.DockerBenchAvailable != nil && !*status.ScannerInfo.DockerBenchAvailable {
			return "unavailable", true
		}
	}
	return "", false
}

// effectiveScanType resolves the requested type for a host whose own scanner is benchmark. It
// reports false when nothing that was asked for is enabled.
func effectiveScanType(requested, benchmark string, osEnabled, dockerBenchEnabled bool) (string, bool) {
	all := requested == "" || requested == "all"
	switch {
	case requested == "docker-bench":
		return requested, true
	case benchmark == store.BenchmarkMSCP:
		return benchmark, osEnabled
	case !all && benchmark == store.BenchmarkWindows:
		return benchmark, true
	case !all:
		return requested, true
	case osEnabled && dockerBenchEnabled:
		return "all", true
	case dockerBenchEnabled:
		return "docker-bench", true
	}
	return benchmark, osEnabled
}

func scannerDisplayName(scanner string) string {
	switch scanner {
	case "openscap":
		return "OpenSCAP"
	case "docker-bench":
		return "Docker Bench"
	case "mscp":
		return "mSCP (macOS)"
	case store.BenchmarkWindows:
		return "Windows Server baseline"
	default:
		return scanner
	}
}

// RunScanHandler handles run_scan jobs.
type RunScanHandler struct {
	registry          *agentregistry.Registry
	db                *database.DB
	poolCache         *hostctx.PoolCache
	compliance        *store.ComplianceStore
	integrationStatus *store.IntegrationStatusStore
	log               *slog.Logger
}

// NewRunScanHandler creates a run_scan handler.
func NewRunScanHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, compliance *store.ComplianceStore, integrationStatus *store.IntegrationStatusStore, log *slog.Logger) *RunScanHandler {
	return &RunScanHandler{
		registry:          registry,
		db:                db,
		poolCache:         poolCache,
		compliance:        compliance,
		integrationStatus: integrationStatus,
		log:               log,
	}
}

// ProcessTask implements asynq.Handler.
func (h *RunScanHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p RunScanPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return fmt.Errorf("decode run_scan payload: %v: %w", err, asynq.SkipRetry)
	}

	// Resolve per-context DB and put it on ctx so DBProvider-backed stores
	// (h.compliance) resolve to the same database.
	ctx, d, err := resolveDBFromPayload(ctx, t.Payload(), h.db, h.poolCache)
	if err != nil {
		return err
	}
	if d != nil {
		ctx = hostctx.WithDB(ctx, d)
	}
	// Not deferred: a panic leaves the task to be retried, so its queued record must stay.
	err = h.runScan(ctx, p, d)
	if d != nil && !errors.Is(err, ErrRetryLater) {
		_ = d.Queries.DeleteComplianceQueuedScan(ctx, p.HostID)
	}
	return err
}

// recordScan records the scan as running, once for each scanner that the agent runs for it.
func (h *RunScanHandler) recordScan(ctx context.Context, p RunScanPayload, profileType, benchmark string) ([]string, error) {
	type profile struct{ name, scanner string }
	var profiles []profile
	all := profileType == "all"
	if profileType == store.BenchmarkOpenSCAP || (all && benchmark == store.BenchmarkOpenSCAP) {
		profiles = append(profiles, profile{"OpenSCAP Scan", store.BenchmarkOpenSCAP})
	}
	if profileType == store.BenchmarkMSCP {
		profiles = append(profiles, profile{"mSCP Scan", store.BenchmarkMSCP})
	}
	if profileType == store.BenchmarkWindows || (all && benchmark == store.BenchmarkWindows) {
		profiles = append(profiles, profile{store.WindowsRunningProfileName, store.BenchmarkWindows})
	}
	if all || profileType == "docker-bench" {
		profiles = append(profiles, profile{"Docker Bench Security", "docker-bench"})
	}
	ids := make([]string, 0, len(profiles))
	for _, pr := range profiles {
		prof, err := h.compliance.GetOrCreateProfile(ctx, pr.name, pr.scanner)
		if err != nil {
			return nil, fmt.Errorf("profile %q: %w", pr.name, err)
		}
		ids = append(ids, prof.ID)
	}
	return h.compliance.RecordRunningScans(ctx, p.HostID, ids, p.APICredentialID, p.APICredentialName)
}

func (h *RunScanHandler) runScan(ctx context.Context, p RunScanPayload, d *database.DB) error {
	taskID, _ := asynq.GetTaskID(ctx)
	retryCount, _ := asynq.GetRetryCount(ctx)
	attempt := int32(retryCount + 1)

	if d != nil && taskID != "" && retryCount == 0 {
		host, err := d.Queries.GetHostByApiID(ctx, p.ApiID)
		var hostID *string
		if err == nil {
			hostID = &host.ID
		}
		apiIDPtr := &p.ApiID
		_ = d.Queries.InsertJobHistory(ctx, db.InsertJobHistoryParams{
			ID:            uuid.New().String(),
			JobID:         taskID,
			QueueName:     QueueCompliance,
			JobName:       TypeRunScan,
			HostID:        hostID,
			ApiID:         apiIDPtr,
			Status:        "active",
			AttemptNumber: attempt,
		})
	}

	if d != nil {
		if err := d.Queries.DeleteRunningComplianceScansOfHost(ctx, p.HostID); err != nil {
			h.log.Warn("run_scan: could not remove the records of an earlier attempt", "host_id", p.HostID, "error", err)
		}
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		if h.integrationStatus != nil && h.integrationStatus.IsComplianceScanCancelled(ctx, p.HostID) {
			h.log.Info("run_scan: cancelled, not re-queuing", "host_id", p.HostID)
			if taskID != "" && d != nil {
				_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
			}
			return nil
		}
		if scanRetriesExhausted(ctx) {
			h.log.Warn("run_scan: agent offline, max re-queue attempts reached - giving up",
				"host_id", p.HostID)
			if taskID != "" && d != nil {
				msg := "Agent remained offline after maximum retry attempts"
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{
					JobID: taskID, ErrorMessage: &msg,
				})
			}
			return nil
		}
		h.log.Info("run_scan: agent offline, will retry", "host_id", p.HostID)
		if taskID != "" && d != nil {
			_ = d.Queries.UpdateJobHistoryDelayed(ctx, taskID)
		}
		return fmt.Errorf("agent offline: %w", ErrRetryLater)
	}

	openscapEnabled := true
	dockerBenchEnabled := false
	benchmark := store.BenchmarkOpenSCAP
	host, err := d.Queries.GetHostByID(ctx, p.HostID)
	if err == nil {
		openscapEnabled = host.ComplianceOpenscapEnabled
		dockerBenchEnabled = host.ComplianceDockerBenchEnabled
		benchmark = store.OSBenchmark(host.PackageManager, host.OsType)
	}

	effectiveProfileType, enabled := effectiveScanType(p.ProfileType, benchmark, openscapEnabled, dockerBenchEnabled)
	if !enabled {
		h.log.Warn("run_scan: no enabled scanner, skipping", "host_id", p.HostID, "scanner", benchmark)
		if taskID != "" && d != nil {
			_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
		}
		return nil
	}
	if benchmark == store.BenchmarkMSCP {
		dockerBenchEnabled = false
	}

	if err == nil {
		if readinessErr := ValidateComplianceScanReadiness(host.ComplianceScannerStatus, effectiveProfileType, p.ProfileID, openscapEnabled, dockerBenchEnabled, benchmark); readinessErr != nil {
			h.log.Warn("run_scan: scanner not ready", "host_id", p.HostID, "error", readinessErr)
			if taskID != "" && d != nil {
				msg := readinessErr.Error()
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{
					JobID: taskID, ErrorMessage: &msg,
				})
			}
			return nil
		}
	}

	profileID := ""
	if p.ProfileID != nil {
		profileID = *p.ProfileID
	}
	msg := map[string]interface{}{
		"type":                   "compliance_scan",
		"profile_type":           effectiveProfileType,
		"profile_id":             nil,
		"enable_remediation":     p.EnableRemediation,
		"fetch_remote_resources": p.FetchRemoteResources,
		"openscap_enabled":       openscapEnabled,
		"docker_bench_enabled":   dockerBenchEnabled,
	}
	if profileID != "" {
		msg["profile_id"] = profileID
	}
	cancelled := func() bool {
		return h.integrationStatus != nil && h.integrationStatus.IsComplianceScanCancelled(ctx, p.HostID)
	}
	retryOrGiveUp := func(what, giveUp string, err error) error {
		if cancelled() {
			h.log.Info("run_scan: cancelled, not re-queuing", "host_id", p.HostID)
			if taskID != "" {
				_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
			}
			return nil
		}
		h.log.Warn("run_scan: attempt failed", "host_id", p.HostID, "step", what, "error", err)
		if scanRetriesExhausted(ctx) {
			h.log.Warn("run_scan: max re-queue attempts reached - giving up", "host_id", p.HostID)
			if taskID != "" {
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &giveUp})
			}
			return nil
		}
		if taskID != "" {
			_ = d.Queries.UpdateJobHistoryDelayed(ctx, taskID)
		}
		return fmt.Errorf("%s: %w", what, ErrRetryLater)
	}

	scanIDs, err := h.recordScan(ctx, p, effectiveProfileType, benchmark)
	if err != nil {
		return retryOrGiveUp("record the scan", "The server could not record the scan, so it was not sent to the agent", err)
	}
	sent := false
	defer func() {
		if sent {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if err := h.compliance.RemoveRunningScans(cleanupCtx, scanIDs); err != nil {
			h.log.Warn("run_scan: could not remove the record of a scan that was not sent", "host_id", p.HostID, "error", err)
		}
	}()
	sending := time.Now()
	if err := sendConfirmedInTaskScope(ctx, h.registry, p.ApiID, p.Host, msg, taskSendTimeout); err != nil && !errors.Is(err, agentregistry.ErrNotConfirmed) {
		return retryOrGiveUp("send to agent", "Failed to communicate with agent after maximum retry attempts", err)
	}
	sent = true
	if err := h.compliance.KeepSentScans(context.WithoutCancel(ctx), scanIDs, sending); err != nil {
		h.log.Warn("run_scan: could not keep the record of the scan", "host_id", p.HostID, "error", err)
	}

	if cancelled() {
		h.log.Info("run_scan: cancelled after dispatch, recalling scan", "host_id", p.HostID)
		_ = sendJSONInTaskScope(h.registry, p.ApiID, p.Host, map[string]interface{}{"type": "compliance_scan_cancel"})
		if _, err := h.compliance.CancelActiveScans(ctx, p.HostID, h.integrationStatus.ComplianceScanCancelMessage(ctx, p.HostID)); err != nil {
			h.log.Warn("run_scan: could not record the cancel", "host_id", p.HostID, "error", err)
		}
	}

	if taskID != "" && d != nil {
		_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
	}
	h.log.Info("run_scan: triggered", "host_id", p.HostID)
	return nil
}

// InstallComplianceToolsHandler handles install_compliance_tools jobs.
type InstallComplianceToolsHandler struct {
	registry   *agentregistry.Registry
	db         *database.DB
	poolCache  *hostctx.PoolCache
	rdb        *redis.Client
	redisCache *hostctx.RedisCache
	log        *slog.Logger
}

// NewInstallComplianceToolsHandler creates an install_compliance_tools handler.
func NewInstallComplianceToolsHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, rdb *redis.Client, redisCache *hostctx.RedisCache, log *slog.Logger) *InstallComplianceToolsHandler {
	return &InstallComplianceToolsHandler{
		registry:   registry,
		db:         db,
		poolCache:  poolCache,
		rdb:        rdb,
		redisCache: redisCache,
		log:        log,
	}
}

// ProcessTask implements asynq.Handler.
func (h *InstallComplianceToolsHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p InstallComplianceToolsPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil {
		return err
	}

	// Resolve Redis from payload.Host when set; fall back to system rdb.
	rdb := h.rdb
	if h.redisCache != nil && p.Host != "" {
		if resolved, err := h.redisCache.GetOrCreate(ctx, p.Host); err == nil && resolved != nil {
			rdb = resolved
		}
	}
	taskID, _ := asynq.GetTaskID(ctx)
	retryCount, _ := asynq.GetRetryCount(ctx)
	attempt := int32(retryCount + 1)

	record := d != nil && taskID != ""
	if record && retryCount == 0 {
		host, err := d.Queries.GetHostByApiID(ctx, p.ApiID)
		var hostID *string
		if err == nil {
			hostID = &host.ID
		}
		_ = d.Queries.InsertJobHistory(ctx, db.InsertJobHistoryParams{
			ID:            uuid.New().String(),
			JobID:         taskID,
			QueueName:     QueueCompliance,
			JobName:       TypeInstallComplianceTools,
			HostID:        hostID,
			ApiID:         &p.ApiID,
			Status:        "active",
			AttemptNumber: attempt,
		})
	} else if record {
		_ = d.Queries.ResumeDelayedJobHistory(ctx, db.ResumeDelayedJobHistoryParams{JobID: taskID, AttemptNumber: attempt})
	}
	retryLater := func(msg string) error {
		if maxRetry, _ := asynq.GetMaxRetry(ctx); record && retryCount >= maxRetry {
			_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
		} else if record {
			_ = d.Queries.UpdateJobHistoryDelayed(ctx, taskID)
		}
		h.log.Info("install_compliance_tools: not sent", "host_id", p.HostID, "attempt", attempt, "reason", msg)
		return fmt.Errorf("%s: %w", msg, ErrRetryLater)
	}

	// CancelInstall sets this flag before it settles the history row, so read it only once the row exists.
	if rdb != nil {
		if cancelled, _ := rdb.Get(ctx, workerTenantKey(p.Host, complianceInstallCancelPrefix+taskID)).Result(); cancelled != "" {
			if record {
				msg := store.JobCancelledMessage
				_ = d.Queries.FailUnfinishedJobHistory(ctx, db.FailUnfinishedJobHistoryParams{JobID: taskID, ErrorMessage: &msg})
			}
			return nil
		}
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		return retryLater("Agent is not connected. Cannot run install.")
	}
	msg := map[string]interface{}{"type": "install_scanner", "job_id": taskID}
	if err := sendJSONInTaskScope(h.registry, p.ApiID, p.Host, msg); err != nil {
		h.log.Warn("install_compliance_tools: write failed", "host_id", p.HostID, "error", err)
		return retryLater("Failed to send install_scanner command to agent")
	}
	h.log.Info("install_compliance_tools: sent, the agent reports the outcome", "host_id", p.HostID)
	return nil
}

// InstallOutcome reads install_events and their job tag, never the status field,
// which the agent's availability report also writes and can predate this install.
func InstallOutcome(raw, jobID string) (finished bool, failure string) {
	var data struct {
		InstallJobID  string `json:"install_job_id"`
		InstallEvents []struct {
			Step    string `json:"step"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"install_events"`
	}
	if json.Unmarshal([]byte(raw), &data) != nil {
		return false, ""
	}
	if !InstallEventsMatchJob(data.InstallJobID, jobID) {
		return false, ""
	}
	firstFailure := ""
	for _, e := range data.InstallEvents {
		if e.Step == "complete" {
			switch e.Status {
			case "done":
				return true, ""
			case "failed":
				if firstFailure == "" {
					firstFailure = e.Message
				}
				if firstFailure == "" {
					firstFailure = "Agent reported error"
				}
				return true, firstFailure
			}
			continue
		}
		if e.Status == "failed" && e.Message != "" && firstFailure == "" {
			firstFailure = e.Message
		}
	}
	return false, ""
}

// InstallEventsMatchJob reports whether events tagged eventsJobID belong to jobID.
// Agents that predate job tagging send no ID, and their events are accepted.
func InstallEventsMatchJob(eventsJobID, jobID string) bool {
	return eventsJobID == "" || jobID == "" || eventsJobID == jobID
}

// ErrRetryLater marks an expected, retryable condition such as an offline agent.
var ErrRetryLater = errors.New("retry later")

func scanRetriesExhausted(ctx context.Context) bool {
	retried, _ := asynq.GetRetryCount(ctx)
	maxRetry, ok := asynq.GetMaxRetry(ctx)
	return !ok || retried >= maxRetry
}
