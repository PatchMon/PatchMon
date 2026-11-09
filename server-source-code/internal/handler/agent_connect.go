package handler

import (
	"context"
	"errors"
	"hash/fnv"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/PatchMon/PatchMon/server-source-code/internal/alerts"
	hostctx "github.com/PatchMon/PatchMon/server-source-code/internal/context"
	"github.com/PatchMon/PatchMon/server-source-code/internal/database"
	"github.com/PatchMon/PatchMon/server-source-code/internal/notifications"
	"github.com/PatchMon/PatchMon/server-source-code/internal/queue"
	"github.com/PatchMon/PatchMon/server-source-code/internal/store"
	"github.com/PatchMon/PatchMon/server-source-code/internal/util"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgtype"
)

// Spreads catch-up reports on a fleet-wide reconnect; report_now uploads a full report.
const catchUpJitterWindow = 60 * time.Second

// Reconnect nudges wait for the agent's own startup work before they land.
const reconnectNudgeBaseDelay = 30 * time.Second

// Spreads agent downloads after a server restart; one process serves every context's agents.
const agentUpdateJitterWindow = 10 * time.Minute

// Serialised so a fleet reconnecting at once hashes each bundled binary once, not once per agent.
var bundledVersionMu sync.Mutex

// bundledAgentVersion is the oldest version among the binaries bundled for osName, so the binary the agent fetches
// for its own architecture is never older than what was compared; "" when any of them cannot be read.
func bundledAgentVersion(ctx context.Context, osName string) string {
	bundledVersionMu.Lock()
	defer bundledVersionMu.Unlock()
	dir := util.GetAgentsDir()
	oldest := ""
	for _, arch := range util.SupportedAgentArches(osName) {
		name, _ := util.AgentBinaryName(osName, arch)
		path, err := util.SafePathUnderBase(dir, name)
		if err != nil {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			continue
		}
		v := util.GetVersionFromBinaryPath(ctx, path)
		if v == "" {
			return ""
		}
		if oldest == "" || util.CompareVersions(v, oldest) < 0 {
			oldest = v
		}
	}
	return oldest
}

func serverAutoUpdate(ctx context.Context, d *database.DB) bool {
	settings, err := d.Queries.GetFirstSettings(ctx)
	return err == nil && settings.AutoUpdate
}

func agentUpdateDelay(apiID string) time.Duration {
	h := fnv.New32a()
	_, _ = h.Write([]byte(apiID))
	return reconnectNudgeBaseDelay + time.Duration(h.Sum32()%uint32(agentUpdateJitterWindow/time.Second))*time.Second
}

// NewAgentConnectHandler returns an OnAgentConnect callback that resolves host_down
// alerts when an agent's WebSocket reconnects, expedites any queued compliance
// scan for that host, pulls a report from a host that has missed its cadence,
// and offers newer agent and SSG content to a host that is behind this server.
func NewAgentConnectHandler(db database.DBProvider, queueClient *asynq.Client, queueInspector *asynq.Inspector, integrationStatus *store.IntegrationStatusStore, emit *notifications.Emitter, log *slog.Logger) OnAgentConnect {
	return func(ctx context.Context, apiID string) {
		d := db.DB(ctx)
		if queueClient != nil {
			host, err := d.Queries.GetHostByApiID(ctx, apiID)
			if err == nil {
				if queueInspector != nil {
					expediteComplianceScan(queueInspector, apiID, host.ID, log)
					expediteScannerInstall(ctx, queueInspector, integrationStatus, apiID, host.ID, log)
				}
				requestCatchUpReport(ctx, db, queueClient, apiID, host.Status, host.LastUpdate, log)
				if host.AutoUpdate && serverAutoUpdate(ctx, d) {
					bundled := bundledAgentVersion(ctx, inferHostOS(host.ExpectedPlatform, host.OsType))
					offerAgentUpdate(ctx, queueClient, apiID, host.Status, host.AgentVersion, bundled, agentUpdateDelay(apiID), log)
				}
				requestSSGCheck(ctx, queueClient, host.ID, host.Status, host.ComplianceEnabled, reconnectNudgeBaseDelay+catchUpReportDelay(apiID), log)
			}
		}

		alerts.OnConnect(ctx, d, apiID, hostctx.TenantHostKey(ctx), emit, log)
	}
}

func expediteComplianceScan(queueInspector *asynq.Inspector, apiID, hostID string, log *slog.Logger) {
	taskID := queue.RunScanTaskID(hostID)
	info, err := queueInspector.GetTaskInfo(queue.QueueCompliance, taskID)
	if err != nil || (info.State != asynq.TaskStateScheduled && info.State != asynq.TaskStateRetry) {
		return
	}
	if err := queueInspector.RunTask(queue.QueueCompliance, taskID); err == nil {
		log.Info("agent connect: expedited queued compliance scan", "api_id", apiID, "host_id", hostID)
	}
}

