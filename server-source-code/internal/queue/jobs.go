package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/agentregistry"
	"github.com/PatchMon/PatchMon/server-source-code/internal/clientscope"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/db"
	"github.com/PatchMon/PatchMon/server-source-code/internal/logref"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/policy"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
)

const (
	TypeReportNow                = "report_now"
	TypeRefreshIntegrationStatus = "refresh_integration_status"
	TypeDockerInventoryRefresh   = "docker_inventory_refresh"
	TypeUpdateAgent              = "update_agent"
	TypeSessionCleanup           = "session-cleanup"
	TypeOrphanedRepoCleanup      = "orphaned-repo-cleanup"
	TypeOrphanedPkgCleanup       = "orphaned-package-cleanup"
	TypeDockerInvCleanup         = "docker-inventory-cleanup"
	TypeSystemStatistics         = "system-statistics"
	TypeVersionUpdateCheck       = "version-update-check"
	TypeComplianceScanCleanup    = "compliance-scan-cleanup"
	TypeSSGUpdateCheck           = "ssg-update-check"
	TypeRunScan                  = "run_scan"
	TypeInstallComplianceTools   = "install_compliance_tools"
	TypeSSGUpgrade               = "ssg_upgrade"
	TypeRunPatch                 = "run_patch"
	TypeScheduledReportsDispatch = "scheduled_reports_dispatch"
	TypeScheduledReportRun       = "scheduled_report_run"
	QueueAgentCommands           = "agent-commands"
	QueuePatching                = "patching"
	QueueCompliance              = "compliance"
	QueueHostStatus              = "host-status-monitor"
	QueueAlertCleanup            = "alert-cleanup"
	QueueSessionCleanup          = "session-cleanup"
	QueueOrphanedRepoCleanup     = "orphaned-repo-cleanup"
	QueueOrphanedPkgCleanup      = "orphaned-package-cleanup"
	QueueDockerInvCleanup        = "docker-inventory-cleanup"
	QueueSystemStatistics        = "system-statistics"
	QueueVersionUpdateCheck      = "version-update-check"
	QueueComplianceScanCleanup   = "compliance-scan-cleanup"
	QueueSSGUpdateCheck          = "ssg-update-check"
	QueueScheduledReports        = "scheduled-reports"
	TypeUpdateThresholdMonitor   = "update-threshold-monitor"
	QueueUpdateThresholdMonitor  = "update-threshold-monitor"
	TypePatchRunCleanup          = "patch-run-cleanup"
	QueuePatchRunCleanup         = "patch-run-cleanup"
	TypeMetricsSend              = "metrics-send"
	QueueMetricsSend             = "metrics-send"
	TypeAgentReportsCleanup      = "agent-reports-cleanup"
	QueueAgentReportsCleanup     = "agent-reports-cleanup"
	// TypePackageStatsRefresh runs `REFRESH MATERIALIZED VIEW CONCURRENTLY
	// mv_package_stats` so the Packages list page can render its per-package
	// counters via a sub-millisecond hash join instead of aggregating
	// host_packages on every request.
	TypePackageStatsRefresh  = "package-stats-refresh"
	QueuePackageStatsRefresh = "package-stats-refresh"
)

// RunScanPayload is the payload for run_scan job.
type RunScanPayload struct {
	HostID               string    `json:"hostId"`
	ApiID                string    `json:"api_id"`
	Host                 string    `json:"host,omitempty"`
	ProfileType          string    `json:"profile_type"`
	ProfileID            *string   `json:"profile_id,omitempty"`
	EnableRemediation    bool      `json:"enable_remediation"`
	FetchRemoteResources bool      `json:"fetch_remote_resources"`
	QueuedAt             time.Time `json:"queued_at,omitempty"`
	APICredentialID      *string   `json:"api_credential_id,omitempty"`
	APICredentialName    *string   `json:"api_credential_name,omitempty"`
}

// RunScanTaskID is the fixed task ID that deduplicates a host's scans.
func RunScanTaskID(hostID string) string { return "compliance-scan-" + hostID }

// NewRunScanTask creates a run_scan task. Use TaskID for deduplication: compliance-scan-{hostId}.
func NewRunScanTask(p RunScanPayload) (*asynq.Task, error) {
	if p.QueuedAt.IsZero() {
		p.QueuedAt = time.Now().UTC()
	}
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	opts := []asynq.Option{
		asynq.Queue(QueueCompliance),
		asynq.MaxRetry(maxScanRequeueAttempts),
		asynq.TaskID(RunScanTaskID(p.HostID)),
	}
	return asynq.NewTask(TypeRunScan, payload, opts...), nil
}

// InstallComplianceToolsPayload is the payload for install_compliance_tools job.
type InstallComplianceToolsPayload struct {
	HostID string `json:"hostId"`
	ApiID  string `json:"api_id"`
	Host   string `json:"host,omitempty"`
}

// NewInstallComplianceToolsTask creates an install_compliance_tools task.
func NewInstallComplianceToolsTask(hostID, apiID, host string) (*asynq.Task, error) {
	payload, err := json.Marshal(InstallComplianceToolsPayload{HostID: hostID, ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeInstallComplianceTools, payload, asynq.Queue(QueueCompliance), asynq.MaxRetry(2), asynq.Retention(time.Hour)), nil
}

// SSGUpgradePayload is the payload for per-host ssg_upgrade jobs.
type SSGUpgradePayload struct {
	HostID     string `json:"hostId"`
	ApiID      string `json:"api_id"`
	Host       string `json:"host,omitempty"`
	SSGVersion string `json:"ssg_version"`
}

// NewSSGUpgradeTask creates an ssg_upgrade task for a single host.
func NewSSGUpgradeTask(p SSGUpgradePayload) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSSGUpgrade, payload,
		asynq.Queue(QueueCompliance),
		asynq.MaxRetry(3),
		asynq.Unique(SSGUpgradeUniqueTTL),
	), nil
}

// SSGUpgradeUniqueTTL must stay a Unique TTL, not a TaskID: an archived task keeps its ID for the 90-day archive retention.
const SSGUpgradeUniqueTTL = 15 * time.Minute

// ReconnectUniqueTTL deduplicates reconnect nudges for a host while one is still waiting to run.
const ReconnectUniqueTTL = 15 * time.Minute

// SSGUpdateCheckPayload scopes an ssg-update-check to one context and, optionally, one host.
type SSGUpdateCheckPayload struct {
	Host   string `json:"host,omitempty"`
	HostID string `json:"host_id,omitempty"`
}

// NewHostSSGUpdateCheckTask checks one reconnecting host's SSG content against the server's.
func NewHostSSGUpdateCheckTask(host, hostID string, delay time.Duration) (*asynq.Task, error) {
	payload, err := json.Marshal(SSGUpdateCheckPayload{Host: host, HostID: hostID})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSSGUpdateCheck, payload,
		asynq.Queue(QueueCompliance),
		asynq.MaxRetry(1),
		asynq.Unique(ReconnectUniqueTTL),
		asynq.ProcessIn(delay),
	), nil
}

// RunPatchPayload is the payload for run_patch job.
type RunPatchPayload struct {
	HostID       string   `json:"hostId"`
	Host         string   `json:"host,omitempty"` // context host (e.g. iby1.dev.local) for per-context DB resolution
	ApiID        string   `json:"api_id"`
	PatchRunID   string   `json:"patch_run_id"`
	PatchType    string   `json:"patch_type"`
	PackageName  *string  `json:"package_name,omitempty"`
	PackageNames []string `json:"package_names,omitempty"`
	DryRun       bool     `json:"dry_run,omitempty"`
	// PolicyBatch marks a run in a host policy's batch; only those back off while the batch is full.
	PolicyBatch bool `json:"policy_batch,omitempty"`
	// BatchHolds counts how often the run has waited for a slot in its batch, for the back-off.
	BatchHolds int `json:"batch_holds,omitempty"`
	// CoordHolds and CoordSince (Unix seconds) track how long coordination rules have held the run.
	CoordHolds int   `json:"coord_holds,omitempty"`
	CoordSince int64 `json:"coord_since,omitempty"`
	// NodeBusySince (Unix seconds) is when the run began to wait for its hypervisor.
	NodeBusySince int64 `json:"node_busy_since,omitempty"`
}

// NewRunPatchTask creates a run_patch task.
func NewRunPatchTask(p RunPatchPayload) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	opts := []asynq.Option{
		asynq.Queue(QueuePatching),
		asynq.MaxRetry(10),
		asynq.TaskID("patch-run-" + p.PatchRunID),
	}
	return asynq.NewTask(TypeRunPatch, payload, opts...), nil
}

// RunPatchRetryTaskIDs are the retry task IDs a run can have, so the delete handler can cancel them.
// Two alternate because a running task cannot enqueue a task with its own ID.
func RunPatchRetryTaskIDs(patchRunID string) [2]string {
	base := "patch-run-" + patchRunID + "-retry"
	return [2]string{base, base + "-2"}
}

// NextRunPatchRetryTaskID picks the retry ID that is not the task currently running.
func NextRunPatchRetryTaskID(patchRunID, currentTaskID string) string {
	ids := RunPatchRetryTaskIDs(patchRunID)
	if currentTaskID == ids[0] {
		return ids[1]
	}
	return ids[0]
}

// NewRunPatchRetryTask creates a run_patch task with a custom task ID so that
// re-queuing an offline run does not collide with the still-active original task.
func NewRunPatchRetryTask(p RunPatchPayload, taskID string) (*asynq.Task, error) {
	payload, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	opts := []asynq.Option{
		asynq.Queue(QueuePatching),
		asynq.MaxRetry(10),
		asynq.TaskID(taskID),
	}
	return asynq.NewTask(TypeRunPatch, payload, opts...), nil
}

// NewUpdateThresholdMonitorTask creates an update-threshold-monitor task.
func NewUpdateThresholdMonitorTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeUpdateThresholdMonitor, payload, asynq.Queue(QueueUpdateThresholdMonitor), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// ReportNowPayload is the payload for report_now job.
type ReportNowPayload struct {
	ApiID string `json:"api_id"`
	Host  string `json:"host,omitempty"`
	// Set by the reconnect catch-up, never by an operator-triggered fetch.
	OnlyIfOverdue bool `json:"only_if_overdue,omitempty"`
}

// waitingUniqueTTL drops a second copy of a job that is still waiting or running.
const waitingUniqueTTL = 5 * time.Minute

// NewReportNowTask creates a report_now task. Enqueue returns asynq.ErrDuplicateTask while one is waiting for the agent.
func NewReportNowTask(apiID, host string) (*asynq.Task, error) {
	payload, err := json.Marshal(ReportNowPayload{ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeReportNow, payload, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(3), asynq.Unique(waitingUniqueTTL)), nil
}

const CatchUpUniqueTTL = 5 * time.Minute

// NewCatchUpReportTask creates a report_now task for a reconnecting host whose
// report cadence has lapsed.
//
// Must stay asynq.Unique, not asynq.TaskID: an archived task keeps its task key,
// so a TaskID would block this host's catch-ups for the 90-day archive retention.
func NewCatchUpReportTask(apiID, host string, delay time.Duration) (*asynq.Task, error) {
	payload, err := json.Marshal(ReportNowPayload{ApiID: apiID, Host: host, OnlyIfOverdue: true})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeReportNow, payload,
		asynq.Queue(QueueAgentCommands),
		asynq.MaxRetry(1),
		asynq.Unique(CatchUpUniqueTTL),
		asynq.ProcessIn(delay),
	), nil
}

const refreshStatusUniqueTTL = 5 * time.Minute