func expediteScannerInstall(ctx context.Context, queueInspector *asynq.Inspector, integrationStatus *store.IntegrationStatusStore, apiID, hostID string, log *slog.Logger) {
	if integrationStatus == nil {
		return
	}
	jobID, err := integrationStatus.GetComplianceInstallJob(ctx, hostID)
	if err != nil || jobID == "" {
		return
	}
	info, err := queueInspector.GetTaskInfo(queue.QueueCompliance, jobID)
	if err != nil || (info.State != asynq.TaskStateScheduled && info.State != asynq.TaskStateRetry) {
		return
	}
	if err := queueInspector.RunTask(queue.QueueCompliance, jobID); err == nil {
		log.Info("agent connect: expedited queued scanner install", "api_id", apiID, "host_id", hostID)
	}
}

// Agents check for updates only after a full report, which a steady host sends once a day, so without this a server
// upgrade reaches most agents up to a day later. The worker re-checks the settings and patch-run guard before sending.
func offerAgentUpdate(ctx context.Context, queueClient *asynq.Client, apiID, status string, agentVersion *string, bundled string, delay time.Duration, log *slog.Logger) {
	if !agentBehind(status, agentVersion, bundled) {
		return
	}
	task, err := queue.NewReconnectAgentUpdateTask(apiID, hostctx.TenantHostKey(ctx), delay)
	if err != nil {
		log.Debug("agent connect: failed to build agent update task", "api_id", apiID, "error", err)
		return
	}
	if _, err := queueClient.Enqueue(task); err != nil {
		if !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
			log.Debug("agent connect: failed to enqueue agent update", "api_id", apiID, "error", err)
		}
		return
	}
	log.Debug("agent connect: offered agent update", "api_id", apiID, "agent_version", *agentVersion, "bundled_version", bundled)
}

func agentBehind(status string, agentVersion *string, bundled string) bool {
	if status != store.StatusActive || agentVersion == nil || bundled == "" {
		return false
	}
	current := strings.TrimPrefix(strings.TrimSpace(*agentVersion), "v")
	return current != "" && util.CompareVersions(strings.TrimPrefix(bundled, "v"), current) > 0
}

func requestSSGCheck(ctx context.Context, queueClient *asynq.Client, hostID, status string, complianceEnabled bool, delay time.Duration, log *slog.Logger) {
	if !complianceEnabled || status != store.StatusActive {
		return
	}
	task, err := queue.NewHostSSGUpdateCheckTask(hostctx.TenantHostKey(ctx), hostID, delay)
	if err != nil {
		log.Debug("agent connect: failed to build SSG check task", "host_id", hostID, "error", err)
		return
	}
	if _, err := queueClient.Enqueue(task); err != nil && !errors.Is(err, asynq.ErrDuplicateTask) && !errors.Is(err, asynq.ErrTaskIDConflict) {
		log.Debug("agent connect: failed to enqueue SSG check", "host_id", hostID, "error", err)
	}
}

// The agent's ticker is monotonic and does not advance across suspend, so a host
// that slept through its interval will not report until the remainder elapses awake.
func requestCatchUpReport(ctx context.Context, dbp database.DBProvider, queueClient *asynq.Client, apiID, status string, lastUpdate pgtype.Timestamp, log *slog.Logger) {
	cutoff := store.OverdueCutoff(time.Now(), store.UpdateIntervalMinutesFromDB(ctx, dbp))
	if !isOverdue(status, lastUpdate, cutoff) {
		return
	}

	task, err := queue.NewCatchUpReportTask(apiID, hostctx.TenantHostKey(ctx), catchUpReportDelay(apiID))
	if err != nil {
		log.Debug("agent connect: failed to build catch-up report task", "api_id", apiID, "error", err)
		return
	}
	if _, err := queueClient.Enqueue(task); err != nil {
		if errors.Is(err, asynq.ErrDuplicateTask) || errors.Is(err, asynq.ErrTaskIDConflict) {
			log.Debug("agent connect: catch-up report already queued", "api_id", apiID)
			return
		}
		log.Debug("agent connect: failed to enqueue catch-up report", "api_id", apiID, "error", err)
		return
	}
	log.Info("agent connect: requested catch-up report", "api_id", apiID, "last_update", lastUpdate.Time)
}

// last_update defaults to the row's creation time, so status is what excludes a
// host that enrolled and never reported.
func isOverdue(status string, lastUpdate pgtype.Timestamp, cutoff time.Time) bool {
	return status == store.StatusActive && lastUpdate.Valid && lastUpdate.Time.Before(cutoff)
}

func catchUpReportDelay(apiID string) time.Duration {
	slots := uint32(catchUpJitterWindow / time.Second)
	if slots == 0 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(apiID))
	return time.Duration(h.Sum32()%slots) * time.Second
}