// NewRefreshIntegrationStatusTask creates a refresh_integration_status task.
// Unique drops rapid successive requests for the same agent.
func NewRefreshIntegrationStatusTask(apiID, host string) (*asynq.Task, error) {
	payload, err := json.Marshal(ReportNowPayload{ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeRefreshIntegrationStatus, payload,
		asynq.Queue(QueueAgentCommands),
		asynq.MaxRetry(2),
		asynq.Unique(refreshStatusUniqueTTL),
	), nil
}

// NewDockerInventoryRefreshTask creates a docker_inventory_refresh task.
func NewDockerInventoryRefreshTask(apiID, host string) (*asynq.Task, error) {
	payload, err := json.Marshal(ReportNowPayload{ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeDockerInventoryRefresh, payload, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(2)), nil
}

// UpdateAgentPayload is the payload for update_agent job.
type UpdateAgentPayload struct {
	ApiID          string `json:"api_id"`
	Host           string `json:"host,omitempty"`
	BypassSettings bool   `json:"bypass_settings"`
}

// NewUpdateAgentTask creates an update_agent task.
func NewUpdateAgentTask(apiID, host string, bypassSettings bool) (*asynq.Task, error) {
	payload, err := json.Marshal(UpdateAgentPayload{ApiID: apiID, Host: host, BypassSettings: bypassSettings})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeUpdateAgent, payload, asynq.Queue(QueueAgentCommands), asynq.MaxRetry(3)), nil
}

// NewReconnectAgentUpdateTask offers the bundled agent to a reconnecting host that runs an older one, subject to the
// server and host auto-update settings.
func NewReconnectAgentUpdateTask(apiID, host string, delay time.Duration) (*asynq.Task, error) {
	payload, err := json.Marshal(UpdateAgentPayload{ApiID: apiID, Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeUpdateAgent, payload,
		asynq.Queue(QueueAgentCommands),
		asynq.MaxRetry(1),
		asynq.Unique(ReconnectUniqueTTL),
		asynq.ProcessIn(delay),
	), nil
}

// AutomationRetention keeps completed automation tasks in Redis for 7 days for dashboard visibility.
const AutomationRetention = 168 * time.Hour // 7 days

// AutomationPayload is the payload for automation jobs that need host resolution.
type AutomationPayload struct {
	Host string `json:"host,omitempty"`
}

// OrphanedPkgCleanupPayload is the payload for orphaned-package-cleanup job.
type OrphanedPkgCleanupPayload struct {
	Host string `json:"host,omitempty"`
}

// NewOrphanedRepoCleanupTask creates an orphaned-repo-cleanup task.
func NewOrphanedRepoCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeOrphanedRepoCleanup, payload, asynq.Queue(QueueOrphanedRepoCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewOrphanedPkgCleanupTask creates an orphaned-package-cleanup task.
func NewOrphanedPkgCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(OrphanedPkgCleanupPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeOrphanedPkgCleanup, payload, asynq.Queue(QueueOrphanedPkgCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewDockerInvCleanupTask creates a docker-inventory-cleanup task.
func NewDockerInvCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeDockerInvCleanup, payload, asynq.Queue(QueueDockerInvCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewSystemStatisticsTask creates a system-statistics task.
func NewSystemStatisticsTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSystemStatistics, payload, asynq.Queue(QueueSystemStatistics), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewVersionUpdateCheckTask creates a version-update-check task.
func NewVersionUpdateCheckTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeVersionUpdateCheck, payload, asynq.Queue(QueueVersionUpdateCheck), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewComplianceScanCleanupTask creates a compliance-scan-cleanup task.
func NewComplianceScanCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeComplianceScanCleanup, payload, asynq.Queue(QueueComplianceScanCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewPatchRunCleanupTask creates a patch-run-cleanup task.
func NewPatchRunCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypePatchRunCleanup, payload, asynq.Queue(QueuePatchRunCleanup), asynq.MaxRetry(2), asynq.Unique(waitingUniqueTTL), asynq.Retention(AutomationRetention)), nil
}

// NewAgentReportsCleanupTask creates an agent-reports-cleanup task. Mirrors
// the patch-run-cleanup pattern: the schedule fires the empty-payload variant
// (sweeps all contexts), automation page can fire a per-context variant.
func NewAgentReportsCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeAgentReportsCleanup, payload, asynq.Queue(QueueAgentReportsCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewSSGUpdateCheckTask creates an ssg-update-check task (manual trigger from automation page).
func NewSSGUpdateCheckTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSSGUpdateCheck, payload, asynq.Queue(QueueSSGUpdateCheck), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewSessionCleanupTask creates a session-cleanup task.
func NewSessionCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeSessionCleanup, payload, asynq.Queue(QueueSessionCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewAlertCleanupTask creates an alert-cleanup task.
func NewAlertCleanupTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeAlertCleanup, payload, asynq.Queue(QueueAlertCleanup), asynq.MaxRetry(2), asynq.Retention(AutomationRetention)), nil
}

// NewHostStatusMonitorTask creates a host-status-monitor task.
func NewHostStatusMonitorTask(host string) (*asynq.Task, error) {
	payload, err := json.Marshal(AutomationPayload{Host: host})
	if err != nil {
		return nil, err
	}
	return asynq.NewTask(TypeHostStatusMonitor, payload, asynq.Queue(QueueHostStatus), asynq.MaxRetry(2), asynq.Unique(waitingUniqueTTL), asynq.Retention(AutomationRetention)), nil
}

// Fails open: an unreadable row sends the report rather than dropping it.
// Returns the host ID so the caller need not read the row again.
func hostStillOverdue(ctx context.Context, d *database.DB, apiID string) (bool, string) {
	host, err := d.Queries.GetHostByApiID(ctx, apiID)
	if err != nil {
		return true, ""
	}
	if host.Status != store.StatusActive || !host.LastUpdate.Valid {
		return false, host.ID
	}
	cutoff := store.OverdueCutoff(time.Now(), store.ResolveUpdateIntervalMinutes(ctx, d))
	return host.LastUpdate.Time.Before(cutoff), host.ID
}

// ReportNowHandler handles report_now jobs.
type ReportNowHandler struct {
	registry  *agentregistry.Registry
	db        *database.DB
	poolCache *hostctx.PoolCache
	log       *slog.Logger
}

// NewReportNowHandler creates a report_now handler.
func NewReportNowHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *ReportNowHandler {
	return &ReportNowHandler{registry: registry, db: db, poolCache: poolCache, log: log}
}

// ProcessTask implements asynq.Handler.
func (h *ReportNowHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p ReportNowPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil {
		return err
	}

	// The host may have reported during the catch-up's jitter delay.
	knownHostID := ""
	if p.OnlyIfOverdue && d != nil {
		overdue, id := hostStillOverdue(ctx, d, p.ApiID)
		if !overdue {
			h.log.Debug("report_now: host reported since catch-up was queued, dropping", "host_id", id)
			return nil
		}
		knownHostID = id
	}

	taskID, _ := asynq.GetTaskID(ctx)
	retryCount, _ := asynq.GetRetryCount(ctx)
	attempt := int32(retryCount + 1)
	log := h.log.With(logref.AgentKey, logref.Agent(p.ApiID))

	if knownHostID != "" {
		log = h.log.With("host_id", knownHostID)
	}

	// Log to job_history on first attempt so it persists in Agent Queue tab (like BullMQ)
	if d != nil && taskID != "" && retryCount == 0 {
		var hostID *string
		if knownHostID != "" {
			hostID = &knownHostID
		} else if host, err := d.Queries.GetHostByApiID(ctx, p.ApiID); err == nil {
			hostID = &host.ID
			log = h.log.With("host_id", host.ID)
		}
		apiIDPtr := &p.ApiID
		_ = d.Queries.InsertJobHistory(ctx, db.InsertJobHistoryParams{
			ID:            uuid.New().String(),
			JobID:         taskID,
			QueueName:     QueueAgentCommands,
			JobName:       TypeReportNow,
			HostID:        hostID,
			ApiID:         apiIDPtr,
			Status:        "active",
			AttemptNumber: attempt,
		})
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		log.Warn("report_now: agent not connected")
		if taskID != "" && d != nil {
			msg := "Agent not connected"
			_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
		}
		return nil // Don't retry - agent may connect later, user can retry
	}
	msg := []byte(`{"type":"report_now"}`)
	if err := sendMessageInTaskScope(h.registry, p.ApiID, p.Host, websocket.TextMessage, msg); err != nil {
		log.Warn("report_now: write failed", "error", err)
		return sendFailed(ctx, d, taskID, err)
	}

	if taskID != "" && d != nil {
		_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
	}
	log.Info("report_now sent")
	return nil
}

// sendFailed ends the job of an agent that stopped reading, as for one that is not connected; any other failed send is retried.
func sendFailed(ctx context.Context, d *database.DB, taskID string, err error) error {
	if !agentregistry.IsSendTimeout(err) {
		return err
	}
	if taskID != "" && d != nil {
		msg := agentStalledMessage
		_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
	}
	return nil
}

// sendAgentCommand is a helper that sends a JSON command to the agent and updates job_history.
func sendAgentCommand(ctx context.Context, h *ReportNowHandler, p ReportNowPayload, msgType, taskID string, retryCount int) error {
	taskIDVal, _ := asynq.GetTaskID(ctx)
	if taskID == "" {
		taskID = taskIDVal
	}
	attempt := int32(retryCount + 1)
	log := h.log.With(logref.AgentKey, logref.Agent(p.ApiID))
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil {
		return err
	}

	if d != nil && taskID != "" && retryCount == 0 {
		host, err := d.Queries.GetHostByApiID(ctx, p.ApiID)
		var hostID *string
		if err == nil {
			hostID = &host.ID
			log = h.log.With("host_id", host.ID)
		}
		apiIDPtr := &p.ApiID
		_ = d.Queries.InsertJobHistory(ctx, db.InsertJobHistoryParams{
			ID:            uuid.New().String(),
			JobID:         taskID,
			QueueName:     QueueAgentCommands,
			JobName:       msgType,
			HostID:        hostID,
			ApiID:         apiIDPtr,
			Status:        "active",
			AttemptNumber: attempt,
		})
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		log.Warn(msgType + ": agent not connected")
		if taskID != "" && d != nil {
			msg := "Agent not connected"
			_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
		}
		return nil
	}
	msg := []byte(`{"type":"` + msgType + `"}`)
	if err := sendMessageInTaskScope(h.registry, p.ApiID, p.Host, websocket.TextMessage, msg); err != nil {
		log.Warn(msgType+": write failed", "error", err)
		return sendFailed(ctx, d, taskID, err)
	}

	if taskID != "" && d != nil {
		_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
	}
	log.Info(msgType + " sent")
	return nil
}

// RefreshIntegrationStatusHandler handles refresh_integration_status jobs.
type RefreshIntegrationStatusHandler struct {
	*ReportNowHandler
}

// NewRefreshIntegrationStatusHandler creates a refresh_integration_status handler.
func NewRefreshIntegrationStatusHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *RefreshIntegrationStatusHandler {
	return &RefreshIntegrationStatusHandler{ReportNowHandler: NewReportNowHandler(registry, db, poolCache, log)}
}

// ProcessTask implements asynq.Handler.
func (h *RefreshIntegrationStatusHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p ReportNowPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	retryCount, _ := asynq.GetRetryCount(ctx)
	return sendAgentCommand(ctx, h.ReportNowHandler, p, TypeRefreshIntegrationStatus, "", retryCount)
}

// DockerInventoryRefreshHandler handles docker_inventory_refresh jobs.
type DockerInventoryRefreshHandler struct {
	*ReportNowHandler
}

// NewDockerInventoryRefreshHandler creates a docker_inventory_refresh handler.
func NewDockerInventoryRefreshHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *DockerInventoryRefreshHandler {
	return &DockerInventoryRefreshHandler{ReportNowHandler: NewReportNowHandler(registry, db, poolCache, log)}
}

// ProcessTask implements asynq.Handler.
func (h *DockerInventoryRefreshHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p ReportNowPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	retryCount, _ := asynq.GetRetryCount(ctx)
	return sendAgentCommand(ctx, h.ReportNowHandler, p, TypeDockerInventoryRefresh, "", retryCount)
}

// UpdateAgentHandler handles update_agent jobs.
type UpdateAgentHandler struct {
	registry       *agentregistry.Registry
	db             *database.DB
	poolCache      *hostctx.PoolCache
	bundledVersion func(ctx context.Context, osName string) string
	log            *slog.Logger
}

// NewUpdateAgentHandler creates an update_agent handler.
func NewUpdateAgentHandler(registry *agentregistry.Registry, db *database.DB, poolCache *hostctx.PoolCache, log *slog.Logger) *UpdateAgentHandler {
	return &UpdateAgentHandler{registry: registry, db: db, poolCache: poolCache, bundledVersion: util.BundledAgentVersion, log: log}
}

// AgentBehind reports whether an active host runs an agent older than bundled. An unknown version on either side is
// never behind, and a newer agent is never offered an older bundle.
func AgentBehind(status string, agentVersion *string, bundled string) bool {
	if status != store.StatusActive || agentVersion == nil || bundled == "" {
		return false
	}
	current := strings.TrimPrefix(strings.TrimSpace(*agentVersion), "v")
	return current != "" && util.CompareVersions(strings.TrimPrefix(bundled, "v"), current) > 0
}

type hostByAPIID interface {
	GetHostByApiID(ctx context.Context, apiID string) (db.Host, error)
}

// agentOfferStale is true when the host no longer runs an agent older than what this server bundles: it updated
// after the offer was queued, or the server was downgraded since.
func agentOfferStale(ctx context.Context, q hostByAPIID, apiID string, bundledVersion func(context.Context, string) string) (bool, db.Host, string, error) {
	host, err := q.GetHostByApiID(ctx, apiID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, db.Host{}, "", nil
	}
	if err != nil {
		return false, db.Host{}, "", err
	}
	bundled := bundledVersion(ctx, util.InferHostOS(host.ExpectedPlatform, host.OsType))
	return !AgentBehind(host.Status, host.AgentVersion, bundled), host, bundled, nil
}

// ProcessTask implements asynq.Handler.
func (h *UpdateAgentHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p UpdateAgentPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}
	ctx, d, err := resolveDBForHost(ctx, p.Host, h.db, h.poolCache)
	if err != nil {
		return err
	}

	taskID, _ := asynq.GetTaskID(ctx)
	retryCount, _ := asynq.GetRetryCount(ctx)
	attempt := int32(retryCount + 1)
	log := h.log.With(logref.AgentKey, logref.Agent(p.ApiID))

	if !p.BypassSettings && d != nil {
		stale, host, bundled, err := agentOfferStale(ctx, d.Queries, p.ApiID, h.bundledVersion)
		if err != nil {
			return err
		}
		if stale {
			current := ""
			if host.AgentVersion != nil {
				current = *host.AgentVersion
			}
			if taskID != "" && retryCount > 0 {
				msg := "Agent is already up to date"
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
			}
			h.log.Info("update_agent: dropped, agent is not behind the bundled version", "host_id", host.ID, "agent_version", current, "bundled_version", bundled)
			return nil
		}
	}

	if d != nil && taskID != "" && retryCount == 0 {
		host, err := d.Queries.GetHostByApiID(ctx, p.ApiID)
		var hostID *string
		if err == nil {
			hostID = &host.ID
			log = h.log.With("host_id", host.ID)
		}
		apiIDPtr := &p.ApiID
		_ = d.Queries.InsertJobHistory(ctx, db.InsertJobHistoryParams{
			ID:            uuid.New().String(),
			JobID:         taskID,
			QueueName:     QueueAgentCommands,
			JobName:       TypeUpdateAgent,
			HostID:        hostID,
			ApiID:         apiIDPtr,
			Status:        "active",
			AttemptNumber: attempt,
		})
	}

	if !p.BypassSettings {
		settings, err := d.Queries.GetFirstSettings(ctx)
		if err != nil || !settings.AutoUpdate {
			msg := "Auto-update is disabled in server settings"
			if taskID != "" && d != nil {
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
			}
			log.Info("update_agent: skipped", "reason", msg)
			return nil
		}
		host, err := d.Queries.GetHostByApiID(ctx, p.ApiID)
		if err != nil {
			msg := "Host not found"
			if taskID != "" && d != nil {
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
			}
			return nil
		}
		log = h.log.With("host_id", host.ID)
		if !host.AutoUpdate {
			msg := "Auto-update is disabled for this host"
			if taskID != "" && d != nil {
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
			}
			log.Info("update_agent: skipped", "reason", msg)
			return nil
		}
	}

	if d != nil {
		patching, err := hostIsPatching(ctx, d.Queries, p.ApiID)
		if err != nil {
			return err
		}
		if patching {
			msg := store.PatchRunInProgressMessage
			if taskID != "" {
				_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
			}
			log.Info("update_agent: skipped, patch run in progress")
			return nil
		}
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		log.Warn("update_agent: agent not connected")
		if taskID != "" && d != nil {
			msg := "Agent not connected"
			_ = d.Queries.UpdateJobHistoryFailed(ctx, db.UpdateJobHistoryFailedParams{JobID: taskID, ErrorMessage: &msg})
		}
		return nil
	}
	msg := []byte(`{"type":"update_agent"}`)
	if err := sendMessageInTaskScope(h.registry, p.ApiID, p.Host, websocket.TextMessage, msg); err != nil {
		log.Warn("update_agent: write failed", "error", err)
		return sendFailed(ctx, d, taskID, err)
	}

	if taskID != "" && d != nil {
		_ = d.Queries.UpdateJobHistoryCompleted(ctx, taskID)
	}
	log.Info("update_agent sent")
	return nil
}

// RunPatchHandler handles run_patch jobs.
type RunPatchHandler struct {
	registry    *agentregistry.Registry
	patchRuns   *store.PatchRunsStore
	poolCache   *hostctx.PoolCache
	queueClient *asynq.Client
	log         *slog.Logger
	guard       PatchGuardFunc
	closed      ClosedWindowFunc
	emit        *notifications.Emitter
	defaultDB   *database.DB
}

// WithDefaultDB is the database a task without a context host belongs to, for its notifications.
func (h *RunPatchHandler) WithDefaultDB(d *database.DB) *RunPatchHandler {
	h.defaultDB = d
	return h
}

// WithEmitter sends patch_run_failed for runs whose maintenance window closes before they start.
func (h *RunPatchHandler) WithEmitter(e *notifications.Emitter) *RunPatchHandler {
	h.emit = e
	return h
}

// windowClosed times the run out when its dispatch deadline has passed and it has not started, and
// reports whether it did; the caller then drops the task.
func (h *RunPatchHandler) windowClosed(ctx context.Context, p RunPatchPayload) (bool, error) {
	if h.patchRuns == nil {
		return false, nil
	}
	row, err := h.patchRuns.CloseWindow(ctx, p.PatchRunID)
	if err != nil || row == nil {
		return false, err
	}
	h.log.Info("run_patch: maintenance window closed before the run started", "patch_run_id", p.PatchRunID, "host_id", row.HostID)
	d := hostctx.DBFromContext(ctx)
	if d == nil {
		d = h.defaultDB
	}
	EmitPatchRunWindowClosed(ctx, h.emit, d, p.Host, row.ID, row.HostID, row.HostName, row.PolicyName)
	return true, nil
}

// manualTrigger cancels a run its policy queued and nobody approved when the host's trigger is Manual by
// now, and reports whether it did; the caller then drops the task.
func (h *RunPatchHandler) manualTrigger(ctx context.Context, p RunPatchPayload) (bool, error) {
	d := hostctx.DBFromContext(ctx)
	if d == nil {
		d = h.defaultDB
	}
	if h.patchRuns == nil || d == nil || p.DryRun {
		return false, nil
	}
	if own, err := h.patchRuns.UnapprovedPolicyRun(ctx, p.PatchRunID); err != nil || !own {
		return false, err
	}
	trigger, err := policy.TriggerFor(ctx, d.Queries, p.HostID)
	if err != nil || trigger != "manual" {
		return false, err
	}
	cancelled, err := h.patchRuns.CancelUnapprovedPolicyRun(ctx, p.PatchRunID)
	if cancelled {
		h.log.Info("run_patch: the host's trigger is Manual now, cancelled its policy's run", "patch_run_id", p.PatchRunID, "host_id", p.HostID)
	}
	return cancelled, err
}

// PatchGuardFunc returns why the licence refuses a patch run on hostID now, or "" to allow it; ctx carries the context's database.
type PatchGuardFunc func(ctx context.Context, hostID string) string

// ClosedWindowFunc returns why a client user's run or reboot may not go to hostID now, or "". delay is how long the
// host waits after it; ctx carries the context's database.
type ClosedWindowFunc func(ctx context.Context, hostID string, delay time.Duration) (string, error)

// WithClosedWindow holds the runs of client users to the host's maintenance window.
func (h *RunPatchHandler) WithClosedWindow(f ClosedWindowFunc) *RunPatchHandler {
	h.closed = f
	return h
}

// outsideWindow asks closed for the host that a client user's waiting run or reboot has to keep to the window of.
func outsideWindow(ctx context.Context, closed ClosedWindowFunc, query clientscope.QueryRow, runID, rebootID string, delay time.Duration) (string, error) {
	hook := clientscope.Installed()
	if hook == nil || closed == nil {
		return "", nil
	}
	hostID, err := hook.HeldToWindow(ctx, query, runID, rebootID)
	if err != nil || hostID == "" {
		return "", err
	}
	return closed(ctx, hostID, delay)
}

// clientRefused cancels a run that a client user may no longer start, or whose maintenance window is closed for them, and
// reports whether it did.
func (h *RunPatchHandler) clientRefused(ctx context.Context, runID string) (bool, error) {
	hook := clientscope.Installed()
	if hook == nil {
		return false, nil
	}
	reason, err := hook.RunRefusal(ctx, h.patchRuns.QueryRow(ctx), runID)
	if err == nil && reason == "" {
		reason, err = outsideWindow(ctx, h.closed, h.patchRuns.QueryRow(ctx), runID, "", 0)
	}
	if err != nil || reason == "" {
		return false, err
	}
	if _, err := h.patchRuns.Cancel(ctx, runID, reason); err != nil {
		return false, err
	}
	h.log.Info("run_patch: the client user who asked for it may not do this now", "patch_run_id", runID)
	return true, nil
}

// credentialClosed cancels a run whose API credential was disabled or deleted, and reports whether it did.
func (h *RunPatchHandler) credentialClosed(ctx context.Context, runID string) (bool, error) {
	cancelled, err := h.patchRuns.CancelOfClosedCredential(ctx, runID)
	if err != nil {
		return false, fmt.Errorf("check the run's API credential: %w", err)
	}
	if cancelled {
		h.log.Info("run_patch: the run's API credential was disabled or deleted", "patch_run_id", runID)
	}
	return cancelled, nil
}

// WithGuard checks every run against the licence before it is activated or sent.
func (h *RunPatchHandler) WithGuard(g PatchGuardFunc) *RunPatchHandler {
	h.guard = g
	return h
}

// NewRunPatchHandler creates a run_patch handler.
func NewRunPatchHandler(registry *agentregistry.Registry, patchRuns *store.PatchRunsStore, poolCache *hostctx.PoolCache, queueClient *asynq.Client, log *slog.Logger) *RunPatchHandler {
	return &RunPatchHandler{registry: registry, patchRuns: patchRuns, poolCache: poolCache, queueClient: queueClient, log: log}
}

const scheduledRunSkippedReason = "Skipped: another patch run was in progress on this host when the scheduled window arrived"

type scheduledRunStore interface {
	GetByID(ctx context.Context, id string) (*db.GetPatchRunByIDRow, error)
	ActivateScheduledRun(ctx context.Context, id string) (bool, error)
	SkipScheduledRun(ctx context.Context, id, reason string) error
}

// activateIfScheduled turns a scheduled run whose window has arrived into an
// active one. It reports false when the task must not be dispatched.
func activateIfScheduled(ctx context.Context, runs scheduledRunStore, log *slog.Logger, p RunPatchPayload) (bool, error) {
	run, err := runs.GetByID(ctx, p.PatchRunID)
	if err != nil {
		return false, err
	}
	if run == nil || run.Status != "scheduled" {
		return true, nil
	}
	activated, err := runs.ActivateScheduledRun(ctx, p.PatchRunID)
	if errors.Is(err, store.ErrHostHasActivePatchRun) {
		if skipErr := runs.SkipScheduledRun(ctx, p.PatchRunID, scheduledRunSkippedReason); skipErr != nil {
			return false, skipErr
		}
		log.Info("run_patch: host busy when scheduled window arrived, skipped run", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !activated {
		log.Info("run_patch: scheduled run changed before activation, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
	}
	return activated, nil
}

// ProcessTask implements asynq.Handler.
func (h *RunPatchHandler) ProcessTask(ctx context.Context, t *asynq.Task) error {
	var p RunPatchPayload
	if err := json.Unmarshal(t.Payload(), &p); err != nil {
		return err
	}

	hctx, rd, err := resolveDBForHost(ctx, p.Host, nil, h.poolCache)
	if err != nil {
		return err
	}
	if rd != nil {
		ctx = hostctx.WithDB(hctx, rd)
	}

	if h.guard != nil {
		if reason := h.guard(ctx, p.HostID); reason != "" {
			if _, err := h.patchRuns.Cancel(ctx, p.PatchRunID, reason); err != nil {
				return err
			}
			h.log.Info("run_patch: refused by the licence", "patch_run_id", p.PatchRunID, "reason", reason)
			return nil
		}
	}

	if refused, err := h.clientRefused(ctx, p.PatchRunID); err != nil || refused {
		return err
	}

	if cancelled, err := h.credentialClosed(ctx, p.PatchRunID); err != nil || cancelled {
		return err
	}

	if closed, err := h.windowClosed(ctx, p); err != nil || closed {
		return err
	}

	if cancelled, err := h.manualTrigger(ctx, p); err != nil || cancelled {
		return err
	}

	proceed, err := activateIfScheduled(ctx, h.patchRuns, h.log, p)
	if err != nil || !proceed {
		return err
	}

	if !agentInTaskScope(h.registry, p.ApiID, p.Host) {
		// Check if the patch run still exists in the DB (user may have deleted it).
		run, runErr := h.patchRuns.GetByID(ctx, p.PatchRunID)
		if runErr != nil || run == nil {
			h.log.Info("run_patch: patch run deleted or not found, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
			return nil
		}

		// Keep the correct status: pending_validation for dry runs, queued for real runs.
		status := "queued"
		if p.DryRun {
			status = "pending_validation"
		}

		// If status has changed (e.g. cancelled, completed), don't re-queue.
		if run.Status != status && run.Status != "queued" && run.Status != "pending_validation" {
			h.log.Info("run_patch: run status changed, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID, "status", run.Status)
			return nil
		}

		if closed, err := h.windowClosed(ctx, p); err != nil || closed {
			return err
		}
		requeued, err := h.patchRuns.Requeue(ctx, p.PatchRunID, status)
		if err != nil {
			return err
		}
		if !requeued {
			h.log.Info("run_patch: run status changed, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
			return nil
		}

		return h.waitForAgent(ctx, p)
	}

	run, err := h.patchRuns.GetByID(ctx, p.PatchRunID)
	if err != nil {
		return err
	}
	if run == nil || (run.Status != "queued" && run.Status != "pending_validation") {
		status := ""
		if run != nil {
			status = run.Status
		}
		h.log.Info("run_patch: run no longer awaiting dispatch, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID, "status", status)
		return nil
	}
	// Covers runs queued before the API refused them.
	if store.RefusesSelectedPatch(run.HostPackageManager, run.PatchType) {
		if err := h.patchRuns.FailRun(ctx, p.PatchRunID, store.PacmanSelectedPatchUnsupported); err != nil {
			return err
		}
		h.log.Warn("run_patch: selected patching refused on a pacman host, marked failed", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
		return nil
	}

	m, err := h.prepare(ctx, p, run)
	if err != nil || m == nil {
		return err
	}
	withActions := len(run.Actions) > 0 && !run.DryRun
	if !withActions && !run.DryRun {
		if stuck, err := h.patchRuns.GuestIsStuck(ctx, run.HostID); err != nil {
			return err
		} else if stuck {
			h.log.Warn("run_patch: a snapshot may have left the host stuck, marked failed", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
			return h.patchRuns.FailRun(ctx, p.PatchRunID, stuckHostMessage)
		}
	}
	lock := []string{run.HostID}
	nodeID := ""
	if withActions {
		if nodeID, err = h.patchRuns.LinkedNode(ctx, run.HostID); err != nil {
			return err
		}
		if nodeID != "" {
			lock = append(lock, nodeID)
		}
		if p.NodeBusySince > 0 && time.Since(time.Unix(p.NodeBusySince, 0)) >= nodeBusyWait {
			nodeID = ""
		}
	}
	var held string
	var hold *store.CoordinationHold
	claimed := false
	due := run.CreatedAt.Time
	if run.ScheduledAt.Valid {
		due = run.ScheduledAt.Time
	}
	err = h.patchRuns.DisruptHosts(ctx, lock, func(tx store.DisruptionTx) error {
		ok, why, coord, err := canDisrupt(ctx, tx, disruption{hostID: run.HostID, kind: DisruptPatch, batchID: run.BatchID, dueAt: due, dryRun: run.DryRun, nodeID: nodeID})
		if err != nil || !ok {
			held, hold = why, coord
			return err
		}
		claimed, err = tx.ClaimRun(ctx, p.PatchRunID, run.BatchID)
		if err == nil && !claimed && run.BatchID != nil {
			held = batchFullReason
		}
		if err == nil && claimed && withActions {
			return tx.StartActions(ctx, p.PatchRunID)
		}
		return err
	})
	if err != nil {
		if claimed {
			h.undoDispatch(ctx, p.PatchRunID, run.Status)
		}
		return err
	}
	if !claimed {
		if closed, err := h.windowClosed(ctx, p); err != nil || closed {
			return err
		}
	}
	if hold != nil {
		return h.holdForCoordination(ctx, p, run, hold)
	}
	if held != "" {
		return h.waitToDisrupt(ctx, p, held)
	}
	if !claimed {
		h.log.Info("run_patch: run no longer awaiting dispatch, dropping task", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
		return nil
	}
	if withActions {
		h.log.Info("run_patch: actions before patching started", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
		return h.advanceSteps(p.Host, p.PatchRunID)
	}
	if err := h.send(ctx, p, m); err != nil {
		h.undoDispatch(ctx, p.PatchRunID, run.Status)
		if agentregistry.IsSendTimeout(err) {
			return h.waitForAgent(ctx, p)
		}
		return err
	}
	return nil
}

// advanceSteps queues the run's next step. The sweep picks the run up when this fails.
func (h *RunPatchHandler) advanceSteps(contextHost, runID string) error {
	if h.queueClient == nil {
		return nil
	}
	if err := EnqueueRunSteps(h.queueClient, contextHost, runID); err != nil {
		h.log.Warn("run_patch: could not queue the next step; the sweep will", "patch_run_id", runID, "error", err)
	}
	return nil
}

type preparedPatch struct {
	msg                         []byte
	optionsSent, optionsDropped bool
}

// prepare builds the message for the agent. It returns nil when the run cannot be sent and has been failed.
func (h *RunPatchHandler) prepare(ctx context.Context, p RunPatchPayload, run *db.GetPatchRunByIDRow) (*preparedPatch, error) {
	var err error
	var pending []db.PatchRunItem
	windows := run.HostOsType != nil && store.IsWindowsOSType(*run.HostOsType)
	if windows && p.PatchType == "patch_package" {
		pending, err = h.patchRuns.ListPendingItems(ctx, p.PatchRunID)
		if err != nil {
			return nil, err
		}
		var invalid []string
		pending, invalid = splitDispatchableItems(pending)
		if len(invalid) > 0 {
			if err := h.patchRuns.AbortPendingItems(ctx, invalid, invalidTargetMessage); err != nil {
				return nil, err
			}
			h.log.Warn("run_patch: dropped items with an invalid identifier", "host_id", p.HostID, "patch_run_id", p.PatchRunID, "count", len(invalid))
		}
		if len(pending) == 0 {
			if err := h.patchRuns.FailRun(ctx, p.PatchRunID, noTargetsMessage(len(invalid))); err != nil {
				return nil, err
			}
			h.log.Warn("run_patch: windows run has no patch targets, marked failed", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
			return nil, nil
		}
	}
	conn := h.registry.Get(p.ApiID)
	optionsSent := len(run.RunOptions) > 0 && !windows
	optionsDropped := optionsSent && !conn.HasCapability(AgentCapabilityPatchRunOptions)
	if optionsDropped {
		run.RunOptions, optionsSent = nil, false
	}
	if len(run.PackageVersions) > 0 && !windows && !conn.HasCapability(AgentCapabilityPinnedVersions) {
		if err := h.patchRuns.FailRun(ctx, p.PatchRunID, PinnedVersionsAgentTooOld); err != nil {
			return nil, err
		}
		h.log.Warn("run_patch: the agent cannot pin package versions, marked failed", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
		return nil, nil
	}
	msg, err := json.Marshal(buildRunPatchMessage(p, run, windows, pending))
	if err != nil {
		return nil, err
	}
	return &preparedPatch{msg: msg, optionsSent: optionsSent, optionsDropped: optionsDropped}, nil
}

func (h *RunPatchHandler) send(ctx context.Context, p RunPatchPayload, m *preparedPatch) error {
	if err := sendMessageInTaskScope(h.registry, p.ApiID, p.Host, websocket.TextMessage, m.msg); err != nil {
		h.log.Warn("run_patch: write failed", "host_id", p.HostID, "error", err)
		return err
	}
	h.log.Info("run_patch sent", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
	switch {
	case m.optionsDropped:
		if err := h.patchRuns.MarkRunOptionsIgnored(ctx, p.PatchRunID, store.RunOptionsAgentTooOld); err != nil {
			h.log.Warn("run_patch: could not record that the run options were not sent", "patch_run_id", p.PatchRunID, "error", err)
		}
	case m.optionsSent:
		if err := h.patchRuns.ClearRunOptionsIgnored(ctx, p.PatchRunID); err != nil {
			h.log.Warn("run_patch: could not clear a stale run options marker", "patch_run_id", p.PatchRunID, "error", err)
		}
	}
	return nil
}

// undoDispatch returns a claimed run that was not sent, also when the claim's outcome is unknown.
func (h *RunPatchHandler) undoDispatch(ctx context.Context, runID, status string) {
	ctx, cancel := detached(ctx)
	defer cancel()
	if err := h.patchRuns.UndoDispatch(ctx, runID, status); err != nil {
		h.log.Warn("run_patch: failed to return run to the queue", "patch_run_id", runID, "error", err)
	}
}

// waitForAgent queues the run again for an agent that is offline.
func (h *RunPatchHandler) waitForAgent(ctx context.Context, p RunPatchPayload) error {
	currentTaskID, _ := asynq.GetTaskID(ctx)
	task, err := NewRunPatchRetryTask(p, NextRunPatchRetryTaskID(p.PatchRunID, currentTaskID))
	if err != nil {
		return err
	}
	_, err = h.queueClient.Enqueue(task, asynq.ProcessIn(5*time.Minute))
	switch {
	case errors.Is(err, asynq.ErrTaskIDConflict):
		h.log.Debug("run_patch: retry already pending", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
	case err != nil:
		h.log.Warn("run_patch: failed to re-queue run for offline agent", "host_id", p.HostID, "patch_run_id", p.PatchRunID, "error", err)
	default:
		h.log.Info("run_patch: agent offline, re-queued in 5m", "host_id", p.HostID, "patch_run_id", p.PatchRunID)
	}
	return nil
}

// holdForCoordination re-queues a run a coordination rule holds back, with the batch back-off, and fails it
// with the rule's reason once it has waited as long as the rule allows.
func (h *RunPatchHandler) holdForCoordination(ctx context.Context, p RunPatchPayload, run *db.GetPatchRunByIDRow, hold *store.CoordinationHold) error {
	now := time.Now()
	if p.CoordSince == 0 {
		p.CoordSince = now.Unix()
	}
	var deadline *time.Time
	if run.DispatchDeadline.Valid {
		t := run.DispatchDeadline.Time
		deadline = &t
	}
	if !now.Before(coordinationDeadline(hold, time.Unix(p.CoordSince, 0), deadline)) {
		reason := coordinationFailure(hold)
		failed, err := h.patchRuns.FailRunIfOpen(ctx, p.PatchRunID, reason)
		if err != nil || !failed {
			return err
		}
		h.log.Info("run_patch: coordination wait ran out, marked failed", "patch_run_id", p.PatchRunID, "rule_id", hold.RuleID)
		d := hostctx.DBFromContext(ctx)
		if d == nil {
			d = h.defaultDB
		}
		name := run.HostID
		if run.HostFriendlyName != nil && *run.HostFriendlyName != "" {
			name = *run.HostFriendlyName
		} else if run.HostHostname != nil && *run.HostHostname != "" {
			name = *run.HostHostname
		}
		policyName := ""
		if run.PolicyName != nil {
			policyName = *run.PolicyName
		}
		EmitPatchRunFailed(ctx, h.emit, d, p.Host, run.ID, run.HostID, name, policyName, "failed", reason)
		return nil
	}
	currentTaskID, _ := asynq.GetTaskID(ctx)
	wait := batchHoldDelay(p.CoordHolds)
	p.CoordHolds++
	task, err := NewRunPatchRetryTask(p, NextRunPatchRetryTaskID(p.PatchRunID, currentTaskID))
	if err != nil {
		return err
	}
	if _, err := h.queueClient.Enqueue(task, asynq.ProcessIn(wait)); err != nil && !errors.Is(err, asynq.ErrTaskIDConflict) {
		return err
	}
	h.log.Info("run_patch: held back by a coordination rule", "patch_run_id", p.PatchRunID, "rule_id", hold.RuleID, "retry_in", wait)
	return nil
}

func (h *RunPatchHandler) waitToDisrupt(ctx context.Context, p RunPatchPayload, reason string) error {
	if closed, err := h.windowClosed(ctx, p); err != nil || closed {
		return err
	}
	currentTaskID, _ := asynq.GetTaskID(ctx)
	wait := DisruptionWait
	switch {
	case reason != nodeBusyReason:
		p.NodeBusySince = 0
	case p.NodeBusySince == 0:
		p.NodeBusySince = time.Now().Unix()
	}
	if reason == batchFullReason && p.PolicyBatch {
		wait = batchHoldDelay(p.BatchHolds)
		p.BatchHolds++
	}
	task, err := NewRunPatchRetryTask(p, NextRunPatchRetryTaskID(p.PatchRunID, currentTaskID))
	if err != nil {
		return err
	}
	_, err = h.queueClient.Enqueue(task, asynq.ProcessIn(wait))
	switch {
	case errors.Is(err, asynq.ErrTaskIDConflict):
		h.log.Debug("run_patch: held-back retry already pending", "patch_run_id", p.PatchRunID)
	case err != nil:
		return err
	default:
		h.log.Info("run_patch: held back", "patch_run_id", p.PatchRunID, "retry_in", wait, "reason", reason)
	}
	return nil
}

const stuckHostMessage = "A snapshot may have left this host locked, paused or with frozen file systems, so nothing was patched. The host's page says what to do."

const (
	noPatchTargetsMessage = "No patch targets: none of the selected updates or apps are pending on this host"
	invalidTargetMessage  = "Invalid target identifier"
)

func noTargetsMessage(invalid int) string {
	switch invalid {
	case 0:
		return noPatchTargetsMessage
	case 1:
		return "No valid patch targets: 1 item had an invalid identifier"
	}
	return fmt.Sprintf("No valid patch targets: %d items had an invalid identifier", invalid)
}

func splitDispatchableItems(items []db.PatchRunItem) (valid []db.PatchRunItem, invalidIDs []string) {
	for _, it := range items {
		switch {
		case it.Kind == store.PatchItemKindWUA && store.IsValidWUAGuid(it.Identifier),
			it.Kind == store.PatchItemKindWinget && store.IsValidWingetID(it.Identifier):
			valid = append(valid, it)
		default:
			invalidIDs = append(invalidIDs, it.ID)
		}
	}
	return valid, invalidIDs
}

type runPatchTarget struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Capabilities an agent announces: it applies run_options, and installs the exact package_versions.
const (
	AgentCapabilityPatchRunOptions = "patch-run-options"
	AgentCapabilityPinnedVersions  = "patch-pinned-versions"
)

// PinnedVersionsAgentTooOld is why a run that must install exact versions fails on an agent that cannot.
const PinnedVersionsAgentTooOld = "This rollout run must install the exact versions an earlier ring verified, and this host's agent is too old to pin package versions. Update the agent, then resume the rollout."

func buildRunPatchMessage(p RunPatchPayload, run *db.GetPatchRunByIDRow, windows bool, pending []db.PatchRunItem) map[string]interface{} {
	payload := map[string]interface{}{
		"type":         "run_patch",
		"patch_run_id": p.PatchRunID,
		"patch_type":   p.PatchType,
		"dry_run":      p.DryRun,
	}
	if !windows {
		if p.PackageName != nil {
			payload["package_name"] = *p.PackageName
		}
		if len(p.PackageNames) > 0 {
			payload["package_names"] = p.PackageNames
		}
		if p.PatchType == "patch_all" && run != nil && len(run.MacosScope) > 0 {
			payload["macos_scope"] = json.RawMessage(run.MacosScope)
		}
		if run != nil && len(run.RunOptions) > 0 {
			payload["run_options"] = json.RawMessage(run.RunOptions)
		}
		if run != nil && len(run.PackageVersions) > 0 && p.PatchType == "patch_package" {
			payload["package_versions"] = json.RawMessage(run.PackageVersions)
		}
		return payload
	}
	switch p.PatchType {
	case "patch_package":
		targets := make([]runPatchTarget, len(pending))
		for i, it := range pending {
			targets[i] = runPatchTarget{Kind: it.Kind, ID: it.Identifier}
		}
		payload["targets"] = targets
	case "patch_all":
		payload["include_updates"] = run.WindowsIncludeUpdates == nil || *run.WindowsIncludeUpdates
		payload["include_apps"] = run.WindowsIncludeApps == nil || *run.WindowsIncludeApps
	}
	return payload
}

type activeRunChecker interface {
	GetHostByApiID(ctx context.Context, apiID string) (db.Host, error)
	HostHasActivePatchRun(ctx context.Context, hostID string) (bool, error)
}

// hostIsPatching fails closed: any lookup error other than an unknown host is returned so the update retries.
func hostIsPatching(ctx context.Context, q activeRunChecker, apiID string) (bool, error) {
	host, err := q.GetHostByApiID(ctx, apiID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return q.HostHasActivePatchRun(ctx, host.ID)
}
